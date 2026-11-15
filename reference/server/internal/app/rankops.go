package app

import (
	"github.com/axuzme/akanban/reference/server/internal/rank"
)

// scopeRef carrega o vizinho de referência (before_id/after_id) e exige que esteja vivo no escopo.
func (m *mut) scopeRef(scope, id, ptr string) (*row, error) {
	if !idRe.MatchString(id) {
		return nil, vErr(ptr, "id inválido")
	}
	r, err := getRow(m.q.ctx, m.tx, m.q.ac.Tenant, id)
	if err != nil {
		return nil, err
	}
	if r == nil || r.DeletedAt != nil || r.Scope != scope || !m.q.ac.canSee(r) {
		return nil, vErr(ptr, "referência inexistente ou fora do escopo")
	}
	return r, nil
}

// neighbor devolve (rank,id) do vizinho de (rk,id) no escopo, excluindo self. dir: ">" sucessor, "<" predecessor.
func (m *mut) neighbor(scope, self, rk, id string, after bool) (string, string, error) {
	sqlText := `SELECT rank,id FROM resources WHERE tenant_id=$1 AND scope=$2 AND deleted_at IS NULL AND id<>$3 AND (rank,id) < ($4,$5) ORDER BY rank DESC,id DESC LIMIT 1`
	if after {
		sqlText = `SELECT rank,id FROM resources WHERE tenant_id=$1 AND scope=$2 AND deleted_at IS NULL AND id<>$3 AND (rank,id) > ($4,$5) ORDER BY rank,id LIMIT 1`
	}
	var r, i string
	err := m.tx.QueryRow(m.q.ctx, sqlText, m.q.ac.Tenant, scope, self, rk, id).Scan(&r, &i)
	if isNoRows(err) {
		return "", "", nil
	}
	return r, i, err
}

// lastRank devolve o maior rank do escopo (excluindo self) ou "".
func (m *mut) lastRank(scope, self string) (string, error) {
	var r string
	err := m.tx.QueryRow(m.q.ctx, `SELECT rank FROM resources WHERE tenant_id=$1 AND scope=$2 AND deleted_at IS NULL AND id<>$3 ORDER BY rank DESC,id DESC LIMIT 1`,
		m.q.ac.Tenant, scope, self).Scan(&r)
	if isNoRows(err) {
		return "", nil
	}
	return r, err
}

// place calcula o rank de `self` no escopo, relativo a before/after (vazios = anexar ao fim).
// O quê: spec/04 §4.6.4 — vizinhos lidos na mesma transação; empate -> rebalanceia e recalcula.
// Onde: criação e todos os `move`.
func (m *mut) place(scope, self, before, after string) (string, error) {
	for attempt := 0; attempt < 2; attempt++ {
		lo, hi, err := m.bounds(scope, self, before, after)
		if err != nil {
			return "", err
		}
		if lo != "" && hi != "" && lo >= hi {
			if err := m.rebalanceScope(scope); err != nil {
				return "", err
			}
			continue
		}
		return rank.Between(lo, hi)
	}
	return "", newErr(500, "internal", "não foi possível calcular rank")
}

// bounds resolve (lo,hi) conforme os parâmetros de posição.
func (m *mut) bounds(scope, self, before, after string) (string, string, error) {
	switch {
	case before == "" && after == "":
		lo, err := m.lastRank(scope, self)
		return lo, "", err
	case after != "":
		a, err := m.scopeRef(scope, after, "/after_id")
		if err != nil || a.ID == self {
			return "", "", orSelf(err, "/after_id")
		}
		hr, hid, err := m.neighbor(scope, self, a.Rank, a.ID, true)
		if err != nil {
			return "", "", err
		}
		if before != "" && before != hid {
			return "", "", vErr("/before_id", "before_id e after_id devem ser vizinhos adjacentes")
		}
		return a.Rank, hr, nil
	default:
		b, err := m.scopeRef(scope, before, "/before_id")
		if err != nil || b.ID == self {
			return "", "", orSelf(err, "/before_id")
		}
		lr, _, err := m.neighbor(scope, self, b.Rank, b.ID, false)
		return lr, b.Rank, err
	}
}

// orSelf devolve err ou, se nil, o 422 de "referência é o próprio recurso".
func orSelf(err error, ptr string) error {
	if err != nil {
		return err
	}
	return vErr(ptr, "não pode referenciar o próprio recurso")
}

// maybeRebalance reescreve o escopo quando o rank passou de SoftLen (spec/04 §4.7.1).
func (m *mut) maybeRebalance(r *row) error {
	if len(r.Rank) > rank.SoftLen {
		return m.rebalanceScope(r.Scope)
	}
	return nil
}

// rebalanceScope redistribui ranks do escopo preservando a ordem (rank,id); cada afetado ganha
// version++ e evento (moved para cards, updated para os demais), changed_fields:["rank"] (§4.7.4).
func (m *mut) rebalanceScope(scope string) error {
	rows, err := m.tx.Query(m.q.ctx, `SELECT `+rowCols+` FROM resources WHERE tenant_id=$1 AND scope=$2 AND deleted_at IS NULL ORDER BY rank,id`,
		m.q.ac.Tenant, scope)
	if err != nil {
		return err
	}
	var all []*row
	for rows.Next() {
		x, err := scanRow(rows)
		if err != nil {
			rows.Close()
			return err
		}
		all = append(all, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	ranks := rank.Rebalance(len(all))
	saved := m.q.origin
	m.q.origin = "akanban-host"
	defer func() { m.q.origin = saved }()
	for i, old := range all {
		if old.Rank == ranks[i] {
			continue
		}
		nu := old.clone()
		nu.Rank = ranks[i]
		verb := "updated"
		if old.Kind == "card" {
			verb = "moved"
		}
		if err := m.update(old, nu, []string{"rank"}, verb); err != nil {
			return err
		}
	}
	return nil
}
