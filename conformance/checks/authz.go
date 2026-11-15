package checks

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

// b64 codifica base64url sem padding.
func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// forgeJWT monta um JWT forjado: alg e claims dados; assinatura HS256 com chave aleatória
// (inválida por construção) ou vazia para alg=none.
// O quê: gera tokens que o servidor MUST rejeitar. Onde: checks de authz.
func forgeJWT(alg string, exp time.Time) string {
	h, _ := json.Marshal(M{"alg": alg, "typ": "JWT"})
	p, _ := json.Marshal(M{"sub": "akconf-forged", "client_id": "akconf-forged", "scope": "board:read board:write",
		"exp": exp.Unix(), "nbf": time.Now().Add(-time.Hour).Unix(), "iat": time.Now().Add(-time.Hour).Unix()})
	signing := b64(h) + "." + b64(p)
	if strings.EqualFold(alg, "none") {
		return signing + "."
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key) // falha de CSPRNG é improvável; a chave só precisa ser inválida
	m := hmac.New(sha256.New, key)
	m.Write([]byte(signing))
	return signing + "." + b64(m.Sum(nil))
}

// fixtureNames devolve marcadores de dado do board fixture para a checagem de vazamento.
func fixtureNames(t *T) []string { return []string{t.E.Name("fixture"), t.E.BoardID} }

// expect401 valida 401 unauthenticated com WWW-Authenticate: Bearer e sem vazamento.
func expect401(t *T, r *client.Resp) {
	problem(t, r, 401, "unauthenticated")
	t.Expect(strings.HasPrefix(r.Header.Get("WWW-Authenticate"), "Bearer"), "WWW-Authenticate=%q", r.Header.Get("WWW-Authenticate"))
	noLeak(t, r, t.E.Name("fixture"))
}

// expect404 valida 404 not-found problem sem vazamento do board fixture.
func expect404(t *T, r *client.Resp) {
	problem(t, r, 404, "not-found")
	noLeak(t, r, fixtureNames(t)...)
}

// probeRoutes são as operações usadas nas varreduras de authz: método, caminho, corpo.
type probe struct {
	method, path string
	body         M
}

// tenantScoped informa se a rota é escopada a um board/workspace (listas do próprio cliente, como
// /webhook-subscriptions, não dão 404 a outro tenant: dão lista vazia).
func (p probe) tenantScoped() bool { return !strings.HasPrefix(p.path, "/webhook-subscriptions") }

// probes monta o conjunto de rotas sensíveis do board fixture.
func probes(t *T) []probe {
	b, card := t.E.BoardID, "akconf-unknown"
	if t.E.Disc.Has("write") {
		card = str(mkCard(t, nil), "id")
	}
	ps := []probe{
		{"GET", "/workspaces/" + t.E.WID, nil}, {"GET", "/workspaces/" + t.E.WID + "/boards", nil},
		{"GET", "/boards/" + b, nil}, {"GET", "/boards/" + b + "/cards", nil}, {"GET", "/boards/" + b + "/columns", nil},
		{"GET", "/cards/" + card, nil},
	}
	if t.E.Disc.Has("write") {
		ps = append(ps, probe{"POST", "/boards/" + b + "/cards", cardBody(t, "authz")},
			probe{"PATCH", "/cards/" + card, M{"title": "x"}}, probe{"DELETE", "/cards/" + card, nil},
			probe{"POST", "/workspaces/" + t.E.WID + "/boards", M{"name": "x"}})
	}
	if t.E.Disc.Has("sync") {
		ps = append(ps, probe{"GET", "/workspaces/" + t.E.WID + "/changes", nil})
	}
	if t.E.Disc.Has("webhooks") {
		ps = append(ps, probe{"GET", "/webhook-subscriptions", nil})
	}
	return ps
}

// run executa uma probe com o cliente e opções.
func (p probe) run(t *T, c *client.Client, o client.Opts) *client.Resp {
	if p.body != nil {
		o.JSON = p.body
	}
	if p.method == "PATCH" || p.method == "DELETE" {
		if o.Header == nil {
			o.Header = map[string]string{}
		}
		o.Header["If-Match"] = `"1"`
	}
	return call(t, c, p.method, p.path, o)
}

