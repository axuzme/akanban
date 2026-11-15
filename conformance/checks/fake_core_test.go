package checks_test

// Servidor FAKE mínimo do akanban, usado apenas para provar que a suíte
// enxerga: o fake CORRETO passa; cada "mutante" (f.mut[nome]) viola UM invariante
// e a suíte DEVE reprovar com o check certo (red-first).

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"time"
)

type M = map[string]any

const jwtSecret = "fake-secret-fake-secret-fake-secret-0123"

// claims são as claims verificadas de um token.
type claims struct{ client, tenant, scope string }

// clientDef descreve um cliente de teste do fake.
type clientDef struct {
	secret, tenant, scope string
	noGrant               bool
}

var fakeClients = map[string]clientDef{
	"rw":       {"s-rw", "A", "board:read board:write", false},
	"ro":       {"s-ro", "A", "board:read", false},
	"other":    {"s-other", "B", "board:read board:write", false},
	"no_grant": {"s-ng", "A", "board:read board:write", true},
}

// fake é o servidor sob teste.
type fake struct {
	mu   sync.Mutex
	mut  map[string]bool
	srv  *httptest.Server
	seq  int
	ord  int
	objs map[string]*obj
	ws   map[string]*wsState
	idem map[string]*idemRec
	subs map[string]*subscription
	dels map[string]*delivery
	stop chan struct{}
	wg   sync.WaitGroup
}

// wsState é o estado de um workspace (feed de mudanças).
type wsState struct {
	id, tenant string
	events     []event
	seq        int
}

// idemRec guarda a resposta de uma chave de idempotência.
type idemRec struct {
	fp     string
	status int
	body   []byte
	hdr    map[string]string
}

// newFake sobe o fake com as mutações dadas.
func newFake(muts ...string) *fake {
	f := &fake{mut: map[string]bool{}, objs: map[string]*obj{}, idem: map[string]*idemRec{}, subs: map[string]*subscription{},
		dels: map[string]*delivery{}, stop: make(chan struct{}),
		ws: map[string]*wsState{"ws-a": {id: "ws-a", tenant: "A"}, "ws-b": {id: "ws-b", tenant: "B"}}}
	for _, m := range muts {
		f.mut[m] = true
	}
	f.seedFixedBoard()
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	return f
}

// seedFixedBoard cria um board de colunas FIXAS (columns_mutable=false por board, estilo tarefas de um CRM).
func (f *fake) seedFixedBoard() {
	b := f.newObj("board", "A", "ws-a", "", "ws-a", M{"name": "akconf-seed-tarefas", "archived": false, "columns_mutable": false})
	b.board = b.id
	for _, c := range [][3]string{{"a_fazer", "todo", "G"}, {"fazendo", "doing", "P"}, {"feito", "done", "Y"}} {
		f.newObj("column", "A", "ws-a", b.id, b.id, M{"name": c[0], "category": c[1], "implicit": false, "is_terminal": c[1] == "done",
			"role": nil, "order_revision": 0, "rank": c[2]})
	}
}

// close encerra o servidor e os workers de entrega.
func (f *fake) close() {
	close(f.stop)
	f.srv.Close()
	f.wg.Wait()
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// sign gera um JWT HS256.
func sign(c claims, exp time.Time) string {
	h, _ := json.Marshal(M{"alg": "HS256", "typ": "JWT"})
	p, _ := json.Marshal(M{"sub": c.client, "tenant": c.tenant, "scope": c.scope, "exp": exp.Unix(), "iss": "fake", "aud": "akanban"})
	in := b64(h) + "." + b64(p)
	m := hmac.New(sha256.New, []byte(jwtSecret))
	m.Write([]byte(in))
	return in + "." + b64(m.Sum(nil))
}

// verify valida o token do header Authorization.
func (f *fake) verify(r *http.Request) (claims, bool) {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	parts := strings.Split(tok, ".")
	if len(parts) != 3 || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		return claims{}, false
	}
	hb, e1 := base64.RawURLEncoding.DecodeString(parts[0])
	pb, e2 := base64.RawURLEncoding.DecodeString(parts[1])
	if e1 != nil || e2 != nil {
		return claims{}, false
	}
	var h, p M
	if json.Unmarshal(hb, &h) != nil || json.Unmarshal(pb, &p) != nil {
		return claims{}, false
	}
	alg, _ := h["alg"].(string)
	if f.mut["accept_alg_none"] && strings.EqualFold(alg, "none") {
		return claims{client: str(p, "sub"), tenant: "A", scope: str(p, "scope")}, true
	}
	if alg != "HS256" {
		return claims{}, false
	}
	m := hmac.New(sha256.New, []byte(jwtSecret))
	m.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal([]byte(b64(m.Sum(nil))), []byte(parts[2])) {
		return claims{}, false
	}
	if exp, _ := p["exp"].(float64); time.Now().Unix() >= int64(exp) {
		return claims{}, false
	}
	return claims{client: str(p, "sub"), tenant: str(p, "tenant"), scope: str(p, "scope")}, true
}

