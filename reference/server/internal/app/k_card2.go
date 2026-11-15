package app

import (
	"time"
)

// prepCard aplica o PATCH do card: all_day/datas, custom_fields por chave, mudança de coluna/pai
// (rank no novo escopo), completed_at derivado e validação das referências do estado final.
func prepCard(m *mut, old, nu *row, in map[string]any) ([]string, string, error) {
	if err := convertDates(old, nu, in); err != nil {
		return nil, "", err
	}
	if v, ok := in["custom_fields"]; ok {
		nu.Data["custom_fields"] = mergeKeys(old.Data["custom_fields"], toMap(v))
		delete(in, "custom_fields")
	}
	col, parent, moved, err := m.cardTarget(old, in)
	if err != nil {
		return nil, "", err
	}
	delete(in, "column_id")
	delete(in, "parent_card_id")
	applyPlain(nu, in)
	for k := range in {
		delete(in, k)
	}
	if err := m.checkCardData(nu); err != nil {
		return nil, "", err
	}
	if !moved {
		return nil, "updated", nil
	}
	nu.Parent = parent
	if col.ID == old.Column { // só o pai mudou: a ordem da coluna (escopo board+coluna) não se altera
		return []string{"parent_card_id"}, "updated", nil
	}
	nu.Column = col.ID
	nu.Scope = cardScope(old.Board, col.ID)
	if nu.Rank, err = m.placeCard(col.ID, nu.Scope, old.ID, &moveReq{}); err != nil {
		return nil, "", err
	}
	completion(nu, col, m.now)
	return []string{"column_id", "rank"}, "moved", nil
}

// cardTarget resolve coluna e pai de destino do PATCH; moved indica se o escopo muda.
func (m *mut) cardTarget(old *row, in map[string]any) (*row, string, bool, error) {
	colID, parent := old.Column, old.Parent
	if v, ok := in["column_id"].(string); ok {
		colID = v
	}
	if v, ok := in["parent_card_id"]; ok {
		parent, _ = v.(string)
		if err := m.checkParent(old, parent, old.ID); err != nil {
			return nil, "", false, err
		}
	}
	col, err := m.getCol(old.Board, colID)
	if err != nil {
		return nil, "", false, err
	}
	if col == nil {
		return nil, "", false, vErr("/column_id", "coluna inexistente neste board")
	}
	return col, parent, colID != old.Column || parent != old.Parent, nil
}

// convertDates converte start_at/due_at quando all_day muda sem datas novas (spec §2.9.3).
func convertDates(old, nu *row, in map[string]any) error {
	nv, ok := in["all_day"].(bool)
	ov, _ := old.Data["all_day"].(bool)
	if !ok || nv == ov {
		return nil
	}
	for _, k := range []string{"start_at", "due_at"} {
		if _, given := in[k]; given {
			continue
		}
		s, has := old.Data[k].(string)
		if !has {
			continue
		}
		if nv {
			t, err := time.Parse(time.RFC3339Nano, s)
			if err != nil {
				return vErr("/"+k, "valor incompatível com all_day")
			}
			nu.Data[k] = t.UTC().Format("2006-01-02")
		} else {
			nu.Data[k] = s + "T00:00:00Z"
		}
	}
	return nil
}

// hMoveCard implementa POST /cards/{id}/move (coluna e/ou posição: before_id | after_id | position | fim).
// O quê: move relativo/absoluto com If-Match (412) e controle de conflito de ordem (409). Onde: rota do contrato.
func (s *Server) hMoveCard(q *req) (*resp, error) {
	c, err := q.visible(s.Pool(), "card", q.params["id"], false)
	if err != nil {
		return nil, err
	}
	mv, err := q.moveBody()
	if err != nil {
		return nil, err
	}
	return q.tx(func(m *mut) (*resp, error) {
		cur, err := m.lockLoad(c)
		if err != nil {
			return nil, err
		}
		if err := q.ifMatch(m.tx, cur, false); err != nil {
			return nil, err
		}
		col, err := m.moveTargetColumn(cur, mv)
		if err != nil {
			return nil, err
		}
		if err := m.checkOrderRevision(col, mv); err != nil {
			return nil, err
		}
		sc := cardScope(cur.Board, col.ID)
		return q.applyMove(m, cur, col.ID, sc, mv, "moved", func(nu *row) { completion(nu, col, m.now) })
	})
}

