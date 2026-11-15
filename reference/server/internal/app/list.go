package app

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

const pageDefault, pageMax = 50, 200

// listOpts descreve uma listagem keyset sobre resources (consulta estática; filtros opcionais por NULL).
type listOpts struct {
	kind, mode, key, order string // mode: board|parent|ws|tenant; order: rank|created
	includeDeleted         bool
	col, assignee, label   string
	parentCard             string
	extSys, extID, text    string
	archived               string
	since                  *time.Time
	grants                 bool // aplicar filtro de grants por board_id
	allowWS                []string
	useWS                  bool
}

const listSQL = `SELECT kind,id,workspace_id,board_id,parent_id,column_id,scope,rank,ck,origin,created_by,version,seq,created_at,updated_at,deleted_at,data,k1,k2 FROM (
 SELECT r.*,
  CASE $3::text WHEN 'rank' THEN COALESCE(c.rank,'') WHEN 'updated' THEN to_char(r.updated_at AT TIME ZONE 'UTC','YYYYMMDDHH24MISS.US') ELSE r.ck END AS k1,
  CASE $3::text WHEN 'rank' THEN r.rank ELSE '' END AS k2
 FROM resources r LEFT JOIN resources c ON c.tenant_id=r.tenant_id AND c.id=r.column_id
 WHERE r.tenant_id=$1 AND r.kind=$2
  AND (CASE $4::text WHEN 'board' THEN r.board_id WHEN 'parent' THEN r.parent_id WHEN 'ws' THEN r.workspace_id ELSE $5::text END)=$5::text
  AND ($6::bool OR r.deleted_at IS NULL)
  AND ($7::text IS NULL OR r.column_id=$7)
  AND ($8::text IS NULL OR r.data->'assignees' ? $8)
  AND ($9::text IS NULL OR r.data->'label_ids' ? $9)
  AND ($10::text IS NULL OR ($10='null' AND r.parent_id IS NULL) OR r.parent_id=$10)
  AND ($11::timestamptz IS NULL OR r.updated_at > $11)
  AND ($12::text IS NULL OR r.data->'external_refs' @> jsonb_build_array(jsonb_build_object('system',$12::text,'id',$13::text)))
  AND ($14::text IS NULL OR strpos(lower(coalesce(r.data->>'title','')||' '||coalesce(r.data->>'description','')), lower($14))>0)
  AND (NOT $15::bool OR r.board_id = ANY($16::text[]))
  AND ($17::text IS NULL OR r.data->>'archived'=$17)
  AND ($18::text[] IS NULL OR r.workspace_id = ANY($18))
) t WHERE (NOT $19::bool OR (t.k1,t.k2,t.id) > ($20::text,$21::text,$22::text))
ORDER BY t.k1,t.k2,t.id LIMIT $23`

// pageLimit lê e clampa ?limit (inválido -> 400) e anuncia o efetivo em X-Page-Limit.
func (q *req) pageLimit() (int, error) {
	n := pageDefault
	if v := q.r.URL.Query().Get("limit"); v != "" || q.r.URL.Query().Has("limit") {
		x, err := strconv.Atoi(v)
		if err != nil || x <= 0 {
			return 0, errBadRequest("limit deve ser inteiro > 0.", "?limit")
		}
		n = x
	}
	if n > pageMax {
		n = pageMax
	}
	q.w.Header().Set("X-Page-Limit", strconv.Itoa(n))
	return n, nil
}

// routeKey identifica a rota+recurso para amarrar o cursor.
func (q *req) routeKey() string {
	var b strings.Builder
	b.WriteString(q.route.pattern)
	for _, k := range q.route.params {
		b.WriteString("|" + q.params[k])
	}
	return b.String()
}

// readCursor decodifica ?cursor= se presente.
func (q *req) readCursor() (*cursorData, error) {
	raw := q.r.URL.Query().Get("cursor")
	if raw == "" {
		return nil, nil
	}
	c, e := q.s.decodeCursor(raw, q.routeKey(), q.ac.Tenant, filterHash(q.r.URL.Query()))
	if e != nil {
		return nil, e
	}
	return c, nil
}

// boolParam lê um booleano de query ("true"/"false"); vazio -> false; inválido -> 400.
func (q *req) boolParam(name string) (bool, error) {
	switch v := q.r.URL.Query().Get(name); v {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	default:
		return false, errBadRequest(name+" deve ser true|false.", "?"+name)
	}
}

