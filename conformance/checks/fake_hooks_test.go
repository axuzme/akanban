package checks_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// event é um item do feed do workspace.
type event struct {
	seq              int
	resource, id, op string
	version          any
	at               string
	origin           any
	data             M
	board            string
	ce               M // CloudEvent (data inclusa)
}

type subscription struct {
	id, client, tenant, url, state, secret, oldSecret, createdAt string
	types, boards                                                []string
	oldUntil                                                     time.Time
	version, ord                                                 int
}

type delivery struct {
	id, sub, eventID, eventType, state, createdAt string
	attempt, lastStatus, ord                      int
	ce                                            M
}

func jsonStr(v any) string { b, _ := json.Marshal(v); return string(b) }

func randSecret(f *fake) string {
	f.ord++
	h := sha256.Sum256([]byte(fmt.Sprintf("secret-%d-%d", f.ord, time.Now().UnixNano())))
	return base64.RawURLEncoding.EncodeToString(append(h[:], h[:]...))[:48]
}

var evKind = map[string]string{"item": "checklist_item"}

// emit registra a mudança no feed e enfileira as entregas de webhook.
func (f *fake) emit(o *obj, op string, changed []string, origin, extra string) {
	ws := f.ws[o.ws]
	if ws == nil {
		return
	}
	ws.seq++
	kind := o.kind
	if k, ok := evKind[kind]; ok {
		kind = k
	}
	typ := op
	if op == "moved" && o.kind != "card" {
		typ = "updated"
	}
	feedOp, fdata := "upsert", f.rep(o)
	if op == "deleted" {
		feedOp, fdata = "delete", M{"id": o.id, "deleted_at": o.deletedAt}
	}
	var org any
	if origin != "" {
		org = origin
	}
	ws.events = append(ws.events, event{seq: ws.seq, resource: o.kind, id: o.id, op: feedOp, version: o.version, at: now(), origin: org, data: fdata, board: o.board})
	var prior any
	if op != "created" {
		prior = o.version - 1
	}
	if changed == nil {
		changed = []string{}
	}
	var snap any = f.rep(o)
	if op == "deleted" {
		snap = nil
	}
	var bid any
	if o.board != "" {
		bid = o.board
	}
	d := M{"resource": o.kind, "id": o.id, "version": o.version, "prior_version": prior, "changed_fields": changed, "board_id": bid, "snapshot": snap}
	if extra != "" {
		a, b, _ := strings.Cut(extra, ">")
		d["from_column_id"], d["to_column_id"] = a, b
	}
	ce := M{"specversion": "1.0", "id": fmt.Sprintf("evt-%d-%d", ws.seq, f.ord), "source": f.srv.URL + "/akanban/v1/workspaces/" + ws.id,
		"type": "akanban.v1." + kind + "." + typ, "time": now(), "subject": o.id, "datacontenttype": "application/json",
		"akanbanworkspace": ws.id, "akanbanseq": ws.seq, "data": d}
	if origin != "" {
		ce["akanbanorigin"] = origin
	}
	for _, s := range f.subs {
		if s.tenant != ws.tenant || s.state != "active" {
			continue
		}
		if len(s.boards) > 0 && !contains(s.boards, o.board) {
			continue
		}
		if contains(s.types, "*") || contains(s.types, ce["type"].(string)) {
			f.enqueue(s, ce)
		}
	}
}

// emitReorder registra o item de feed op:"reorder" e o evento column.reordered (host derived, §4.11.2).
// O quê: ordered_ids = ordem COMPLETA dos cards vivos da coluna. Onde: move de card em derived.
func (f *fake) emitReorder(mover *obj, colID, origin string) {
	if f.mut["no_reorder_emit"] {
		return
	}
	ws := f.ws[mover.ws]
	col := f.objs[colID]
	if ws == nil || col == nil {
		return
	}
	ordered := []any{}
	var cards []*obj
	for _, c := range f.children("card", mover.parent) {
		if !c.deleted && str(c.data, "column_id") == colID {
			cards = append(cards, c)
		}
	}
	sort.Slice(cards, func(i, j int) bool { return less(byRank(cards[i]), byRank(cards[j])) })
	for _, c := range cards {
		ordered = append(ordered, c.id)
	}
	ws.seq++
	var org any
	if origin != "" {
		org = origin
	}
	ws.events = append(ws.events, event{seq: ws.seq, resource: "column", id: colID, op: "reorder", version: nil, at: now(), origin: org,
		data: M{"ordered_ids": ordered}, board: col.board})
	ce := M{"specversion": "1.0", "id": fmt.Sprintf("evt-%d-%d", ws.seq, f.ord), "source": f.srv.URL + "/akanban/v1/workspaces/" + ws.id,
		"type": "akanban.v1.column.reordered", "time": now(), "subject": colID, "datacontenttype": "application/json",
		"akanbanworkspace": ws.id, "akanbanseq": ws.seq,
		"data": M{"resource": "column", "id": colID, "board_id": col.board, "ordered_ids": ordered, "order_revision": f.orderRev(colID)}}
	if origin != "" {
		ce["akanbanorigin"] = origin
	}
	for _, s := range f.subs {
		if s.tenant != ws.tenant || s.state != "active" || (len(s.boards) > 0 && !contains(s.boards, col.board)) {
			continue
		}
		if contains(s.types, "*") || contains(s.types, ce["type"].(string)) {
			f.enqueue(s, ce)
		}
	}
}

