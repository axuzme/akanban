package app

import (
	"sort"

	"github.com/jackc/pgx/v5"
)

// delOrder define a ordem de exclusão filhos -> pais entre tipos (menor primeiro).
var delOrder = map[string]int{"dependency": 0, "attachment": 0, "comment": 0, "checklist_item": 1, "checklist": 2,
	"card": 3, "label": 4, "custom_field": 4, "column": 5, "board": 6, "workspace": 7}

// loadRows executa uma consulta que devolve rowCols e coleta as linhas.
func (m *mut) loadRows(sqlText string, args ...any) ([]*row, error) {
	rows, err := m.tx.Query(m.q.ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectRows(rows)
}

// collectRows lê todas as linhas de rows.
func collectRows(rows pgx.Rows) ([]*row, error) {
	var out []*row
	for rows.Next() {
		x, err := scanRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// descendants devolve a raiz e todos os descendentes vivos (via parent_id) — raiz inclusa.
func (m *mut) descendants(rootID string) ([]*row, error) {
	return m.loadRows(`WITH RECURSIVE t AS (
		SELECT id FROM resources WHERE tenant_id=$1 AND id=$2 AND deleted_at IS NULL
		UNION SELECT r.id FROM resources r JOIN t ON r.parent_id=t.id WHERE r.tenant_id=$1 AND r.deleted_at IS NULL)
		SELECT `+rowCols+` FROM resources WHERE tenant_id=$1 AND id IN (SELECT id FROM t)`, m.q.ac.Tenant, rootID)
}

// cardDepth calcula a profundidade de cada card no conjunto (subcards mais fundos primeiro na exclusão).
func cardDepth(rs []*row) map[string]int {
	by := map[string]*row{}
	for _, r := range rs {
		by[r.ID] = r
	}
	d := map[string]int{}
	for _, r := range rs {
		n := 0
		for c := r; c != nil && c.Kind == "card" && c.Parent != "" && n < 20; c = by[c.Parent] {
			n++
		}
		d[r.ID] = n
	}
	return d
}

// tombstoneAll exclui as linhas em ordem filhos -> pais, cada uma com seu evento deleted.
func (m *mut) tombstoneAll(rs []*row) error {
	depth := cardDepth(rs)
	sort.SliceStable(rs, func(i, j int) bool {
		a, b := rs[i], rs[j]
		if delOrder[a.Kind] != delOrder[b.Kind] {
			return delOrder[a.Kind] < delOrder[b.Kind]
		}
		if depth[a.ID] != depth[b.ID] {
			return depth[a.ID] > depth[b.ID]
		}
		return a.ID < b.ID
	})
	for _, r := range rs {
		if err := m.tombstone(r); err != nil {
			return err
		}
	}
	return nil
}

// delCard exclui o card (RESTRICT, spec/05 §5.9.9): com subcards ativos ou outros cards que dependem dele
// => 409 has-dependents, salvo ?cascade=true, que tombstona os subcards (recursivo), seus filhos e as arestas
// de dependência (não os cards que apenas dependiam dele). Eventos deleted filhos -> pais (§6.3.3).
func delCard(m *mut, r *row) error {
	cascade, err := m.q.boolParam("cascade")
	if err != nil {
		return err
	}
	rs, err := m.descendants(r.ID)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(rs))
	for _, x := range rs {
		if x.Kind == "card" {
			ids = append(ids, x.ID)
		}
	}
	deps, err := m.loadRows(`SELECT `+rowCols+` FROM resources WHERE tenant_id=$1 AND kind='dependency' AND deleted_at IS NULL AND data->>'depends_on_card_id' = ANY($2)`,
		m.q.ac.Tenant, ids)
	if err != nil {
		return err
	}
	if !cascade && (len(ids) > 1 || hasExternalDependent(deps, r.ID)) {
		return newErr(409, "has-dependents", "O card tem subcards ativos ou outros cards dependem dele; use ?cascade=true.")
	}
	seen := map[string]bool{}
	for _, x := range rs {
		seen[x.ID] = true
	}
	for _, d := range deps {
		if !seen[d.ID] {
			rs = append(rs, d)
		}
	}
	return m.tombstoneAll(rs)
}

// hasExternalDependent informa se alguma aresta viva aponta para o card e pertence a OUTRO card
// (arestas do próprio card são filhos dele e saem junto, §2.11.6).
func hasExternalDependent(deps []*row, self string) bool {
	for _, d := range deps {
		if d.Parent != self && d.Data["depends_on_card_id"] == self {
			return true
		}
	}
	return false
}

// delChecklist exclui a checklist e seus itens.
func delChecklist(m *mut, r *row) error {
	rs, err := m.descendants(r.ID)
	if err != nil {
		return err
	}
	return m.tombstoneAll(rs)
}

// delBoard exclui o board e todo o seu conteúdo (cascata completa, eventos filhos -> pais).
func delBoard(m *mut, r *row) error {
	rs, err := m.loadRows(`SELECT `+rowCols+` FROM resources WHERE tenant_id=$1 AND board_id=$2 AND deleted_at IS NULL`, m.q.ac.Tenant, r.ID)
	if err != nil {
		return err
	}
	return m.tombstoneAll(rs)
}

// stripFromCards remove, dos cards do board que a referenciam, a chave/id (label ou custom field).
// kind: "label" ou "custom_field". Cada card afetado ganha version++ e card.updated.
func (m *mut) stripFromCards(boardID, kind, id string) error {
	sqlText := `SELECT ` + rowCols + ` FROM resources WHERE tenant_id=$1 AND board_id=$2 AND kind='card' AND deleted_at IS NULL AND data->'label_ids' ? $3`
	field := "label_ids"
	if kind == "custom_field" {
		sqlText = `SELECT ` + rowCols + ` FROM resources WHERE tenant_id=$1 AND board_id=$2 AND kind='card' AND deleted_at IS NULL AND data->'custom_fields' ? $3`
		field = "custom_fields"
	}
	cards, err := m.loadRows(sqlText, m.q.ac.Tenant, boardID, id)
	if err != nil {
		return err
	}
	for _, c := range cards {
		nu := c.clone()
		if field == "label_ids" {
			nu.Data[field] = removeID(asList(c.Data[field]), id)
		} else {
			nu.Data[field] = mergeKeys(c.Data[field], map[string]any{id: nil})
		}
		if err := m.update(c, nu, []string{field}, "updated"); err != nil {
			return err
		}
	}
	return nil
}

// removeID devolve a lista sem o id.
func removeID(l []any, id string) []any {
	out := []any{}
	for _, e := range l {
		if s, _ := e.(string); s != id {
			out = append(out, e)
		}
	}
	return out
}