// moveTargetColumn determina a coluna de destino (column_id explícito ou a do card de referência).
func (m *mut) moveTargetColumn(cur *row, mv *moveReq) (*row, error) {
	id, ptr := mv.column, "/column_id"
	if id == "" && mv.after == "" && mv.before == "" {
		id = cur.Column // sem coluna nem vizinho: reordena dentro da coluna atual (position ou fim)
	}
	if id == "" {
		id, ptr = mv.after, "/after_id"
		if id == "" {
			id, ptr = mv.before, "/before_id"
		}
		ref, err := getRow(m.q.ctx, m.tx, m.q.ac.Tenant, id)
		if err != nil {
			return nil, err
		}
		if ref == nil || ref.Kind != "card" || ref.DeletedAt != nil || ref.Board != cur.Board || !m.q.ac.canSee(ref) {
			return nil, vErr(ptr, "card de referência inexistente neste board")
		}
		id = ref.Column
	}
	col, err := m.getCol(cur.Board, id)
	if err != nil {
		return nil, err
	}
	if col == nil {
		return nil, vErr(ptr, "coluna inexistente neste board")
	}
	return col, nil
}

// hMoveItem implementa POST /items/{id}/move (mesma checklist ou outra do mesmo card).
func (s *Server) hMoveItem(q *req) (*resp, error) {
	it, err := q.visible(s.Pool(), "checklist_item", q.params["id"], false)
	if err != nil {
		return nil, err
	}
	mv, err := q.moveBody()
	if err != nil {
		return nil, err
	}
	return q.tx(func(m *mut) (*resp, error) {
		cur, err := m.lockLoad(it)
		if err != nil {
			return nil, err
		}
		if err := q.ifMatch(m.tx, cur, false); err != nil {
			return nil, err
		}
		target := cur.Parent
		if mv.checklist != "" {
			target = mv.checklist
		}
		if err := m.sameCard(cur.Parent, target); err != nil {
			return nil, err
		}
		return q.applyMove(m, cur, "", "item:"+target, mv, "updated", func(nu *row) { nu.Parent = target })
	})
}

// sameCard exige que a checklist de destino exista e pertença ao mesmo card da origem.
func (m *mut) sameCard(srcID, dstID string) error {
	if srcID == dstID {
		return nil
	}
	src, err := getRow(m.q.ctx, m.tx, m.q.ac.Tenant, srcID)
	if err != nil {
		return err
	}
	dst, err := getRow(m.q.ctx, m.tx, m.q.ac.Tenant, dstID)
	if err != nil {
		return err
	}
	if dst == nil || src == nil || dst.Kind != "checklist" || dst.DeletedAt != nil || !m.q.ac.canSee(dst) || dst.Parent != src.Parent {
		return vErr("/checklist_id", "checklist de destino deve ser do mesmo card")
	}
	return nil
}

// ----- Custom fields -----

// normOptions garante id estável em cada opção (gera "opt_<hex>" quando ausente) e ids únicos.
func normOptions(opts []any) ([]any, error) {
	seen := map[string]bool{}
	out := make([]any, 0, len(opts))
	for _, o := range opts {
		om := map[string]any{}
		for k, v := range o.(map[string]any) {
			om[k] = v
		}
		id, _ := om["id"].(string)
		if id == "" {
			id = "opt_" + randHex(6)
		}
		if seen[id] {
			return nil, vErr("/options", "ids de opção duplicados")
		}
		seen[id] = true
		om["id"] = id
		out = append(out, om)
	}
	return out, nil
}

