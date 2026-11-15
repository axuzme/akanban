package app

import (
	"net/http"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

type pgxRows = pgx.Rows

const incSQL = `SELECT ` + rowCols + ` FROM resources WHERE tenant_id=$1 AND workspace_id=$2 AND seq > $3 AND seq <= $7
 AND (kind='workspace' OR $4::bool OR board_id = ANY($5::text[])) ORDER BY seq LIMIT $6`

// hChanges implementa GET /workspaces/{wid}/changes: feed por seq, ressincronização completa e 410.
// O quê: sem cursor = snapshot por seq até a marca d'água, depois incremental; cursor vencido -> 410.
// Onde: sync L3.
func (s *Server) hChanges(q *req) (*resp, error) {
	ws, err := q.visible(s.Pool(), "workspace", q.params["id"], false)
	if err != nil {
		return nil, err
	}
	n, err := q.pageLimit()
	if err != nil {
		return nil, err
	}
	cur, err := q.readCursor()
	if err != nil {
		return nil, err
	}
	var last, purged int64
	if err := s.Pool().QueryRow(q.ctx, `SELECT last, purged_upto FROM workspace_seq WHERE tenant_id=$1 AND workspace_id=$2`,
		q.ac.Tenant, ws.WS).Scan(&last, &purged); err != nil {
		return nil, err
	}
	if cur != nil && cur.Mode == "inc" && cur.N3 < purged {
		return nil, newErr(410, "cursor-expired", "Cursor além da retenção; ressincronize do zero (sem cursor).")
	}
	if cur == nil {
		cur = &cursorData{Mode: "snap", WM: last} // ressincronização completa: feed por seq até a marca d'água
	}
	rows, err := q.changeRows(ws.WS, cur, last, n+1)
	if err != nil {
		return nil, err
	}
	return q.changesBody(cur, rows, n, last), nil
}

// changeRow é uma entrada do feed: um recurso (r) ou um reorder (ro), ordenadas por seq.
type changeRow struct {
	r   *row
	ro  *reorderRow
	seq int64
}

// reorderRow é um item op:"reorder" persistido (só modo derived).
type reorderRow struct {
	Board, Column, Origin string
	IDs                   []string
	Rev                   string
	At                    time.Time
}

// changeRows consulta o feed incremental (seq > cursor) já filtrado pelos grants do cliente.
func (q *req) changeRows(ws string, cur *cursorData, last int64, limit int) ([]changeRow, error) {
	upper := last
	if cur.Mode == "snap" {
		upper = cur.WM
	}
	rows, err := q.s.Pool().Query(q.ctx, incSQL, q.ac.Tenant, ws, cur.N3, q.ac.AllBoards, q.ac.BoardList, limit, upper)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []changeRow
	for rows.Next() {
		var x row
		var board, parent, column, origin *string
		if err := rows.Scan(&x.Kind, &x.ID, &x.WS, &board, &parent, &column, &x.Scope, &x.Rank, &x.CK, &origin, &x.CreatedBy,
			&x.Version, &x.Seq, &x.CreatedAt, &x.UpdatedAt, &x.DeletedAt, &x.Data); err != nil {
			return nil, err
		}
		x.Board, x.Parent, x.Column, x.Origin = str(board), str(parent), str(column), str(origin)
		x.CreatedAt, x.UpdatedAt = x.CreatedAt.UTC(), x.UpdatedAt.UTC()
		if x.DeletedAt != nil {
			t := x.DeletedAt.UTC()
			x.DeletedAt = &t
		}
		out = append(out, changeRow{r: &x, seq: x.Seq})
	}
	if err := rows.Err(); err != nil || cur.Mode != "inc" {
		return out, err
	}
	return q.withReorders(out, ws, cur, upper, limit)
}

const reorderSQL = `SELECT seq, board_id, column_id, ordered_ids, order_revision, COALESCE(origin,''), at FROM reorders
 WHERE tenant_id=$1 AND workspace_id=$2 AND seq > $3 AND seq <= $4 AND ($5::bool OR board_id = ANY($6::text[])) ORDER BY seq LIMIT $7`

// withReorders intercala os itens op:"reorder" (seq próprio) ao feed incremental, ordena por seq e corta no limite.
// O quê: o snapshot (sem cursor) é estado e não os inclui; só o incremental. Onde: changeRows (sync L3 derived).
func (q *req) withReorders(out []changeRow, ws string, cur *cursorData, upper int64, limit int) ([]changeRow, error) {
	rows, err := q.s.Pool().Query(q.ctx, reorderSQL, q.ac.Tenant, ws, cur.N3, upper, q.ac.AllBoards, q.ac.BoardList, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ro reorderRow
		var seq int64
		if err := rows.Scan(&seq, &ro.Board, &ro.Column, &ro.IDs, &ro.Rev, &ro.Origin, &ro.At); err != nil {
			return nil, err
		}
		ro.At = ro.At.UTC()
		out = append(out, changeRow{ro: &ro, seq: seq})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].seq < out[j].seq })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// changesBody monta a página {items,next_cursor,has_more,high_watermark}.
func (q *req) changesBody(cur *cursorData, rows []changeRow, n int, last int64) *resp {
	more := len(rows) > n
	if more {
		rows = rows[:n]
	}
	var rs []*row
	for _, c := range rows {
		if c.r != nil {
			rs = append(rs, c.r)
		}
	}
	reprs := reprMany(q.ctx, q.s.Pool(), q.ac.Tenant, rs)
	items := make([]any, len(rows))
	k := 0
	for i, c := range rows {
		if c.r == nil {
			items[i] = q.reorderItem(c)
			continue
		}
		items[i] = changeItem(c.r, reprs[k])
		k++
	}
	next := cursorData{Route: q.routeKey(), Tenant: q.ac.Tenant, Filter: filterHash(q.r.URL.Query()), Mode: cur.Mode, WM: cur.WM, N3: cur.N3}
	if len(rows) > 0 {
		next.N3 = rows[len(rows)-1].seq
	}
	if cur.Mode == "snap" && !more {
		next.Mode, next.N3 = "inc", cur.WM
		more = last > cur.WM
	}
	return &resp{Status: http.StatusOK, Body: map[string]any{"items": items, "next_cursor": q.s.encodeCursor(next),
		"has_more": more, "high_watermark": last}}
}

// changeItem converte uma linha em item do feed (upsert com representação completa; delete mínimo).
func changeItem(r *row, rep any) map[string]any {
	it := map[string]any{"seq": r.Seq, "resource": r.Kind, "id": r.ID, "version": r.Version,
		"at": tsOut(r.UpdatedAt), "origin": nilIfEmpty(r.Origin)}
	if r.DeletedAt != nil {
		it["op"] = "delete"
		it["at"] = tsOut(*r.DeletedAt)
		it["data"] = map[string]any{"id": r.ID, "deleted_at": tsOut(*r.DeletedAt)}
		return it
	}
	it["op"], it["data"] = "upsert", rep
	return it
}

// reorderItem converte um reorder em item do feed: version:null (spec/07 §7.7.2.8 e suíte AK-STAB-003; o
// schema change-item.json/exemplo trazem a versão da coluna — divergência registrada); data = {ordered_ids, order_revision}.
func (q *req) reorderItem(c changeRow) map[string]any {
	ro := c.ro
	return map[string]any{"seq": c.seq, "resource": "column", "id": ro.Column, "op": "reorder", "version": nil,
		"at": tsOut(ro.At), "origin": nilIfEmpty(ro.Origin),
		"data": map[string]any{"ordered_ids": ro.IDs, "order_revision": ro.Rev}}
}
