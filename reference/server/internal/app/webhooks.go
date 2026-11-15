package app

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

// eventTypes lista os tipos de evento anunciados no discovery (spec/06 §6.3).
var eventTypes = func() []string {
	var out []string
	for _, r := range []string{"board", "column", "card", "checklist", "checklist_item", "label", "custom_field", "comment", "attachment", "dependency"} {
		for _, v := range []string{"created", "updated", "deleted"} {
			out = append(out, "akanban.v1."+r+"."+v)
		}
	}
	return append(out, "akanban.v1.workspace.updated", "akanban.v1.card.moved", "akanban.v1.webhook.ping")
}()

// eventTypeList devolve os tipos anunciados; column.reordered só existe em derived com feed (spec/06 §6.3.4).
// O quê: lista efetiva de event_types do servidor. Onde: discovery e validação de subscription.
func (s *Server) eventTypeList() []string {
	out := append([]string{}, eventTypes...)
	if s.cfg.Caps.Derived() && s.cfg.Caps.Sync {
		out = append(out, "akanban.v1.column.reordered")
	}
	return out
}

// subRow é a visão de uma subscription usada no fan-out.
type subRow struct {
	ID, ClientID, URL, State string
	Types, Boards            []string
}

// wants informa se a subscription aceita o tipo e o board do evento.
func (s subRow) wants(typ, board string) bool {
	ok := false
	for _, t := range s.Types {
		if t == "*" || t == typ {
			ok = true
		}
	}
	if !ok {
		return false
	}
	if len(s.Boards) == 0 || board == "" {
		return len(s.Boards) == 0 || board == ""
	}
	for _, b := range s.Boards {
		if b == board {
			return true
		}
	}
	return false
}

// loadSubs carrega (uma vez por transação) as subscriptions ativas/pausadas do tenant.
func (m *mut) loadSubs() ([]subRow, error) {
	if m.subsOK {
		return m.subs, nil
	}
	rows, err := m.tx.Query(m.q.ctx, `SELECT id, client_id, url, state, event_types, board_ids FROM webhook_subscriptions
		WHERE tenant_id=$1 AND state IN ('active','paused')`, m.q.ac.Tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var x subRow
		if err := rows.Scan(&x.ID, &x.ClientID, &x.URL, &x.State, &x.Types, &x.Boards); err != nil {
			return nil, err
		}
		m.subs = append(m.subs, x)
	}
	m.subsOK = true
	return m.subs, rows.Err()
}

const subCols = `id, client_id, url, event_types, board_ids, state, version, created_at, updated_at, extensions, secret_current`

// subFull é a linha completa de uma subscription.
type subFull struct {
	ID, ClientID, URL, State string
	Types, Boards            []string
	Version                  int
	Created, Updated         time.Time
	Ext                      map[string]any
	secret                   []byte
}

// scanSub lê uma subscription.
func scanSub(r interface{ Scan(...any) error }) (*subFull, error) {
	var x subFull
	err := r.Scan(&x.ID, &x.ClientID, &x.URL, &x.Types, &x.Boards, &x.State, &x.Version, &x.Created, &x.Updated, &x.Ext, &x.secret)
	return &x, err
}

// subRepr devolve a representação pública (secret só quando revealed != "").
func subRepr(x *subFull, revealed string) map[string]any {
	b := x.Boards
	if b == nil {
		b = []string{}
	}
	out := map[string]any{"id": x.ID, "version": x.Version, "url": x.URL, "event_types": x.Types, "board_ids": b,
		"state": x.State, "created_at": tsOut(x.Created), "updated_at": tsOut(x.Updated), "extensions": x.Ext}
	if revealed != "" {
		out["secret"] = revealed
	}
	return out
}