func str(m M, k string) string { s, _ := m[k].(string); return s }

// writeJSON escreve um corpo JSON com os cabeçalhos comuns.
func writeJSON(w http.ResponseWriter, status int, v any, hdr map[string]string) {
	b, _ := json.Marshal(v)
	rawJSON(w, status, b, hdr)
}

// rawJSON escreve bytes JSON já prontos.
func rawJSON(w http.ResponseWriter, status int, b []byte, hdr map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	for k, v := range hdr {
		w.Header().Set(k, v)
	}
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

var traceN int

// prob escreve um problem+json RFC 9457.
func (f *fake) prob(w http.ResponseWriter, r *http.Request, status int, slug, detail string, extra M, hdr map[string]string) {
	traceN++
	m := M{"type": "urn:akanban:problem:" + slug, "title": slug, "status": status, "detail": detail, "instance": r.URL.Path,
		"trace_id": fmt.Sprintf("%032x", traceN), "code": slug}
	for k, v := range extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "private, no-store")
	for k, v := range hdr {
		w.Header().Set(k, v)
	}
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

type route struct {
	method string
	segs   []string
	h      func(*ctx)
	scope  string
}

// ctx é o contexto de uma requisição já autenticada.
type ctx struct {
	f      *fake
	w      http.ResponseWriter
	r      *http.Request
	c      claims
	p      map[string]string
	body   M
	raw    []byte
	origin string
}

var originRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// serve é o roteador do fake.
func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("RateLimit-Limit", "600")
	w.Header().Set("RateLimit-Remaining", "599")
	w.Header().Set("RateLimit-Reset", "30")
	path := r.URL.Path
	switch {
	case path == "/.well-known/akanban":
		writeJSON(w, 200, f.discovery(), nil)
		return
	case path == "/healthz":
		writeJSON(w, 200, M{"status": "ok"}, nil)
		return
	case path == "/readyz":
		writeJSON(w, 200, M{"status": "ready"}, nil)
		return
	case path == "/oauth/token":
		f.token(w, r)
		return
	case !strings.HasPrefix(path, "/akanban/v1/"):
		f.prob(w, r, 404, "not-found", "rota inexistente", nil, nil)
		return
	}
	c, ok := f.verify(r)
	if !ok {
		f.prob(w, r, 401, "unauthenticated", "credencial ausente ou inválida", nil, map[string]string{"WWW-Authenticate": "Bearer"})
		return
	}
	if f.mut["honor_tenant_header"] && r.Header.Get("X-Tenant-Id") != "" {
		if ws := f.ws[r.Header.Get("X-Tenant-Id")]; ws != nil {
			c.tenant = ws.tenant
		}
	}
	segs := strings.Split(strings.Trim(strings.TrimPrefix(path, "/akanban/v1"), "/"), "/")
	rt, params, other := f.match(r.Method, segs)
	if rt == nil {
		if len(other) > 0 && !f.mut["wrong_method_404"] {
			f.prob(w, r, 405, "method-not-allowed", "método não suportado", nil, map[string]string{"Allow": strings.Join(other, ", ")})
			return
		}
		f.prob(w, r, 404, "not-found", "rota inexistente", nil, nil)
		return
	}
	need := rt.scope
	if !f.mut["scope_not_enforced"] && !strings.Contains(" "+c.scope+" ", " "+need+" ") {
		f.prob(w, r, 403, "insufficient-scope", "escopo insuficiente", nil,
			map[string]string{"WWW-Authenticate": `Bearer error="insufficient_scope", scope="` + need + `"`})
		return
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	cx := &ctx{f: f, w: w, r: r, c: c, p: params, raw: raw}
	if len(raw) > 1<<20 {
		f.prob(w, r, 413, "payload-too-large", "corpo grande demais", nil, nil)
		return
	}
	if o := r.Header.Get("Akanban-Origin"); originRe.MatchString(o) && !f.mut["ignore_origin"] {
		cx.origin = o
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	rt.h(cx)
}

// match casa método+segmentos; devolve também os métodos alternativos do mesmo caminho.
func (f *fake) match(method string, segs []string) (*route, map[string]string, []string) {
	var other []string
	for i := range routes {
		rt := &routes[i]
		if len(rt.segs) != len(segs) {
			continue
		}
		p := map[string]string{}
		ok := true
		for j, s := range rt.segs {
			if strings.HasPrefix(s, "{") {
				p[strings.Trim(s, "{}")] = segs[j]
			} else if s != segs[j] {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		if rt.method == method || (method == "HEAD" && rt.method == "GET") {
			return rt, p, nil
		}
		other = append(other, rt.method)
	}
	return nil, nil, other
}

// token implementa client_credentials.
func (f *fake) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	def, ok := fakeClients[r.PostForm.Get("client_id")]
	if !ok || def.secret != r.PostForm.Get("client_secret") {
		f.prob(w, r, 401, "unauthenticated", "credenciais inválidas", nil, map[string]string{"WWW-Authenticate": "Bearer"})
		return
	}
	scope := []string{}
	for _, s := range strings.Fields(r.PostForm.Get("scope")) {
		if strings.Contains(" "+def.scope+" ", " "+s+" ") {
			scope = append(scope, s)
		}
	}
	c := claims{client: r.PostForm.Get("client_id"), tenant: def.tenant, scope: strings.Join(scope, " ")}
	writeJSON(w, 200, M{"access_token": sign(c, time.Now().Add(time.Hour)), "token_type": "Bearer", "expires_in": 3600, "scope": c.scope}, map[string]string{"Cache-Control": "no-store"})
}

// discovery devolve o documento de capabilities do fake (L3 parcial).
func (f *fake) discovery() M {
	types := []any{"akanban.v1.webhook.ping"}
	for _, k := range []string{"board", "column", "card", "checklist", "checklist_item", "label", "comment"} {
		for _, v := range []string{"created", "updated", "deleted"} {
			types = append(types, "akanban.v1."+k+"."+v)
		}
	}
	types = append(types, "akanban.v1.card.moved", "akanban.v1.workspace.updated", "akanban.v1.dependency.created", "akanban.v1.dependency.deleted")
	if f.mut["derived"] {
		types = append(types, "akanban.v1.column.reordered")
	}
	rank, stab := "fractional-index", "stable"
	if f.mut["derived"] {
		rank, stab = "dense-integer", "derived"
	}
	caps := M{"write": true, "columns": true, "columns_mutable": true, "checklists": true, "labels": true, "assignees": false, "principals": false,
		"dates": true, "priority": true, "dependencies": true, "attachments": false, "comments": true, "subcards": true, "custom_fields": false,
		"webhooks": true, "sync": true, "idempotency": true, "etag": true, "rank": rank, "rank_stability": stab, "move_position": !f.mut["no_position"], "polling": !f.mut["no_polling"],
		"external_refs": true, "workspaces_write": false}
	return M{"protocol": "akanban", "versions": []any{"0.1.0"}, "implementation": M{"name": "fake", "version": "0"}, "base_path": "/akanban/v1",
		"token_endpoint": f.srv.URL + "/oauth/token", "auth": []any{"oauth2_client_credentials"}, "level": 3, "capabilities": caps,
		"limits": M{"page_max": 200, "title_max": 500, "description_max": 100000, "comment_max": 20000, "checklist_item_max": 1000, "max_subcard_depth": 5,
			"max_body_bytes": 1048576, "idempotency_retention_hours": 24, "tombstone_retention_days": 30, "webhook_max_subscriptions": 20,
			"rate_limit": M{"requests_per_minute": 600}}, "event_types": types}
}