// paginate executa a listagem keyset e monta {items,next_cursor,has_more}.
// O quê: paginação keyset com cursor assinado, X-Page-Limit e ordem (rank,id) ou (created,id).
// Onde: todas as listagens de recursos de resources.
func (q *req) paginate(o listOpts) (*resp, error) {
	n, err := q.pageLimit()
	if err != nil {
		return nil, err
	}
	cur, err := q.readCursor()
	if err != nil {
		return nil, err
	}
	var since any
	order := o.order
	if o.since != nil { // modo polling: updated_at estritamente maior, ordem (updated_at, id) — spec/05 §5.11.2
		since, order = *o.since, "updated"
	}
	var cd cursorData
	if cur != nil {
		cd = *cur
		if order == "rank" && q.s.cfg.Caps.Derived() {
			q.refreshRankKey(&cd)
		}
	}
	var ws any
	if o.useWS {
		ws = o.allowWS
		if o.allowWS == nil {
			ws = []string{}
		}
	}
	rows, err := q.s.Pool().Query(q.ctx, listSQL, q.ac.Tenant, o.kind, order, o.mode, o.key, o.includeDeleted,
		nilIfEmpty(o.col), nilIfEmpty(o.assignee), nilIfEmpty(o.label), nilIfEmpty(o.parentCard), since,
		nilIfEmpty(o.extSys), o.extID, nilIfEmpty(o.text), o.grants, q.ac.BoardList, nilIfEmpty(o.archived), ws,
		cur != nil, cd.K1, cd.K2, cd.ID, n+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rs []*row
	var ks [][2]string
	for rows.Next() {
		var x row
		var board, parent, column, origin *string
		var k1, k2 string
		if err := rows.Scan(&x.Kind, &x.ID, &x.WS, &board, &parent, &column, &x.Scope, &x.Rank, &x.CK, &origin, &x.CreatedBy,
			&x.Version, &x.Seq, &x.CreatedAt, &x.UpdatedAt, &x.DeletedAt, &x.Data, &k1, &k2); err != nil {
			return nil, err
		}
		x.Board, x.Parent, x.Column, x.Origin = str(board), str(parent), str(column), str(origin)
		x.CreatedAt, x.UpdatedAt = x.CreatedAt.UTC(), x.UpdatedAt.UTC()
		if x.DeletedAt != nil {
			t := x.DeletedAt.UTC()
			x.DeletedAt = &t
		}
		rs, ks = append(rs, &x), append(ks, [2]string{k1, k2})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return q.page(rs, ks, n), nil
}

// page corta n itens, calcula has_more/next_cursor e serializa as representações.
func (q *req) page(rs []*row, ks [][2]string, n int) *resp {
	more := len(rs) > n
	if more {
		rs, ks = rs[:n], ks[:n]
	}
	var next any
	if more {
		last := len(rs) - 1
		next = q.s.encodeCursor(cursorData{Route: q.routeKey(), Tenant: q.ac.Tenant, Filter: filterHash(q.r.URL.Query()),
			K1: ks[last][0], K2: ks[last][1], ID: rs[last].ID})
	}
	return &resp{Status: http.StatusOK, Body: map[string]any{
		"items": reprMany(q.ctx, q.s.Pool(), q.ac.Tenant, rs), "next_cursor": next, "has_more": more}}
}

// incDeleted lê ?include_deleted; true exige sync OU polling (senão 501 capability-unsupported, spec/08 §8.3).
// O quê: parâmetro + gate de capability. Onde: todas as listagens com tombstones.
func (q *req) incDeleted() (bool, error) {
	inc, err := q.boolParam("include_deleted")
	if err != nil {
		return false, err
	}
	if c := q.s.cfg.Caps; inc && !c.Sync && !c.Polling {
		return false, newErr(501, "capability-unsupported", "capability 'polling' (or 'sync') not supported")
	}
	return inc, nil
}

// sinceParam lê ?updated_since (RFC 3339); presente exige a capability polling (senão 501); inválido => 400.
// O quê: base do sync por polling (spec/07 §7.13). Onde: listagens de boards, columns, cards e labels.
func (q *req) sinceParam() (*time.Time, error) {
	qs := q.r.URL.Query()
	if !qs.Has("updated_since") {
		return nil, nil
	}
	if !q.s.cfg.Caps.Polling {
		return nil, newErr(501, "capability-unsupported", "capability 'polling' not supported")
	}
	t, err := time.Parse(time.RFC3339Nano, qs.Get("updated_since"))
	if err != nil {
		return nil, errBadRequest("updated_since deve ser RFC 3339.", "?updated_since")
	}
	return &t, nil
}

// refreshRankKey, em servidor derived, troca a chave (rank) gravada no cursor pela chave ATUAL do item que o
// ancora: ranks densos são reescritos por moves, então o keyset por rank gravado deslocaria as páginas seguintes
// (spec/05 §5.3.2.6). Item sumido/excluído mantém a chave gravada.
// O quê: cursor ancorado no id, não no valor do rank. Onde: paginate (order=rank, derived).
func (q *req) refreshRankKey(cd *cursorData) {
	var k1, k2 string
	err := q.s.Pool().QueryRow(q.ctx, `SELECT COALESCE(c.rank,''), r.rank FROM resources r
		LEFT JOIN resources c ON c.tenant_id=r.tenant_id AND c.id=r.column_id
		WHERE r.tenant_id=$1 AND r.id=$2 AND r.deleted_at IS NULL`, q.ac.Tenant, cd.ID).Scan(&k1, &k2)
	if err == nil {
		cd.K1, cd.K2 = k1, k2
	}
}