// ownSub carrega a subscription do próprio cliente (outro cliente/tenant -> 404).
func (q *req) ownSub(db dbq, id string) (*subFull, error) {
	if !idRe.MatchString(id) {
		return nil, errNotFound()
	}
	x, err := scanSub(db.QueryRow(q.ctx, `SELECT `+subCols+` FROM webhook_subscriptions WHERE tenant_id=$1 AND client_id=$2 AND id=$3`,
		q.ac.Tenant, q.ac.ClientID, id))
	if isNoRows(err) {
		return nil, errNotFound()
	}
	return x, err
}

// newSecret gera 32 bytes aleatórios em base64url (43 caracteres).
func newSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// subValidate valida event_types, board_ids e a URL de destino (SSRF), devolvendo valores tipados.
func (q *req) subValidate(in map[string]any, rawURL string) (types, boards []string, errs []fieldErr) {
	if rawURL != "" {
		if err := q.s.checkTarget(q.ctx, rawURL); err != nil {
			errs = append(errs, fieldErr{"/url", err.Error()})
		}
	}
	if v, ok := in["event_types"].([]any); ok {
		known := map[string]bool{"*": true}
		for _, t := range q.s.eventTypeList() {
			known[t] = true
		}
		for i, e := range v {
			t, _ := e.(string)
			if !known[t] {
				errs = append(errs, fieldErr{"/event_types/" + itoa(i), "tipo de evento desconhecido"})
			}
			types = append(types, t)
		}
	}
	if v, ok := in["board_ids"].([]any); ok {
		for i, e := range v {
			b, _ := e.(string)
			if !q.ac.canBoard(b) {
				errs = append(errs, fieldErr{"/board_ids/" + itoa(i), "board inexistente ou sem grant"})
			}
			boards = append(boards, b)
		}
	}
	return types, boards, errs
}

// hCreateSub implementa POST /webhook-subscriptions (secret devolvido UMA vez).
func (s *Server) hCreateSub(q *req) (*resp, error) {
	body, err := q.parseBody()
	if err != nil {
		return nil, err
	}
	in, errs := validate(schSub, body, true)
	rawURL, _ := in["url"].(string)
	types, boards, e2 := q.subValidate(in, rawURL)
	if errs = append(errs, e2...); len(errs) > 0 {
		return nil, errValidation(errs...)
	}
	secret, err := newSecret()
	if err != nil {
		return nil, err
	}
	return q.tx(func(m *mut) (*resp, error) {
		var n int
		if err := m.tx.QueryRow(q.ctx, `SELECT count(*) FROM webhook_subscriptions WHERE tenant_id=$1 AND client_id=$2`,
			q.ac.Tenant, q.ac.ClientID).Scan(&n); err != nil {
			return nil, err
		}
		if n >= webhookMaxSubs {
			return nil, newErr(409, "conflict", "Limite de subscriptions atingido.")
		}
		ext, _ := in["extensions"].(map[string]any)
		if ext == nil {
			ext = map[string]any{}
		}
		id := newID()
		if _, err := m.tx.Exec(q.ctx, `INSERT INTO webhook_subscriptions (tenant_id,id,client_id,url,event_types,board_ids,secret_current,state,version,extensions,created_at,updated_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,'active',1,$8,$9,$9)`, q.ac.Tenant, id, q.ac.ClientID, rawURL, types, nonNil(boards),
			s.secrets.seal([]byte(secret)), ext, m.now); err != nil {
			return nil, err
		}
		x, err := scanSub(m.tx.QueryRow(q.ctx, `SELECT `+subCols+` FROM webhook_subscriptions WHERE tenant_id=$1 AND id=$2`, q.ac.Tenant, id))
		if err != nil {
			return nil, err
		}
		return entityResp(201, subRepr(x, secret), x.Version, "/akanban/v1/webhook-subscriptions/"+id), nil
	})
}

const webhookMaxSubs = 20

