package app_test

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/axuzme/akanban/reference/server/internal/jwtx"
	"gopkg.in/yaml.v3"
)

// op é uma operação derivada do openapi.yaml.
type op struct {
	method, path string // path já com o prefixo do servidor (/akanban/v1 ou /)
	public       bool
	write        bool
}

// loadInventory deriva o inventário do contrato (paths x métodos), respeitando `servers` por operação.
func loadInventory(t *testing.T) []op {
	t.Helper()
	b, err := os.ReadFile("../../../../spec/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	var out []op
	for p, ms := range doc.Paths {
		for m, node := range ms {
			if !map[string]bool{"get": true, "post": true, "patch": true, "put": true, "delete": true}[m] {
				continue
			}
			var o struct {
				Security []map[string][]string  `yaml:"security"`
				Servers  []struct{ URL string } `yaml:"servers"`
			}
			if err := node.Decode(&o); err != nil {
				t.Fatal(err)
			}
			prefix := "/akanban/v1"
			if len(o.Servers) == 0 { // `servers` pode estar no path item
				if sv, ok := ms["servers"]; ok {
					_ = sv.Decode(&o.Servers)
				}
			}
			if len(o.Servers) > 0 && o.Servers[0].URL == "/" {
				prefix = ""
			}
			scopes := []string{}
			for _, s := range o.Security {
				scopes = append(scopes, s["oauth2"]...)
			}
			out = append(out, op{strings.ToUpper(m), prefix + p, o.Security != nil && len(o.Security) == 0, len(scopes) > 0 && scopes[0] == "board:write"})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path+out[i].method < out[j].path+out[j].method })
	return out
}

var paramRe = regexp.MustCompile(`\{([a-z_]+)\}`)

// fixtures cria um recurso de cada tipo no tenant A e devolve kind -> id.
func fixtures(e *env) map[string]string {
	b := e.board("matriz")
	col := e.col(b, "T", "todo")
	card := e.card(b, col, "alvo")
	other := e.card(b, col, "outro")
	cl := e.mk("rw", B+"/cards/"+card+"/checklists", map[string]any{}).str("id")
	return map[string]string{
		"workspaces": e.seed.WorkspaceA, "boards": b, "columns": col, "cards": card, "checklists": cl,
		"items":         e.mk("rw", B+"/checklists/"+cl+"/items", map[string]any{"text": "i"}).str("id"),
		"labels":        e.mk("rw", B+"/boards/"+b+"/labels", map[string]any{"name": "l", "color": "red"}).str("id"),
		"custom-fields": e.mk("rw", B+"/boards/"+b+"/custom-fields", map[string]any{"name": "f", "type": "text"}).str("id"),
		"comments":      e.mk("rw", B+"/cards/"+card+"/comments", map[string]any{"body": "c"}).str("id"),
		"attachments": e.mk("rw", B+"/cards/"+card+"/attachments", map[string]any{"media_type": "text/html", "name": "a",
			"url": "https://example.test/a"}).str("id"),
		"dependencies":          e.mk("rw", B+"/cards/"+card+"/dependencies", map[string]any{"depends_on_card_id": other}).str("id"),
		"webhook-subscriptions": func() string { id, _ := e.sub("https://example.test/h", nil); return id }(),
		"deliveries":            "dlv-inexistente",
	}
}

// realPath substitui {param} pelos ids reais (pelo segmento anterior) ou por um id inexistente.
func realPath(path string, fx map[string]string, fake bool) string {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		if paramRe.MatchString(s) {
			kind := ""
			if i > 0 {
				kind = segs[i-1]
			}
			if id, ok := fx[kind]; ok && !fake {
				segs[i] = id
			} else {
				segs[i] = "inexistente-" + kind
			}
		}
	}
	return strings.Join(segs, "/")
}