// enqueue cria a entrega e inicia o worker.
func (f *fake) enqueue(s *subscription, ce M) {
	f.ord++
	d := &delivery{id: fmt.Sprintf("dlv-%d", f.ord), sub: s.id, eventID: ce["id"].(string), eventType: ce["type"].(string), state: "pending", createdAt: now(), ord: f.ord, ce: ce}
	f.dels[d.id] = d
	f.wg.Add(1)
	go f.deliver(s.id, d)
}

// deliver tenta entregar com retry (fake: 1s,2s,3s,4s) até 5 tentativas.
func (f *fake) deliver(subID string, d *delivery) {
	defer f.wg.Done()
	for attempt := 1; attempt <= 5; attempt++ {
		f.mu.Lock()
		s := f.subs[subID]
		if s == nil {
			f.mu.Unlock()
			return
		}
		ce := d.ce
		if f.mut["event_id_changes"] && attempt > 1 {
			ce = M{}
			for k, v := range d.ce {
				ce[k] = v
			}
			ce["id"] = fmt.Sprintf("%v-retry%d", d.ce["id"], attempt)
		}
		body, _ := json.Marshal(ce)
		secrets := []string{s.secret}
		if s.oldSecret != "" && time.Now().Before(s.oldUntil) {
			secrets = append(secrets, s.oldSecret)
		}
		url := s.url
		d.attempt, d.state = attempt, "retrying"
		f.mu.Unlock()
		status := f.post(url, body, d, ce["id"].(string), attempt, secrets)
		f.mu.Lock()
		d.lastStatus = status
		if status/100 == 2 {
			d.state = "delivered"
			f.mu.Unlock()
			return
		}
		if attempt == 5 || f.mut["no_retry"] {
			d.state = "dead"
			f.mu.Unlock()
			return
		}
		f.mu.Unlock()
		select {
		case <-time.After(time.Duration(attempt) * time.Second):
		case <-f.stop:
			return
		}
	}
}