// nonNil garante slice não nulo para colunas NOT NULL.
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// hListSubs lista as subscriptions do cliente por (created_at,id).
func (s *Server) hListSubs(q *req) (*resp, error) {
	n, err := q.pageLimit()
	if err != nil {
		return nil, err
	}
	cur, err := q.readCursor()
	if err != nil {
		return nil, err
	}
	var c cursorData
	if cur != nil {
		c = *cur
	}
	rows, err := s.Pool().Query(q.ctx, `SELECT `+subCols+`, to_char(created_at AT TIME ZONE 'UTC','YYYYMMDDHH24MISS.US') AS ck
		FROM webhook_subscriptions WHERE tenant_id=$1 AND client_id=$2
		AND (NOT $3::bool OR (to_char(created_at AT TIME ZONE 'UTC','YYYYMMDDHH24MISS.US') COLLATE "C", id) > ($4::text, $5::text))
		ORDER BY ck, id LIMIT $6`, q.ac.Tenant, q.ac.ClientID, cur != nil, c.K1, c.ID, n+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []any{}
	var lastCK, lastID string
	for rows.Next() {
		var x subFull
		var ck string
		if err := rows.Scan(&x.ID, &x.ClientID, &x.URL, &x.Types, &x.Boards, &x.State, &x.Version, &x.Created, &x.Updated, &x.Ext, &x.secret, &ck); err != nil {
			return nil, err
		}
		x.Created, x.Updated = x.Created.UTC(), x.Updated.UTC()
		if len(items) < n {
			items = append(items, subRepr(&x, ""))
			lastCK, lastID = ck, x.ID
		} else {
			return q.listOut(items, lastCK, lastID, true), nil
		}
	}
	return q.listOut(items, lastCK, lastID, false), rows.Err()
}

// listOut monta {items,next_cursor,has_more} com cursor (k1,id).
func (q *req) listOut(items []any, k1, id string, more bool) *resp {
	var next any
	if more {
		next = q.s.encodeCursor(cursorData{Route: q.routeKey(), Tenant: q.ac.Tenant, Filter: filterHash(q.r.URL.Query()), K1: k1, ID: id})
	}
	return &resp{Status: http.StatusOK, Body: map[string]any{"items": items, "next_cursor": next, "has_more": more}}
}

// hGetSub implementa GET /webhook-subscriptions/{id}.
func (s *Server) hGetSub(q *req) (*resp, error) {
	x, err := q.ownSub(s.Pool(), q.params["id"])
	if err != nil {
		return nil, err
	}
	x.Created, x.Updated = x.Created.UTC(), x.Updated.UTC()
	return entityResp(200, subRepr(x, ""), x.Version, ""), nil
}

// hPatchSub implementa PATCH (url, event_types, board_ids, state active|disabled) com If-Match.
func (s *Server) hPatchSub(q *req) (*resp, error) {
	cur, err := q.ownSub(s.Pool(), q.params["id"])
	if err != nil {
		return nil, err
	}
	if err := q.subIfMatch(cur); err != nil {
		return nil, err
	}
	body, err := q.parseBody()
	if err != nil {
		return nil, err
	}
	in, errs := validate(schSubPatch, body, false)
	rawURL, _ := in["url"].(string)
	types, boards, e2 := q.subValidate(in, rawURL)
	if st, _ := in["state"].(string); st == "paused" {
		e2 = append(e2, fieldErr{"/state", "somente active|disabled podem ser definidos"})
	}
	if errs = append(errs, e2...); len(errs) > 0 {
		return nil, errValidation(errs...)
	}
	return q.tx(func(m *mut) (*resp, error) { return q.patchSubTx(m, cur.ID, in, rawURL, types, boards) })
}

// subIfMatch aplica If-Match à subscription (428/412 com current).
func (q *req) subIfMatch(x *subFull) error {
	h := q.r.Header.Get("If-Match")
	switch {
	case h == "":
		return newErr(428, "precondition-required", "If-Match é obrigatório.")
	case h == "*" || h == etag(x.Version):
		return nil
	}
	e := newErr(412, "version-conflict", "If-Match não corresponde à versão atual.")
	e.Headers = map[string]string{"ETag": etag(x.Version)}
	x.Created, x.Updated = x.Created.UTC(), x.Updated.UTC()
	e.Extra = map[string]any{"current": subRepr(x, "")}
	return e
}

// patchSubTx aplica o patch relendo a linha com FOR UPDATE.
func (q *req) patchSubTx(m *mut, id string, in map[string]any, rawURL string, types, boards []string) (*resp, error) {
	x, err := scanSub(m.tx.QueryRow(q.ctx, `SELECT `+subCols+` FROM webhook_subscriptions WHERE tenant_id=$1 AND client_id=$2 AND id=$3 FOR UPDATE`,
		q.ac.Tenant, q.ac.ClientID, id))
	if isNoRows(err) {
		return nil, errNotFound()
	}
	if err != nil {
		return nil, err
	}
	if err := q.subIfMatch(x); err != nil {
		return nil, err
	}
	if rawURL != "" {
		x.URL = rawURL
	}
	if _, ok := in["event_types"]; ok {
		x.Types = types
	}
	if _, ok := in["board_ids"]; ok {
		x.Boards = nonNil(boards)
	}
	if e, ok := in["extensions"].(map[string]any); ok {
		x.Ext = mergeKeys(x.Ext, e)
	}
	failures := -1
	if st, ok := in["state"].(string); ok {
		if st == "active" {
			failures = 0
		}
		x.State = st
	}
	row := m.tx.QueryRow(q.ctx, `UPDATE webhook_subscriptions SET url=$4,event_types=$5,board_ids=$6,state=$7,extensions=$8,version=version+1,updated_at=$9,
		failures=CASE WHEN $10::int >= 0 THEN $10 ELSE failures END WHERE tenant_id=$1 AND client_id=$2 AND id=$3 RETURNING `+subCols,
		q.ac.Tenant, q.ac.ClientID, id, x.URL, x.Types, nonNil(x.Boards), x.State, x.Ext, m.now, failures)
	y, err := scanSub(row)
	if err != nil {
		return nil, err
	}
	y.Created, y.Updated = y.Created.UTC(), y.Updated.UTC()
	return entityResp(200, subRepr(y, ""), y.Version, ""), nil
}

// hDeleteSub implementa DELETE: remove a subscription e descarta entregas pendentes (204).
func (s *Server) hDeleteSub(q *req) (*resp, error) {
	x, err := q.ownSub(s.Pool(), q.params["id"])
	if err != nil {
		return nil, err
	}
	if err := q.subIfMatch(x); err != nil {
		return nil, err
	}
	return q.tx(func(m *mut) (*resp, error) {
		if _, err := m.tx.Exec(q.ctx, `DELETE FROM deliveries WHERE tenant_id=$1 AND subscription_id=$2`, q.ac.Tenant, x.ID); err != nil {
			return nil, err
		}
		if _, err := m.tx.Exec(q.ctx, `DELETE FROM webhook_subscriptions WHERE tenant_id=$1 AND client_id=$2 AND id=$3`, q.ac.Tenant, q.ac.ClientID, x.ID); err != nil {
			return nil, err
		}
		return &resp{Status: http.StatusNoContent}, nil
	})
}

// hRotate implementa POST .../rotate-secret: novo secret (devolvido uma vez); o antigo vale por 24h.
func (s *Server) hRotate(q *req) (*resp, error) {
	x, err := q.ownSub(s.Pool(), q.params["id"])
	if err != nil {
		return nil, err
	}
	secret, err := newSecret()
	if err != nil {
		return nil, err
	}
	return q.tx(func(m *mut) (*resp, error) {
		y, err := scanSub(m.tx.QueryRow(q.ctx, `UPDATE webhook_subscriptions SET secret_previous=secret_current, previous_until=$4, secret_current=$5,
			version=version+1, updated_at=$6 WHERE tenant_id=$1 AND client_id=$2 AND id=$3 RETURNING `+subCols,
			q.ac.Tenant, q.ac.ClientID, x.ID, m.now.Add(24*time.Hour), s.secrets.seal([]byte(secret)), m.now))
		if err != nil {
			return nil, err
		}
		y.Created, y.Updated = y.Created.UTC(), y.Updated.UTC()
		return entityResp(200, subRepr(y, secret), y.Version, ""), nil
	})
}

// hPing implementa POST .../ping: enfileira um webhook.ping real (202 com a delivery).
func (s *Server) hPing(q *req) (*resp, error) {
	x, err := q.ownSub(s.Pool(), q.params["id"])
	if err != nil {
		return nil, err
	}
	if x.State == "disabled" {
		return nil, newErr(409, "conflict", "Subscription desativada.")
	}
	return q.tx(func(m *mut) (*resp, error) {
		ws := x.ID
		_ = m.tx.QueryRow(q.ctx, `SELECT workspace_id FROM workspace_seq WHERE tenant_id=$1 ORDER BY workspace_id LIMIT 1`, q.ac.Tenant).Scan(&ws)
		eid := newID()
		ev := map[string]any{"specversion": "1.0", "id": eid, "source": s.cfg.BaseURL + "/akanban/v1/workspaces/" + ws,
			"type": "akanban.v1.webhook.ping", "time": tsOut(m.now), "subject": x.ID, "datacontenttype": "application/json",
			"akanbanworkspace": ws, "akanbanseq": 0, "data": map[string]any{"resource": "workspace", "id": ws, "version": 1,
				"prior_version": nil, "changed_fields": []string{}, "board_id": nil, "snapshot": nil}}
		body, _ := json.Marshal(ev)
		did := newID()
		if _, err := m.tx.Exec(q.ctx, `INSERT INTO deliveries (tenant_id,id,subscription_id,event_id,event_type,payload,state,attempt,next_attempt_at,created_at,ck)
			VALUES ($1,$2,$3,$4,'akanban.v1.webhook.ping',$5,'pending',0,$6,$6,$7)`, q.ac.Tenant, did, x.ID, eid, body, m.now, ckOf(m.now)); err != nil {
			return nil, err
		}
		d, err := loadDelivery(q, m.tx, x.ID, did)
		if err != nil {
			return nil, err
		}
		return &resp{Status: http.StatusAccepted, Body: d}, nil
	})
}

// loadDelivery devolve a representação pública de uma delivery.
func loadDelivery(q *req, db dbq, subID, id string) (map[string]any, error) {
	return scanDelivery(db.QueryRow(q.ctx, `SELECT `+delCols+` FROM deliveries WHERE tenant_id=$1 AND subscription_id=$2 AND id=$3`, q.ac.Tenant, subID, id))
}

const delCols = `id, subscription_id, event_id, event_type, state, attempt, last_status, last_error, next_attempt_at, delivered_at, created_at`

// scanDelivery lê e formata uma delivery (spec/schemas/webhook-delivery.json).
func scanDelivery(r interface{ Scan(...any) error }) (map[string]any, error) {
	var id, sub, ev, typ, state string
	var attempt int
	var status *int
	var lerr *string
	var next, deliv *time.Time
	var created time.Time
	if err := r.Scan(&id, &sub, &ev, &typ, &state, &attempt, &status, &lerr, &next, &deliv, &created); err != nil {
		if isNoRows(err) {
			return nil, errNotFound()
		}
		return nil, err
	}
	out := map[string]any{"id": id, "subscription_id": sub, "event_id": ev, "event_type": typ, "state": state, "attempt": attempt,
		"last_status_code": status, "last_error": lerr, "next_attempt_at": nil, "delivered_at": nil, "created_at": tsOut(created)}
	if next != nil && (state == "pending" || state == "retrying") {
		out["next_attempt_at"] = tsOut(*next)
	}
	if deliv != nil {
		out["delivered_at"] = tsOut(*deliv)
	}
	return out, nil
}

// hRedeliver implementa POST .../deliveries/{did}/redeliver (somente state=dead -> reagenda, mesmo event id).
func (s *Server) hRedeliver(q *req) (*resp, error) {
	x, err := q.ownSub(s.Pool(), q.params["id"])
	if err != nil {
		return nil, err
	}
	did := q.params["delivery_id"]
	return q.tx(func(m *mut) (*resp, error) {
		tag, err := m.tx.Exec(q.ctx, `UPDATE deliveries SET state='pending', attempt=0, next_attempt_at=$4, last_error=NULL, last_status=NULL
			WHERE tenant_id=$1 AND subscription_id=$2 AND id=$3 AND state='dead'`, q.ac.Tenant, x.ID, did, m.now)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() == 0 {
			if _, err := loadDelivery(q, m.tx, x.ID, did); err != nil {
				return nil, err
			}
			return nil, newErr(409, "conflict", "Somente entregas em estado dead podem ser reentregues.")
		}
		d, err := loadDelivery(q, m.tx, x.ID, did)
		if err != nil {
			return nil, err
		}
		return &resp{Status: http.StatusAccepted, Body: d}, nil
	})
}

// hDeliveries lista as entregas da subscription por (created_at DESC, id).
func (s *Server) hDeliveries(q *req) (*resp, error) {
	x, err := q.ownSub(s.Pool(), q.params["id"])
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
	state := q.r.URL.Query().Get("state")
	if q.r.URL.Query().Has("state") && state != "pending" && state != "delivered" && state != "retrying" && state != "dead" {
		return nil, errBadRequest("state inválido.", "?state")
	}
	var c cursorData
	if cur != nil {
		c = *cur
	}
	rows, err := s.Pool().Query(q.ctx, `SELECT `+delCols+`, ck FROM deliveries WHERE tenant_id=$1 AND subscription_id=$2
		AND ($3::text IS NULL OR state=$3)
		AND (NOT $4::bool OR (ck < $5::text COLLATE "C" OR (ck = $5::text AND id > $6::text)))
		ORDER BY ck DESC, id LIMIT $7`, q.ac.Tenant, x.ID, nilIfEmpty(state), cur != nil, c.K1, c.ID, n+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []any{}
	var lastCK, lastID string
	for rows.Next() {
		var id, sub, ev, typ, st, ck string
		var attempt int
		var status *int
		var lerr *string
		var next, deliv *time.Time
		var created time.Time
		if err := rows.Scan(&id, &sub, &ev, &typ, &st, &attempt, &status, &lerr, &next, &deliv, &created, &ck); err != nil {
			return nil, err
		}
		if len(items) == n {
			return q.listOut(items, lastCK, lastID, true), nil
		}
		d, _ := scanDelivery(rowOf{id, sub, ev, typ, st, attempt, status, lerr, next, deliv, created})
		items, lastCK, lastID = append(items, d), ck, id
	}
	return q.listOut(items, lastCK, lastID, false), rows.Err()
}

// rowOf adapta valores já lidos à interface Scan de scanDelivery.
type rowOf struct {
	id, sub, ev, typ, st string
	attempt              int
	status               *int
	lerr                 *string
	next, deliv          *time.Time
	created              time.Time
}

// Scan copia os valores para os destinos (na ordem de delCols).
func (r rowOf) Scan(d ...any) error {
	*(d[0].(*string)), *(d[1].(*string)), *(d[2].(*string)), *(d[3].(*string)), *(d[4].(*string)) = r.id, r.sub, r.ev, r.typ, r.st
	*(d[5].(*int)), *(d[6].(**int)), *(d[7].(**string)) = r.attempt, r.status, r.lerr
	*(d[8].(**time.Time)), *(d[9].(**time.Time)), *(d[10].(*time.Time)) = r.next, r.deliv, r.created
	return nil
}

// itoa converte int em string decimal.
func itoa(i int) string { return strconv.Itoa(i) }