// forged devolve tokens inválidos: ausente/malformado/expirado/alg=none/assinatura errada/outro audience.
func forged(e *env) map[string]string {
	now := time.Now()
	c := jwtx.Claims{Iss: e.cfg.BaseURL, Aud: e.cfg.BaseURL, Sub: "x", ClientID: "x", Tenant: "tnt-a", Scope: "board:read board:write",
		Exp: now.Add(time.Hour).Unix(), Nbf: now.Add(-time.Minute).Unix(), Iat: now.Unix()}
	expired := c
	expired.Exp = now.Add(-time.Hour).Unix()
	exp, _ := jwtx.Sign([]byte(testSecret), expired)
	wrongKey, _ := jwtx.Sign([]byte("outra-chave-outra-chave-outra-chave-0000"), c)
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	pl, _ := json.Marshal(c)
	return map[string]string{"malformado": "abc.def", "lixo": "xxxxxxxx", "expirado": exp, "chave-errada": wrongKey,
		"alg-none": hdr + "." + base64.RawURLEncoding.EncodeToString(pl) + "."}
}

// TestMatrizDeAcesso deriva o inventário do openapi.yaml, exige M == N com o servidor e roda 4 personas
// (anônimo, autenticado sem privilégio, privilegiado, burlas) conferindo status E corpo, deny-by-default.
func TestMatrizDeAcesso(t *testing.T) {
	inv := loadInventory(t)
	e := newEnv(t)
	got := map[string]bool{}
	for _, r := range e.srv.Routes() {
		got[r] = true
	}
	if len(inv) != len(got) {
		t.Fatalf("M (%d rotas no servidor) != N (%d operações no openapi)", len(got), len(inv))
	}
	for _, o := range inv {
		if !got[o.method+" "+o.path] {
			t.Errorf("operação do contrato sem rota no servidor: %s %s", o.method, o.path)
		}
	}
	fx := fixtures(e)
	tokens := forged(e)
	for _, o := range inv {
		o := o
		real, fake := realPath(o.path, fx, false), realPath(o.path, fx, true)
		body := any(nil)
		if o.method == "POST" || o.method == "PATCH" {
			body = map[string]any{}
		}
		if o.public {
			t.Run("publico "+o.method+" "+o.path, func(t *testing.T) { // allowlist: pública por contrato
				if r := e.call("", o.method, real, body); r.Status == 401 || r.Status == 403 || r.Status >= 500 {
					t.Errorf("rota pública negou: %d %s", r.Status, r.Raw)
				}
			})
			continue
		}
		t.Run(o.method+" "+o.path, func(t *testing.T) {
			// 1) ANÔNIMO: 401 + problem unauthenticated + WWW-Authenticate; nenhum dado no corpo.
			r := e.call("", o.method, real, body).problem(t, 401, "unauthenticated")
			if r.H.Get("WWW-Authenticate") == "" || strings.Contains(string(r.Raw), "alvo") {
				t.Errorf("anônimo: %v %s", r.H, r.Raw)
			}
			// 2) NÃO PRIVILEGIADO (ro): escrita -> 403 insufficient-scope; leitura nunca 401/403.
			ro := e.call("ro", o.method, real, body, "If-Match", `"1"`)
			if o.write {
				ro.problem(t, 403, "insufficient-scope")
			} else if ro.Status == 401 || ro.Status == 403 || ro.Status >= 500 {
				t.Errorf("ro leitura: %d %s", ro.Status, ro.Raw)
			}
			// 3) PRIVILEGIADO (rw) com id inexistente: autorizado (nunca 401/403/405/5xx); leitura/escrita de recurso ausente = 404.
			rw := e.call("rw", o.method, fake, body, "If-Match", `"1"`)
			if rw.Status == 401 || rw.Status == 403 || rw.Status == 405 || rw.Status >= 500 {
				t.Errorf("rw negado/erro: %d %s", rw.Status, rw.Raw)
			}
			if strings.Contains(o.path, "{") && o.path != "/akanban/v1/workspaces/{wid}/boards" {
				if rw.Status != 404 && rw.Status != 422 && rw.Status != 400 {
					t.Errorf("rw com id inexistente deveria ser 404/422/400: %d %s", rw.Status, rw.Raw)
				}
			}
			// 4) BURLAS: IDOR (outro tenant e cliente sem grant com ids reais) => 404 anti-enumeração, sem dados.
			if strings.Contains(o.path, "{") {
				for _, who := range []string{"other_tenant", "no_grant"} {
					x := e.call(who, o.method, real, body, "If-Match", `"1"`)
					if who == "no_grant" && (strings.Contains(o.path, "{wid}") || strings.Contains(o.path, "/webhook-subscriptions") || strings.Contains(o.path, "/workspaces")) {
						continue // no_grant enxerga o workspace por design; subscriptions são por cliente (404 abaixo)
					}
					if x.Status != 404 {
						t.Errorf("IDOR %s: %d %s", who, x.Status, x.Raw)
					} else {
						x.problem(t, 404, "not-found")
					}
					if strings.Contains(string(x.Raw), "alvo") {
						t.Errorf("IDOR %s vazou dados: %s", who, x.Raw)
					}
				}
			}
			// tokens forjados: 401 sempre.
			for name, tk := range tokens {
				x := e.call("", o.method, real, body, "Authorization", "Bearer "+tk)
				if x.Status != 401 {
					t.Errorf("token %s => %d %s", name, x.Status, x.Raw)
				}
			}
			// header de identidade forjado não muda o tenant/cliente: resposta igual à do rw sem o header.
			base := e.call("ro", o.method, real, body, "If-Match", `"1"`)
			forgedH := e.call("ro", o.method, real, body, "If-Match", `"1"`, "X-Tenant-Id", "tnt-b", "X-User-Id", "prn-admin", "X-Client-Id", "akanban-test-rw")
			if base.Status != forgedH.Status {
				t.Errorf("X-Tenant-Id forjado mudou o resultado: %d -> %d", base.Status, forgedH.Status)
			}
		})
	}
}

