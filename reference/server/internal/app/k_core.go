package app

import (
	"net/http"
	"sort"
	"time"
)

// ----- Workspaces -----

// hListWorkspaces lista os workspaces visíveis ao cliente (GET /workspaces).
func (s *Server) hListWorkspaces(q *req) (*resp, error) {
	inc, err := q.incDeleted()
	if err != nil {
		return nil, err
	}
	o := listOpts{kind: "workspace", mode: "tenant", key: q.ac.Tenant, order: "created", includeDeleted: inc}
	if !q.ac.AllBoards {
		o.useWS = true
		for w := range q.ac.Workspaces {
			o.allowWS = append(o.allowWS, w)
		}
		sort.Strings(o.allowWS)
	}
	if o, err = q.extRefFilter(o); err != nil {
		return nil, err
	}
	return q.paginate(o)
}

// extRefFilter lê ?external_ref=<system>:<id> (primeiro ':' separa) para a listagem.
func (q *req) extRefFilter(o listOpts) (listOpts, error) {
	v := q.r.URL.Query().Get("external_ref")
	if !q.r.URL.Query().Has("external_ref") {
		return o, nil
	}
	sys, id, ok := cutRef(v)
	if !ok || !sysRe.MatchString(sys) {
		return o, errBadRequest("external_ref deve ser <system>:<id>.", "?external_ref")
	}
	o.extSys, o.extID = sys, id
	return o, nil
}

// cutRef separa "system:id" no primeiro ':'.
func cutRef(v string) (string, string, bool) {
	for i := 0; i < len(v); i++ {
		if v[i] == ':' {
			return v[:i], v[i+1:], i > 0 && i+1 < len(v)
		}
	}
	return "", "", false
}

// hCreateWorkspace implementa POST /workspaces (capability workspaces_write).
func (s *Server) hCreateWorkspace(q *req) (*resp, error) {
	body, err := q.parseBody()
	if err != nil {
		return nil, err
	}
	in, errs := validate(schWorkspace, body, true)
	if len(errs) > 0 {
		return nil, errValidation(errs...)
	}
	return q.tx(func(m *mut) (*resp, error) {
		id := newID()
		m.ws = id
		if _, err := m.tx.Exec(q.ctx, `INSERT INTO workspace_seq (tenant_id, workspace_id) VALUES ($1,$2)`, q.ac.Tenant, id); err != nil {
			return nil, err
		}
		r := &row{Kind: "workspace", ID: id, Data: dataOf(in)}
		if err := m.insert(r); err != nil {
			return nil, err
		}
		if _, err := m.tx.Exec(q.ctx, `INSERT INTO workspace_access (client_id, tenant_id, workspace_id) VALUES ($1,$2,$3)`, q.ac.ClientID, q.ac.Tenant, id); err != nil {
			return nil, err
		}
		if _, err := m.tx.Exec(q.ctx, `INSERT INTO principals (tenant_id, workspace_id, id, kind, display_name) VALUES ($1,$2,$3,'bot',$4) ON CONFLICT DO NOTHING`,
			q.ac.Tenant, id, q.ac.Principal, q.ac.ClientID); err != nil {
			return nil, err
		}
		return entityResp(201, q.repr1(m.tx, r), r.Version, "/akanban/v1/workspaces/"+id), nil
	})
}