// buildCF monta a definição de custom field (options só em select/multiselect).
func buildCF(m *mut, b *row, in map[string]any) (*row, error) {
	typ, _ := in["type"].(string)
	if !m.q.s.hasCFType(typ) {
		return nil, vErr("/type", "tipo de custom field não suportado")
	}
	d := dataOf(in)
	if err := m.cfOptions(typ, in, d); err != nil {
		return nil, err
	}
	sc := "cf:" + b.ID
	rk, err := m.place(sc, "", "", "")
	if err != nil {
		return nil, err
	}
	return &row{Kind: "custom_field", Board: b.ID, Scope: sc, Rank: rk, Data: d}, nil
}

// cfOptions valida/normaliza options conforme o tipo e as grava em d.
func (m *mut) cfOptions(typ string, in, d map[string]any) error {
	opts, has := in["options"].([]any)
	sel := typ == "select" || typ == "multiselect"
	switch {
	case sel && (!has || len(opts) == 0):
		return vErr("/options", "options é obrigatório para select/multiselect")
	case !sel && has:
		return vErr("/options", "options só se aplica a select/multiselect")
	case sel:
		n, err := normOptions(opts)
		if err != nil {
			return err
		}
		d["options"] = n
	}
	return nil
}

// hasCFType informa se o tipo está entre os declarados.
func (s *Server) hasCFType(t string) bool {
	for _, x := range s.cfg.Caps.CFTypes {
		if x == t {
			return true
		}
	}
	return false
}

// prepCF aplica PATCH: type imutável, options normalizadas e valores órfãos limpos nos cards.
func prepCF(m *mut, old, nu *row, in map[string]any) ([]string, string, error) {
	if t, ok := in["type"].(string); ok {
		if t != old.Data["type"] {
			return nil, "", vErr("/type", "o tipo é imutável; recrie o campo")
		}
		delete(in, "type")
	}
	if _, ok := in["options"]; ok {
		typ, _ := old.Data["type"].(string)
		if err := m.cfOptions(typ, in, nu.Data); err != nil {
			return nil, "", err
		}
		delete(in, "options")
		if err := m.clearRemovedOptions(old, nu); err != nil {
			return nil, "", err
		}
	}
	return nil, "updated", nil
}

// clearRemovedOptions limpa nos cards os valores que apontam para opções removidas (§2.12.1).
func (m *mut) clearRemovedOptions(old, nu *row) error {
	keep := map[string]bool{}
	for _, o := range asList(nu.Data["options"]) {
		id, _ := o.(map[string]any)["id"].(string)
		keep[id] = true
	}
	cards, err := m.loadRows(`SELECT `+rowCols+` FROM resources WHERE tenant_id=$1 AND board_id=$2 AND kind='card' AND deleted_at IS NULL AND data->'custom_fields' ? $3`,
		m.q.ac.Tenant, old.Board, old.ID)
	if err != nil {
		return err
	}
	for _, c := range cards {
		cf := toMap(c.Data["custom_fields"])
		nv, changed := pruneValue(cf[old.ID], keep)
		if !changed {
			continue
		}
		nc := c.clone()
		nc.Data["custom_fields"] = mergeKeys(cf, map[string]any{old.ID: nv})
		if err := m.update(c, nc, []string{"custom_fields"}, "updated"); err != nil {
			return err
		}
	}
	return nil
}

// pruneValue remove de v (select/multiselect) as opções que não estão em keep.
func pruneValue(v any, keep map[string]bool) (any, bool) {
	switch x := v.(type) {
	case string:
		if !keep[x] {
			return nil, true
		}
	case []any:
		out := []any{}
		for _, e := range x {
			if s, _ := e.(string); keep[s] {
				out = append(out, e)
			}
		}
		return out, len(out) != len(x)
	}
	return v, false
}

// delLabel exclui o label e o retira dos cards (card.updated nos afetados).
func delLabel(m *mut, r *row) error {
	if err := m.stripFromCards(r.Board, "label", r.ID); err != nil {
		return err
	}
	return m.tombstone(r)
}

// delCF exclui o campo e limpa seus valores nos cards.
func delCF(m *mut, r *row) error {
	if err := m.stripFromCards(r.Board, "custom_field", r.ID); err != nil {
		return err
	}
	return m.tombstone(r)
}