// TestMatrizBurlasDeRota: troca de método, variações de path e rotas alternativas nunca entregam dado.
func TestMatrizBurlasDeRota(t *testing.T) {
	e := newEnv(t)
	fx := fixtures(e)
	card := fx["cards"]
	cases := []struct{ name, method, path string }{
		{"método trocado", "PUT", B + "/cards/" + card}, {"método trocado 2", "TRACE", B + "/cards/" + card},
		{"barra final", "GET", B + "/cards/" + card + "/"}, {"barra dupla", "GET", B + "//cards/" + card},
		{"dot-dot", "GET", B + "/cards/../cards/" + card}, {"dot-dot codificado", "GET", B + "/cards/%2e%2e/cards/" + card},
		{"caixa", "GET", B + "/CARDS/" + card}, {"versão antiga", "GET", "/akanban/v0/cards/" + card}, {"sem prefixo", "GET", "/cards/" + card},
		{"admin", "GET", B + "/admin/cards/" + card}, {"debug", "GET", "/debug/pprof/"}, {"metrics", "GET", "/metrics"},
		{"barra codificada", "GET", B + "/cards%2F" + card}, {"nul", "GET", B + "/cards/" + card + "%00"},
	}
	for _, c := range cases {
		anon := e.call("", c.method, c.path, nil)
		if anon.Status < 400 && !strings.HasPrefix(c.path, "/healthz") || strings.Contains(string(anon.Raw), "alvo") {
			t.Errorf("%s anônimo: %d %s", c.name, anon.Status, anon.Raw)
		}
		oth := e.call("other_tenant", c.method, c.path, nil)
		if oth.Status < 400 || strings.Contains(string(oth.Raw), "alvo") {
			t.Errorf("%s outro tenant: %d %s", c.name, oth.Status, oth.Raw)
		}
		if oth.Status >= 400 && !strings.HasPrefix(oth.H.Get("Content-Type"), "application/problem+json") {
			t.Errorf("%s: erro sem problem+json (%q)", c.name, oth.H.Get("Content-Type"))
		}
	}
	// cache: resposta autenticada nunca é cacheável por intermediários
	r := e.call("rw", "GET", B+"/cards/"+card, nil).must(t, 200)
	if cc := r.H.Get("Cache-Control"); !strings.Contains(cc, "no-store") && !strings.Contains(cc, "private") {
		t.Errorf("Cache-Control: %q", cc)
	}
	// mass assignment: tenant/id/created_by no corpo => 422 com pointer, nunca aplicado
	for _, f := range []string{"tenant_id", "id", "created_by", "version", "workspace_id", "board_id"} {
		x := e.call("rw", "POST", B+"/boards/"+fx["boards"]+"/cards", map[string]any{"title": "m", "column_id": fx["columns"], f: "tnt-b"})
		if x.Status != 422 {
			t.Errorf("mass assignment %s => %d", f, x.Status)
		}
	}
}
