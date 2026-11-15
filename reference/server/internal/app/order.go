package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"unicode"

	"github.com/axuzme/akanban/reference/server/internal/rank"
)

// sibling é um card irmão no escopo de ordem (id e rank corrente).
type sibling struct{ id, rank string }

// touch marca a coluna como alterada (pertença/ordem de cards) nesta transação.
// O quê: registra para o settle incrementar order_revision uma vez. Onde: insert/update/tombstone de card.
func (m *mut) touch(col string) {
	if col != "" {
		m.dirty[col] = true
	}
}

// siblings lista os cards vivos do escopo (excluindo self) em ordem (rank,id).
func (m *mut) siblings(scope, self string) ([]sibling, error) {
	rows, err := m.tx.Query(m.q.ctx, `SELECT id, rank FROM resources WHERE tenant_id=$1 AND scope=$2 AND deleted_at IS NULL AND id<>$3 ORDER BY rank,id`,
		m.q.ac.Tenant, scope, self)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []sibling
	for rows.Next() {
		var s sibling
		if err := rows.Scan(&s.id, &s.rank); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// colCards lista os cards vivos de uma coluna em ordem (rank,id).
func (m *mut) colCards(col string) ([]sibling, error) {
	rows, err := m.tx.Query(m.q.ctx, `SELECT id, rank FROM resources WHERE tenant_id=$1 AND kind='card' AND column_id=$2 AND deleted_at IS NULL ORDER BY rank,id`,
		m.q.ac.Tenant, col)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []sibling
	for rows.Next() {
		var s sibling
		if err := rows.Scan(&s.id, &s.rank); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// setRank grava só o rank (sem version++, seq, updated_at nem evento): a reescrita de irmãos do modo derived.
func (m *mut) setRank(id, rk string) error {
	_, err := m.tx.Exec(m.q.ctx, `UPDATE resources SET rank=$3 WHERE tenant_id=$1 AND id=$2`, m.q.ac.Tenant, id, rk)
	return err
}

// idAtPos devolve o id do irmão no índice pos (0-based, sem self) ou "" quando pos >= n (= fim).
func (m *mut) idAtPos(scope, self string, pos int) (string, error) {
	var id string
	err := m.tx.QueryRow(m.q.ctx, `SELECT id FROM resources WHERE tenant_id=$1 AND scope=$2 AND deleted_at IS NULL AND id<>$3 ORDER BY rank,id OFFSET $4 LIMIT 1`,
		m.q.ac.Tenant, scope, self, pos).Scan(&id)
	if isNoRows(err) {
		return "", nil
	}
	return id, err
}

// placeAt calcula o rank fracionário de self no escopo conforme o seletor único do move (before|after|position|fim).
// O quê: converte `position` no vizinho (between(rank[p-1], rank[p]), spec/04 §4.12.3) e delega a place.
// Onde: move de coluna, item e card (modo stable), criação de cards.
func (m *mut) placeAt(scope, self string, mv *moveReq) (string, error) {
	before := mv.before
	if mv.hasPos {
		id, err := m.idAtPos(scope, self, mv.pos)
		if err != nil {
			return "", err
		}
		before = id
	}
	return m.place(scope, self, before, mv.after)
}

// placeCard escolhe o algoritmo de colocação de um card: denso (derived) ou fractional-index (stable).
// O quê: ponto único de rank de card. Onde: buildCard, move/PATCH de card, move_cards_to.
func (m *mut) placeCard(col, scope, self string, mv *moveReq) (string, error) {
	if m.q.s.cfg.Caps.Derived() {
		return m.placeDense(col, scope, self, mv)
	}
	return m.placeAt(scope, self, mv)
}

// insertIndex resolve o índice de inserção de self na lista de irmãos conforme o seletor.
func (m *mut) insertIndex(scope, self string, list []sibling, mv *moveReq) (int, error) {
	p := len(list)
	ref, ptr, add := mv.before, "/before_id", 0
	switch {
	case mv.hasPos:
		if mv.pos < p {
			p = mv.pos
		}
		return p, nil
	case mv.after != "":
		ref, ptr, add = mv.after, "/after_id", 1
	case ref == "":
		return p, nil
	}
	r, err := m.scopeRef(scope, ref, ptr)
	if err != nil || r.ID == self {
		return 0, orSelf(err, ptr)
	}
	for i, s := range list {
		if s.id == r.ID {
			return i + add, nil
		}
	}
	return 0, vErr(ptr, "referência inexistente ou fora do escopo")
}

// placeDense insere self na posição pedida e REESCREVE os irmãos 0..n-1 (rank = DenseRank), sem version++ deles.
// O quê: modo `rank_stability=derived` (spec/04 §4.11, §4.9.2). Devolve o rank denso de self (gravado pelo caller
// no update, que emite card.moved com o rank final). Onde: placeCard em servidor derived.
func (m *mut) placeDense(col, scope, self string, mv *moveReq) (string, error) {
	list, err := m.siblings(scope, self)
	if err != nil {
		return "", err
	}
	p, err := m.insertIndex(scope, self, list, mv)
	if err != nil {
		return "", err
	}
	for j, s := range list {
		i := j
		if j >= p {
			i = j + 1
		}
		if want := rank.DenseRank(i); s.rank != want {
			if err := m.setRank(s.id, want); err != nil {
				return "", err
			}
			m.shift[col] = true
			m.touch(col)
		}
	}
	return rank.DenseRank(p), nil
}

// revisionOf calcula o order_revision: sha256 da lista ordenada de ids vivos da coluna, 16 bytes em hex (ADENDO 3 C2).
// O quê: string opaca sem estado (muda com pertença/ordem; igual se nada mudou). Onde: leitura da coluna, 409, reorder.
func revisionOf(ids []string) string {
	sum := sha256.Sum256([]byte(strings.Join(ids, "\n")))
	return hex.EncodeToString(sum[:16])
}

// columnRevisions devolve o order_revision de cada coluna viva em rs (uma consulta por lote, na mesma visão da leitura).
// O quê: lê os ids vivos por coluna na ordem (rank,id) e aplica revisionOf. Onde: reprMany.
func columnRevisions(ctx context.Context, db dbq, tenant string, rs []*row) map[string]string {
	var cols []string
	for _, r := range rs {
		if r.Kind == "column" && r.DeletedAt == nil {
			cols = append(cols, r.ID)
		}
	}
	out := map[string]string{}
	if len(cols) == 0 {
		return out
	}
	byCol := map[string][]string{}
	rows, err := db.Query(ctx, `SELECT column_id, id FROM resources WHERE tenant_id=$1 AND kind='card' AND column_id = ANY($2) AND deleted_at IS NULL
		ORDER BY column_id, rank, id`, tenant, cols)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var c, id string
			if rows.Scan(&c, &id) == nil {
				byCol[c] = append(byCol[c], id)
			}
		}
	}
	for _, c := range cols {
		out[c] = revisionOf(byCol[c])
	}
	return out
}

// idsOf extrai os ids de uma lista de irmãos.
func idsOf(list []sibling) []string {
	ids := make([]string, len(list))
	for i, s := range list {
		ids[i] = s.id
	}
	return ids
}

// touchColumn avança o updated_at da coluna (derived: o polling enxerga a reordenação, spec/07 §7.13.4) sem version++.
// Devolve a linha fresca. Em stable a coluna não é tocada. Onde: settle.
func (m *mut) touchColumn(col string, advance bool) (*row, error) {
	if !advance {
		return getRow(m.q.ctx, m.tx, m.q.ac.Tenant, col)
	}
	r, err := scanRow(m.tx.QueryRow(m.q.ctx, `UPDATE resources SET updated_at=$3 WHERE tenant_id=$1 AND id=$2 AND kind='column' AND deleted_at IS NULL RETURNING `+rowCols,
		m.q.ac.Tenant, col, m.now))
	if isNoRows(err) {
		return nil, nil
	}
	return r, err
}

// settle fecha a transação de escrita no que toca a ordem (derived): avança updated_at das colunas afetadas, emite
// reorder (item de feed + column.reordered) para DESTINO e ORIGEM e preenche Akanban-Reordered-Columns nos moves.
// ADENDO 3 C1: a origem não é compactada nem tocada (lacunas); só o destino foi reescrito 0..n-1 em placeDense.
// O quê: efeitos de ordem agregados por coluna, uma vez por transação. Onde: q.tx, após o handler.
func (m *mut) settle(res *resp) error {
	derived := m.q.s.cfg.Caps.Derived()
	if len(m.dirty) == 0 || !derived {
		return nil
	}
	cols := make([]string, 0, len(m.dirty))
	for c := range m.dirty {
		cols = append(cols, c)
	}
	sort.Strings(cols)
	var reordered []string
	for _, c := range cols {
		if !(m.shift[c] || m.moveOp || m.moved[c]) {
			continue
		}
		fresh, err := m.touchColumn(c, true)
		if err != nil {
			return err
		}
		if fresh == nil || fresh.DeletedAt != nil { // coluna excluída nesta transação: nada a reordenar
			continue
		}
		list, err := m.colCards(c)
		if err != nil {
			return err
		}
		ids := idsOf(list)
		if err := m.emitReorder(fresh, ids, revisionOf(ids)); err != nil {
			return err
		}
		reordered = append(reordered, c)
	}
	if m.moveOp && len(reordered) > 0 && res != nil {
		if res.Header == nil {
			res.Header = map[string]string{}
		}
		res.Header["Akanban-Reordered-Columns"] = strings.Join(reordered, ",")
	}
	return nil
}

// emitReorder grava o item de feed op:"reorder" (seq próprio do workspace) e enfileira column.reordered.
// O quê: sinal de reordenação de irmãos sem version++ (spec/04 §4.11.2b). Onde: settle (derived).
func (m *mut) emitReorder(col *row, ids []string, rev string) error {
	seq, err := m.nextSeq()
	if err != nil {
		return err
	}
	if ids == nil {
		ids = []string{}
	}
	if _, err := m.tx.Exec(m.q.ctx, `INSERT INTO reorders (tenant_id,workspace_id,seq,board_id,column_id,ordered_ids,order_revision,origin,at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, m.q.ac.Tenant, col.WS, seq, col.Board, col.ID, ids, rev,
		nilIfEmpty(m.q.origin), m.now); err != nil {
		return err
	}
	subs, err := m.loadSubs()
	if err != nil || len(subs) == 0 {
		return err
	}
	typ := "akanban.v1.column.reordered"
	data := map[string]any{"resource": "column", "id": col.ID, "version": col.Version, "prior_version": col.Version,
		"changed_fields": []string{"order_revision"}, "board_id": col.Board, "snapshot": nil,
		"ordered_ids": ids, "order_revision": rev}
	return m.fanout(m.envelope(col, typ, seq, data), typ, col)
}

// expectedRevision lê Akanban-Expected-Order-Revision (string opaca); ok=false quando ausente; vazio-após-trim é ausente;
// valor com mais de 256 bytes ou caractere de controle => 400.
func (q *req) expectedRevision() (string, bool, error) {
	h := strings.TrimSpace(q.r.Header.Get("Akanban-Expected-Order-Revision"))
	if h == "" {
		return "", false, nil
	}
	if len(h) > 256 || strings.ContainsFunc(h, unicode.IsControl) {
		return "", false, errBadRequest("Akanban-Expected-Order-Revision deve ser um token opaco de até 256 caracteres.", "Akanban-Expected-Order-Revision")
	}
	return h, true, nil
}

// checkOrderRevision aplica o controle de conflito de ordem: com `position` e o header, a revisão da coluna
// destino (hash dos ids vivos, calculado na transação) deve coincidir (senão 409 order-conflict com
// current_order_revision, sem aplicar o move). Onde: hMoveCard, depois do If-Match (412 antes de 409, spec/04 §4.13.4).
func (m *mut) checkOrderRevision(col *row, mv *moveReq) error {
	if !mv.hasPos {
		return nil
	}
	want, ok, err := m.q.expectedRevision()
	if err != nil || !ok {
		return err
	}
	list, err := m.colCards(col.ID)
	if err != nil {
		return err
	}
	if cur := revisionOf(idsOf(list)); cur != want {
		e := newErr(409, "order-conflict", "Akanban-Expected-Order-Revision diverge da revisão atual; releia a coluna e reenvie.")
		e.Extra = map[string]any{"current_order_revision": cur}
		return e
	}
	return nil
}