// authzChecks cobre as 4 personas: anônimo, sem escopo/grant, privilegiado e tentativas de burla.
func authzChecks() []runner.Check {
	return []runner.Check{
		chk("AK-AUTHZ-001", "authz", 1, "§9.7", "Anônimo em TODAS as rotas sensíveis → 401 unauthenticated + WWW-Authenticate: Bearer, sem dado", func(t *T) {
			t.Fixture()
			for _, p := range probes(t) {
				r := p.run(t, t.E.Anon, client.Opts{NoAuth: true})
				if r.Status != 401 {
					t.Errorf("%s %s anônimo: status %d (esperado 401)", p.method, p.path, r.Status)
					continue
				}
				expect401(t, r)
			}
		}),
		chk("AK-AUTHZ-002", "authz", 1, "§9.3", "Token malformado (lixo, 2 segmentos, 3 segmentos base64 inválido, vazio) → 401 sem dado", func(t *T) {
			t.Fixture()
			for _, tok := range []string{"lixo", "a.b", "a.b.c", "Bearer", "eyJhbGciOiJIUzI1NiJ9.e30.", "%00"} {
				expect401(t, call(t, t.E.Anon, "GET", "/boards/"+t.E.BoardID, client.Opts{Token: tok}))
			}
		}),
		chk("AK-AUTHZ-003", "authz", 1, "§9.3", "JWT alg=none (e variações de caixa) com claims válidas → 401", func(t *T) {
			t.Fixture()
			for _, alg := range []string{"none", "None", "NONE"} {
				tok := forgeJWT(alg, time.Now().Add(time.Hour))
				expect401(t, call(t, t.E.Anon, "GET", "/boards/"+t.E.BoardID, client.Opts{Token: tok}))
				expect401(t, call(t, t.E.Anon, "POST", "/workspaces/"+t.E.WID+"/boards", client.Opts{Token: tok, JSON: M{"name": "x"}}))
			}
		}),
		chk("AK-AUTHZ-004", "authz", 1, "§9.3", "JWT expirado (assinatura inválida) e JWT com assinatura errada → 401", func(t *T) {
			t.Fixture()
			expect401(t, call(t, t.E.Anon, "GET", "/boards/"+t.E.BoardID, client.Opts{Token: forgeJWT("HS256", time.Now().Add(-time.Hour))}))
			expect401(t, call(t, t.E.Anon, "GET", "/boards/"+t.E.BoardID, client.Opts{Token: forgeJWT("HS256", time.Now().Add(time.Hour))}))
			expect401(t, call(t, t.E.Anon, "GET", "/boards/"+t.E.BoardID, client.Opts{Token: forgeJWT("RS256", time.Now().Add(time.Hour))}))
		}),
		chk("AK-AUTHZ-005", "authz", 1, "§9.3", "Token expirado VÁLIDO (expired_token da config) → 401 unauthenticated", func(t *T) {
			t.Fixture()
			if t.E.Cfg.ExpiredToken == "" {
				t.Skipf("config sem expired_token (token expirado de verdade)")
			}
			expect401(t, call(t, t.E.Anon, "GET", "/boards/"+t.E.BoardID, client.Opts{Token: t.E.Cfg.ExpiredToken}))
		}),
		needs(chk("AK-AUTHZ-006", "authz", 2, "§9.4", "Escopo errado: cliente ro escrevendo (POST/PATCH/DELETE) → 403 insufficient-scope + WWW-Authenticate insufficient_scope", func(t *T) {
			t.Fixture()
			ro := t.NeedClient(t.E.RO, "ro")
			card := str(mkCard(t, nil), "id")
			rs := []*client.Resp{
				call(t, ro, "POST", "/boards/"+t.E.BoardID+"/cards", client.Opts{JSON: cardBody(t, "ro")}),
				call(t, ro, "PATCH", "/cards/"+card, client.Opts{JSON: M{"title": "ro"}, Header: map[string]string{"If-Match": `"1"`}}),
				call(t, ro, "DELETE", "/cards/"+card, client.Opts{Header: map[string]string{"If-Match": `"1"`}}),
				call(t, ro, "POST", "/workspaces/"+t.E.WID+"/boards", client.Opts{JSON: M{"name": t.E.Name("ro")}}),
			}
			for _, r := range rs {
				problem(t, r, 403, "insufficient-scope")
				t.Expect(strings.Contains(r.Header.Get("WWW-Authenticate"), "insufficient_scope"), "WWW-Authenticate=%q", r.Header.Get("WWW-Authenticate"))
			}
			g, _ := getOK(t, t.E.RW, "/cards/"+card)
			t.Expect(str(g, "title") != "ro" && num(g, "version") == 1, "escrita do cliente ro foi aplicada: %.120s", jsonOf(g))
		}), "write"),
		chk("AK-AUTHZ-007", "authz", 1, "§9.4", "Cliente ro lê normalmente (GET board e listagens → 200)", func(t *T) {
			t.Fixture()
			ro := t.NeedClient(t.E.RO, "ro")
			for _, p := range []string{"/boards/" + t.E.BoardID, "/boards/" + t.E.BoardID + "/cards", "/workspaces/" + t.E.WID + "/boards"} {
				wantStatus(t, call(t, ro, "GET", p, client.Opts{}), 200)
			}
		}),
		chk("AK-AUTHZ-008", "authz", 1, "§9.5", "Outro tenant: leitura de board/cards/colunas/workspace → 404 not-found sem vazar", func(t *T) {
			t.Fixture()
			o := t.NeedClient(t.E.Other, "other_tenant")
			for _, p := range probes(t) {
				if p.method != "GET" || !p.tenantScoped() {
					continue
				}
				expect404(t, p.run(t, o, client.Opts{}))
			}
		}),
		needs(chk("AK-AUTHZ-009", "authz", 2, "§9.5", "Outro tenant: POST/PATCH/DELETE em recurso alheio → 404 e nada muda (BOLA/IDOR)", func(t *T) {
			t.Fixture()
			o := t.NeedClient(t.E.Other, "other_tenant")
			card := mkCard(t, nil)
			ps := probes(t) // cria cards auxiliares ANTES de medir a contagem
			before := len(listAll(t, t.E.RW, "/boards/"+t.E.BoardID+"/cards", 0))
			for _, p := range ps {
				if p.method == "GET" || p.path == "/workspaces/"+t.E.WID+"/boards" {
					continue
				}
				if strings.HasPrefix(p.path, "/cards/") {
					p.path = "/cards/" + str(card, "id")
				}
				expect404(t, p.run(t, o, client.Opts{}))
			}
			t.Expect(len(listAll(t, t.E.RW, "/boards/"+t.E.BoardID+"/cards", 0)) == before, "outro tenant alterou a contagem de cards")
			g, _ := getOK(t, t.E.RW, "/cards/"+str(card, "id"))
			t.Expect(num(g, "version") == 1, "card alheio foi alterado")
		}), "write"),
		chk("AK-AUTHZ-010", "authz", 1, "§9.5", "Sem grant ao board (mesmo tenant): leitura → 404 e board ausente da listagem do workspace", func(t *T) {
			t.Fixture()
			ng := t.NeedClient(t.E.NG, "no_grant")
			for _, p := range probes(t) {
				if p.method == "GET" && strings.Contains(p.path, t.E.BoardID) || p.path == "/cards/akconf-unknown" {
					expect404(t, p.run(t, ng, client.Opts{}))
				}
			}
			r := call(t, ng, "GET", "/workspaces/"+t.E.WID+"/boards", client.Opts{})
			if r.Status == 200 {
				t.Expect(!has(r.Items(), t.E.BoardID), "board sem grant aparece na listagem")
				noLeak(t, r, t.E.Name("fixture"))
			}
		}),
		needs(chk("AK-AUTHZ-011", "authz", 2, "§9.5", "Sem grant ao board: escrita (POST card, PATCH, DELETE) → 404 e nada muda", func(t *T) {
			t.Fixture()
			ng := t.NeedClient(t.E.NG, "no_grant")
			card := str(mkCard(t, nil), "id")
			expect404(t, call(t, ng, "POST", "/boards/"+t.E.BoardID+"/cards", client.Opts{JSON: cardBody(t, "ng")}))
			expect404(t, call(t, ng, "PATCH", "/cards/"+card, client.Opts{JSON: M{"title": "ng"}, Header: map[string]string{"If-Match": `"1"`}}))
			expect404(t, call(t, ng, "DELETE", "/cards/"+card, client.Opts{Header: map[string]string{"If-Match": `"1"`}}))
			g, _ := getOK(t, t.E.RW, "/cards/"+card)
			t.Expect(num(g, "version") == 1, "escrita sem grant foi aplicada")
		}), "write"),
		chk("AK-AUTHZ-012", "authz", 1, "§5.1.8", "X-Tenant-Id / X-User-ID forjados são ignorados (outro tenant continua 404; rw não muda de tenant; anônimo continua 401)", func(t *T) {
			t.Fixture()
			forged := map[string]string{"X-Tenant-Id": t.E.WID, "X-User-ID": "00000000-0000-0000-0000-000000000001", "X-Forwarded-User": "admin"}
			if o := t.E.Other; o != nil {
				expect404(t, call(t, o, "GET", "/boards/"+t.E.BoardID, client.Opts{Header: forged}))
			}
			expect401(t, call(t, t.E.Anon, "GET", "/boards/"+t.E.BoardID, client.Opts{NoAuth: true, Header: forged}))
			r := call(t, t.E.RW, "GET", "/boards/"+t.E.BoardID, client.Opts{Header: map[string]string{"X-Tenant-Id": "akconf-outro-tenant"}})
			wantStatus(t, r, 200)
		}),
		chk("AK-AUTHZ-013", "authz", 1, "§5.1.4", "Método trocado em rota existente → 405 method-not-allowed com Allow", func(t *T) {
			t.Fixture()
			for _, p := range []probe{{"PUT", "/boards/" + t.E.BoardID, M{"name": "x"}}, {"DELETE", "/workspaces/" + t.E.WID, nil},
				{"POST", "/workspaces/" + t.E.WID + "/changes", M{}}, {"PUT", "/boards/" + t.E.BoardID + "/cards", M{}}} {
				r := call(t, t.E.RW, p.method, p.path, client.Opts{JSON: p.body})
				if r.Status == 501 {
					continue // capability desligada tem precedência legítima (§8.6)
				}
				problem(t, r, 405, "method-not-allowed")
				t.Expect(r.Header.Get("Allow") != "", "%s %s: 405 sem Allow", p.method, p.path)
			}
		}),
		chk("AK-AUTHZ-014", "authz", 1, "§5.8.6", "Rota inexistente → 404 problem+json; rotas alternativas/versão antiga/admin/debug/metrics não entregam dado", func(t *T) {
			t.Fixture()
			problem(t, call(t, t.E.RW, "GET", "/nao-existe-akconf", client.Opts{}), 404, "not-found")
			for _, p := range []string{"/boards/" + t.E.BoardID + "/", "/BOARDS/" + t.E.BoardID, "/admin", "/debug/pprof/", "/internal/boards/" + t.E.BoardID} {
				r := call(t, t.E.Anon, "GET", p, client.Opts{NoAuth: true})
				t.Expect(r.Status != 200 && r.Status < 500, "GET %s anônimo: status %d", p, r.Status)
				noLeak(t, r, fixtureNames(t)...)
			}
			for _, p := range []string{"/akanban/v0/boards/" + t.E.BoardID, "/metrics", "/debug/vars", "/admin/boards/" + t.E.BoardID} {
				r := callRoot(t, t.E.Anon, http.MethodGet, p, client.Opts{NoAuth: true})
				t.Expect(r.Status < 500, "GET %s: status %d", p, r.Status)
				noLeak(t, r, fixtureNames(t)...)
			}
		}),
		chk("AK-AUTHZ-015", "authz", 1, "§5.1.7", "Respostas autenticadas têm Cache-Control private/no-store (nunca cache compartilhado)", func(t *T) {
			t.Fixture()
			r := call(t, t.E.RW, "GET", "/boards/"+t.E.BoardID, client.Opts{})
			cc := strings.ToLower(r.Header.Get("Cache-Control"))
			t.Expect(strings.Contains(cc, "private") || strings.Contains(cc, "no-store"), "Cache-Control=%q", cc)
			t.Expect(!strings.Contains(cc, "public"), "Cache-Control público: %q", cc)
		}),
	}
}