// post faz uma tentativa assinada; devolve o status (0 em erro).
func (f *fake) post(url string, body []byte, d *delivery, eventID string, attempt int, secrets []string) int {
	t := time.Now().Unix()
	var sigs []string
	for _, sec := range secrets {
		m := hmac.New(sha256.New, []byte(sec))
		if !f.mut["sig_no_timestamp"] {
			m.Write([]byte(strconv.FormatInt(t, 10) + "."))
		}
		m.Write(body)
		sigs = append(sigs, "v1="+hex.EncodeToString(m.Sum(nil)))
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0
	}
	req.Header.Set("Content-Type", "application/cloudevents+json; charset=utf-8")
	req.Header.Set("Akanban-Signature", fmt.Sprintf("t=%d,%s", t, strings.Join(sigs, ",")))
	req.Header.Set("Akanban-Delivery-Id", fmt.Sprintf("%s-a%d", d.id, attempt))
	req.Header.Set("Akanban-Event-Id", eventID)
	req.Header.Set("Akanban-Attempt", strconv.Itoa(attempt))
	req.Header.Set("User-Agent", "akanban-webhook/1")
	cl := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cl.Do(req)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

func subRep(s *subscription, withSecret bool) M {
	m := M{"id": s.id, "version": s.version, "url": s.url, "event_types": strAny(s.types), "state": s.state, "created_at": s.createdAt, "updated_at": s.createdAt}
	if len(s.boards) > 0 {
		m["board_ids"] = strAny(s.boards)
	}
	if withSecret {
		m["secret"] = s.secret
	}
	return m
}

func strAny(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

func delRep(d *delivery) M {
	return M{"id": d.id, "subscription_id": d.sub, "event_id": d.eventID, "event_type": d.eventType, "state": d.state, "attempt": d.attempt,
		"last_status_code": d.lastStatus, "last_error": nil, "next_attempt_at": nil, "delivered_at": nil, "created_at": d.createdAt}
}

// ownSub carrega a subscription do cliente ou responde 404.
func (cx *ctx) ownSub() *subscription {
	s := cx.f.subs[cx.p["id"]]
	if s == nil || s.client != cx.c.client || s.tenant != cx.c.tenant {
		cx.f.prob(cx.w, cx.r, 404, "not-found", "subscription não encontrada", nil, nil)
		return nil
	}
	return s
}

func (cx *ctx) subETag(s *subscription) map[string]string {
	return map[string]string{"ETag": `"` + strconv.Itoa(s.version) + `"`}
}

func registerHooks(r func(method, path, scope string, h func(*ctx)), R, W string) {
	r("GET", "/webhook-subscriptions", R, func(cx *ctx) {
		var out []any
		for _, s := range cx.f.subs {
			if s.client == cx.c.client {
				out = append(out, subRep(s, false))
			}
		}
		if out == nil {
			out = []any{}
		}
		writeJSON(cx.w, 200, M{"items": out, "next_cursor": nil, "has_more": false}, map[string]string{"X-Page-Limit": "50"})
	})
	r("POST", "/webhook-subscriptions", W, func(cx *ctx) {
		if !cx.parseBody() {
			return
		}
		var errs []any
		bad := func(p string) { errs = append(errs, M{"pointer": "/" + p, "detail": "inválido"}) }
		for k := range cx.body {
			if k != "url" && k != "event_types" && k != "board_ids" && k != "extensions" {
				bad(k)
			}
		}
		u, _ := cx.body["url"].(string)
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			bad("url")
		}
		var types, boards []string
		ts, _ := cx.body["event_types"].([]any)
		if len(ts) == 0 {
			bad("event_types")
		}
		valid := fmt.Sprint(cx.f.discovery()["event_types"])
		for _, t := range ts {
			s := fmt.Sprint(t)
			if s != "*" && !strings.Contains(valid, s) {
				bad("event_types")
			}
			types = append(types, s)
		}
		bs, _ := cx.body["board_ids"].([]any)
		for _, b := range bs {
			o := cx.f.objs[fmt.Sprint(b)]
			if o == nil || o.kind != "board" || !cx.f.granted(cx.c, o) {
				bad("board_ids")
			}
			boards = append(boards, fmt.Sprint(b))
		}
		if cx.invalid(errs) {
			return
		}
		cx.f.ord++
		s := &subscription{id: fmt.Sprintf("sub-%d", cx.f.ord), client: cx.c.client, tenant: cx.c.tenant, url: u, types: types, boards: boards,
			state: "active", secret: randSecret(cx.f), createdAt: now(), version: 1, ord: cx.f.ord}
		cx.f.subs[s.id] = s
		writeJSON(cx.w, 201, subRep(s, true), map[string]string{"ETag": `"1"`, "Location": "/akanban/v1/webhook-subscriptions/" + s.id})
	})
	r("GET", "/webhook-subscriptions/{id}", R, func(cx *ctx) {
		if s := cx.ownSub(); s != nil {
			writeJSON(cx.w, 200, subRep(s, cx.f.mut["secret_on_get"]), cx.subETag(s))
		}
	})
	r("PATCH", "/webhook-subscriptions/{id}", W, func(cx *ctx) {
		s := cx.ownSub()
		if s == nil {
			return
		}
		if im := cx.r.Header.Get("If-Match"); im == "" {
			cx.f.prob(cx.w, cx.r, 428, "precondition-required", "If-Match obrigatório", nil, nil)
			return
		} else if im != `"`+strconv.Itoa(s.version)+`"` {
			cx.f.prob(cx.w, cx.r, 412, "version-conflict", "versão divergente", M{"current": subRep(s, false)}, cx.subETag(s))
			return
		}
		if !cx.parseBody() {
			return
		}
		if st, ok := cx.body["state"].(string); ok {
			s.state = st
		}
		s.version++
		writeJSON(cx.w, 200, subRep(s, false), cx.subETag(s))
	})
	r("DELETE", "/webhook-subscriptions/{id}", W, func(cx *ctx) {
		s := cx.f.subs[cx.p["id"]]
		if s == nil || s.client != cx.c.client {
			cx.f.prob(cx.w, cx.r, 404, "not-found", "subscription não encontrada", nil, nil)
			return
		}
		if im := cx.r.Header.Get("If-Match"); im == "" {
			cx.f.prob(cx.w, cx.r, 428, "precondition-required", "If-Match obrigatório", nil, nil)
			return
		}
		delete(cx.f.subs, s.id)
		cx.w.WriteHeader(204)
	})
	r("POST", "/webhook-subscriptions/{id}/rotate-secret", W, func(cx *ctx) {
		if s := cx.ownSub(); s != nil {
			s.oldSecret, s.oldUntil = s.secret, time.Now().Add(24*time.Hour)
			s.secret = randSecret(cx.f)
			s.version++
			writeJSON(cx.w, 200, subRep(s, true), cx.subETag(s))
		}
	})
	r("POST", "/webhook-subscriptions/{id}/ping", W, func(cx *ctx) {
		s := cx.ownSub()
		if s == nil {
			return
		}
		cx.f.ord++
		ce := M{"specversion": "1.0", "id": fmt.Sprintf("evt-ping-%d", cx.f.ord), "source": cx.f.srv.URL + "/akanban/v1/workspaces/ws-" + strings.ToLower(s.tenant),
			"type": "akanban.v1.webhook.ping", "time": now(), "subject": s.id, "datacontenttype": "application/json",
			"akanbanworkspace": "ws-" + strings.ToLower(s.tenant), "akanbanseq": 0, "data": M{"resource": "webhook", "id": s.id, "version": s.version, "prior_version": nil, "changed_fields": []any{}, "board_id": nil, "snapshot": nil}}
		cx.f.enqueue(s, ce)
		var last *delivery
		for _, d := range cx.f.dels {
			if d.eventID == ce["id"] {
				last = d
			}
		}
		writeJSON(cx.w, 202, delRep(last), nil)
	})
	r("GET", "/webhook-subscriptions/{id}/deliveries", R, func(cx *ctx) {
		s := cx.ownSub()
		if s == nil {
			return
		}
		var ds []*delivery
		for _, d := range cx.f.dels {
			if d.sub == s.id {
				ds = append(ds, d)
			}
		}
		for i := range ds {
			for j := i + 1; j < len(ds); j++ {
				if ds[j].ord > ds[i].ord {
					ds[i], ds[j] = ds[j], ds[i]
				}
			}
		}
		out := []any{}
		for _, d := range ds {
			out = append(out, delRep(d))
		}
		writeJSON(cx.w, 200, M{"items": out, "next_cursor": nil, "has_more": false}, map[string]string{"X-Page-Limit": "50"})
	})
	r("POST", "/webhook-subscriptions/{id}/deliveries/{did}/redeliver", W, func(cx *ctx) {
		s := cx.ownSub()
		if s == nil {
			return
		}
		d := cx.f.dels[cx.p["did"]]
		if d == nil || d.sub != s.id {
			cx.f.prob(cx.w, cx.r, 404, "not-found", "entrega não encontrada", nil, nil)
			return
		}
		if d.state != "dead" {
			cx.f.prob(cx.w, cx.r, 409, "conflict", "entrega não está dead", nil, nil)
			return
		}
		cx.f.enqueue(s, d.ce)
		writeJSON(cx.w, 202, delRep(d), nil)
	})
	r("GET", "/workspaces/{id}/changes", R, func(cx *ctx) { cx.changes() })
}

// changes implementa o feed /changes.
func (cx *ctx) changes() {
	f := cx.f
	ws := f.ws[cx.p["id"]]
	if ws == nil || ws.tenant != cx.c.tenant {
		f.prob(cx.w, cx.r, 404, "not-found", "workspace não encontrado", nil, nil)
		return
	}
	q, ok := cx.qparams()
	if !ok {
		return
	}
	limit := 50
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			f.prob(cx.w, cx.r, 400, "validation-error", "limit inválido", nil, nil)
			return
		}
		limit = n
	}
	if limit > 200 {
		limit = 200
	}
	start := 0
	if c := q.Get("cursor"); c != "" {
		parts := strings.SplitN(c, ".", 2)
		n, err := strconv.Atoi(strings.TrimPrefix(parts[0], "i"))
		if len(parts) != 2 || err != nil || parts[1] != cursorSig(parts[0]) || n < 0 || n > len(ws.events) {
			f.prob(cx.w, cx.r, 400, "invalid-cursor", "cursor inválido", nil, nil)
			return
		}
		start = n
	}
	items := []any{}
	i := start
	for ; i < len(ws.events) && len(items) < limit; i++ {
		e := ws.events[i]
		if cx.c.client == "no_grant" && e.board != "" {
			continue
		}
		items = append(items, M{"seq": e.seq, "resource": e.resource, "id": e.id, "op": e.op, "version": e.version, "at": e.at, "origin": e.origin, "data": e.data})
	}
	if f.mut["seq_repeat"] && len(items) >= 2 {
		items[1].(M)["seq"] = items[0].(M)["seq"]
	}
	cur := "i" + strconv.Itoa(i)
	writeJSON(cx.w, 200, M{"items": items, "next_cursor": cur + "." + cursorSig(cur), "has_more": i < len(ws.events), "high_watermark": ws.seq},
		map[string]string{"X-Page-Limit": strconv.Itoa(limit)})
}