// hPrincipals lista os principals do workspace por id (GET /workspaces/{wid}/principals).
func (s *Server) hPrincipals(q *req) (*resp, error) {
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
	var after string
	if cur != nil {
		after = cur.ID
	}
	rows, err := s.Pool().Query(q.ctx, `SELECT id, kind, display_name, external_refs FROM principals
		WHERE tenant_id=$1 AND workspace_id=$2 AND id > $3 ORDER BY id LIMIT $4`, q.ac.Tenant, ws.WS, after, n+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []any{}
	for rows.Next() {
		var id, kind, name string
		var refs []any
		if err := rows.Scan(&id, &kind, &name, &refs); err != nil {
			return nil, err
		}
		items = append(items, map[string]any{"id": id, "kind": kind, "display_name": name, "external_refs": refs, "extensions": map[string]any{}})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	more := len(items) > n
	var next any
	if more {
		items = items[:n]
		last, _ := items[n-1].(map[string]any)["id"].(string)
		next = s.encodeCursor(cursorData{Route: q.routeKey(), Tenant: q.ac.Tenant, Filter: filterHash(q.r.URL.Query()), ID: last})
	}
	return &resp{Status: http.StatusOK, Body: map[string]any{"items": items, "next_cursor": next, "has_more": more}}, nil
}

// ----- Boards -----

// hListBoards lista os boards do workspace aos quais o cliente tem grant.
func (s *Server) hListBoards(q *req) (*resp, error) {
	ws, err := q.visible(s.Pool(), "workspace", q.params["id"], false)
	if err != nil {
		return nil, err
	}
	inc, err := q.incDeleted()
	if err != nil {
		return nil, err
	}
	since, err := q.sinceParam()
	if err != nil {
		return nil, err
	}
	o := listOpts{kind: "board", mode: "ws", key: ws.WS, order: "created", includeDeleted: inc, grants: !q.ac.AllBoards, since: since}
	if v := q.r.URL.Query().Get("archived"); q.r.URL.Query().Has("archived") {
		if v != "true" && v != "false" {
			return nil, errBadRequest("archived deve ser true|false.", "?archived")
		}
		o.archived = v
	}
	if o, err = q.extRefFilter(o); err != nil {
		return nil, err
	}
	return q.paginate(o)
}

// buildBoard monta a linha de um board novo.
func buildBoard(m *mut, p *row, in map[string]any) (*row, error) {
	d := dataOf(in)
	def(d, "archived", false)
	c := m.q.s.cfg.Caps
	d["columns_mutable"] = c.Columns && c.ColumnsMutable // efetivo por board (§2.4.3); default = capability do host
	return &row{Kind: "board", Data: d}, nil
}

// listChildren cria o handler de listagem de filhos de um pai visível.
func (s *Server) listChildren(parentKind, kind, mode, order string, filters bool) handler {
	return func(q *req) (*resp, error) {
		p, err := q.visible(s.Pool(), parentKind, q.params["id"], false)
		if err != nil {
			return nil, err
		}
		inc, err := q.incDeleted()
		if err != nil {
			return nil, err
		}
		since, err := q.sinceParam()
		if err != nil {
			return nil, err
		}
		key := p.ID
		o := listOpts{kind: kind, mode: mode, key: key, order: order, includeDeleted: inc, since: since}
		if o, err = q.extRefFilter(o); err != nil {
			return nil, err
		}
		return q.paginate(o)
	}
}

// ----- Labels -----

// buildLabel valida o corpo e monta a linha de label. O quê: construtor do recurso. Onde: POST do recurso via hCreate.
func buildLabel(m *mut, p *row, in map[string]any) (*row, error) {
	return &row{Kind: "label", Board: p.ID, Data: dataOf(in)}, nil
}

// ----- Comments -----

// buildComment valida o corpo e monta a linha de comment. O quê: construtor do recurso. Onde: POST do recurso via hCreate.
func buildComment(m *mut, p *row, in map[string]any) (*row, error) {
	d := dataOf(in)
	def(d, "body_format", "markdown")
	return &row{Kind: "comment", Board: p.Board, Parent: p.ID, Data: d}, nil
}

// prepComment marca edited_at quando o corpo muda.
func prepComment(m *mut, old, nu *row, in map[string]any) ([]string, string, error) {
	if b, ok := in["body"]; ok && b != old.Data["body"] {
		nu.Data["edited_at"] = tsOut(m.now)
	}
	return nil, "updated", nil
}

// ----- Attachments -----

// buildAttachment valida o corpo e monta a linha de attachment. O quê: construtor do recurso. Onde: POST do recurso via hCreate.
func buildAttachment(m *mut, p *row, in map[string]any) (*row, error) {
	return &row{Kind: "attachment", Board: p.Board, Parent: p.ID, Data: dataOf(in)}, nil
}

// ----- Checklists -----

// buildChecklist valida o corpo e monta a linha de checklist. O quê: construtor do recurso. Onde: POST do recurso via hCreate.
func buildChecklist(m *mut, p *row, in map[string]any) (*row, error) {
	d := dataOf(in)
	def(d, "title", "")
	sc := "checklist:" + p.ID
	rk, err := m.place(sc, "", "", "")
	if err != nil {
		return nil, err
	}
	return &row{Kind: "checklist", Board: p.Board, Parent: p.ID, Scope: sc, Rank: rk, Data: d}, nil
}

// buildItem monta um item de checklist (done=true já define done_at).
func buildItem(m *mut, p *row, in map[string]any) (*row, error) {
	if cid, ok := in["checklist_id"].(string); ok && cid != p.ID {
		return nil, vErr("/checklist_id", "deve coincidir com a checklist do caminho")
	}
	if err := m.checkPrincipal(p.WS, in["assignee"], "/assignee"); err != nil {
		return nil, err
	}
	d := dataOf(in, "checklist_id")
	def(d, "done", false)
	if done, _ := d["done"].(bool); done {
		d["done_at"] = tsOut(m.now)
	}
	sc := "item:" + p.ID
	rk, err := m.place(sc, "", "", "")
	if err != nil {
		return nil, err
	}
	return &row{Kind: "checklist_item", Board: p.Board, Parent: p.ID, Scope: sc, Rank: rk, Data: d}, nil
}

// prepItem mantém done_at coerente com done e valida o assignee.
func prepItem(m *mut, old, nu *row, in map[string]any) ([]string, string, error) {
	if a, ok := in["assignee"]; ok {
		if err := m.checkPrincipal(old.WS, a, "/assignee"); err != nil {
			return nil, "", err
		}
	}
	if d, ok := in["done"].(bool); ok {
		if d && old.Data["done"] != true {
			nu.Data["done_at"] = tsOut(m.now)
		} else if !d {
			delete(nu.Data, "done_at")
		}
	}
	return nil, "updated", nil
}

// checkPrincipal exige que o principal exista no workspace (422 com pointer).
func (m *mut) checkPrincipal(ws string, v any, ptr string) error {
	id, _ := v.(string)
	if id == "" {
		return nil
	}
	var n int
	if err := m.tx.QueryRow(m.q.ctx, `SELECT count(*) FROM principals WHERE tenant_id=$1 AND workspace_id=$2 AND id=$3`,
		m.q.ac.Tenant, ws, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return vErr(ptr, "principal desconhecido no workspace")
	}
	return nil
}

// ----- Dependencies -----

// buildDependency valida alvo, auto-laço e ciclo (422 dependency-cycle); unicidade vira 409 via índice.
func buildDependency(m *mut, p *row, in map[string]any) (*row, error) {
	to, _ := in["depends_on_card_id"].(string)
	if to == p.ID {
		return nil, newErr(422, "dependency-cycle", "Um card não pode depender de si mesmo.")
	}
	t, err := getRow(m.q.ctx, m.tx, m.q.ac.Tenant, to)
	if err != nil {
		return nil, err
	}
	if t == nil || t.Kind != "card" || t.DeletedAt != nil || t.WS != p.WS || !m.q.ac.canSee(t) {
		return nil, vErr("/depends_on_card_id", "card de destino inexistente ou inacessível")
	}
	var cyc bool
	err = m.tx.QueryRow(m.q.ctx, `WITH RECURSIVE g AS (
		SELECT data->>'depends_on_card_id' AS nxt FROM resources WHERE tenant_id=$1 AND kind='dependency' AND deleted_at IS NULL AND parent_id=$2
		UNION SELECT r.data->>'depends_on_card_id' FROM resources r JOIN g ON r.parent_id=g.nxt WHERE r.tenant_id=$1 AND r.kind='dependency' AND r.deleted_at IS NULL)
		SELECT EXISTS (SELECT 1 FROM g WHERE nxt=$3)`, m.q.ac.Tenant, to, p.ID).Scan(&cyc)
	if err != nil {
		return nil, err
	}
	if cyc {
		return nil, newErr(422, "dependency-cycle", "A dependência criaria um ciclo.")
	}
	d := dataOf(in)
	def(d, "type", "finish_to_start")
	return &row{Kind: "dependency", Board: p.Board, Parent: p.ID, Data: d}, nil
}

var _ = time.Second
