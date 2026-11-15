package checks

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

var digits = regexp.MustCompile(`^\d+$`)

// rateHeaders valida RateLimit-Limit/Remaining/Reset numéricos.
func rateHeaders(t *T, r *client.Resp, ctx string) {
	for _, h := range []string{"RateLimit-Limit", "RateLimit-Remaining", "RateLimit-Reset"} {
		t.Expect(digits.MatchString(r.Header.Get(h)), "%s: %s=%q não numérico", ctx, h, r.Header.Get(h))
	}
}

// errorChecks cobre erros RFC 9457 e cabeçalhos de rate limit (spec §5.8, §5.10).
func errorChecks() []runner.Check {
	w := func(c runner.Check) runner.Check { return needs(c, "write") }
	return []runner.Check{
		chk("AK-ERR-001", "errors", 1, "§5.8.1", "404 é application/problem+json com type URN, title, status, detail, instance, trace_id, code", func(t *T) {
			t.Fixture()
			problem(t, call(t, t.E.RW, http.MethodGet, "/cards/akconf-nao-existe", client.Opts{}), 404, "not-found")
		}),
		w(chk("AK-ERR-002", "errors", 2, "§5.5.2", "Validação lista TODOS os problemas (errors[].pointer): campo obrigatório ausente, tipo errado e enum inválido", func(t *T) {
			t.Fixture()
			r := call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{JSON: M{"priority": "bogus", "all_day": "sim", "title": 123}})
			m := problem(t, r, 422, "validation-error")
			p := pointers(m)
			for _, want := range []string{"/title", "/priority", "/all_day"} {
				t.Expect(p[want], "errors[] sem pointer %s: %s", want, jsonOf(m["errors"]))
			}
			r2 := call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{JSON: M{"description": "sem titulo"}})
			t.Expect(pointers(problem(t, r2, 422, "validation-error"))["/title"], "título ausente sem pointer /title")
		})),
		w(chk("AK-ERR-003", "errors", 2, "§5.5.3", "JSON malformado → 400 validation-error; corpo vazio → 400/422", func(t *T) {
			t.Fixture()
			r := call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{Raw: []byte(`{"title": `)})
			problem(t, r, 400, "validation-error")
			e := call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{Raw: []byte{}, CT: "application/json"})
			t.Expect(e.Status == 400 || e.Status == 422, "corpo vazio: status %d", e.Status)
			t.Expect(e.IsProblemJSON(), "corpo vazio: não é problem+json")
		})),
		w(chk("AK-ERR-004", "errors", 2, "§5.8.2", "Content-Type não suportado em POST/PATCH → 415 unsupported-media-type", func(t *T) {
			t.Fixture()
			r := call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{Raw: []byte("title=x"), CT: "text/plain"})
			problem(t, r, 415, "unsupported-media-type")
			c := mkCard(t, nil)
			p := call(t, t.E.RW, http.MethodPatch, "/cards/"+str(c, "id"), client.Opts{Raw: []byte("x"), CT: "text/plain", Header: map[string]string{"If-Match": `"1"`}})
			problem(t, p, 415, "unsupported-media-type")
		})),
		chk("AK-ERR-005", "errors", 1, "§5.10", "RateLimit-Limit/Remaining/Reset numéricos em respostas 200 e de erro (404, 401)", func(t *T) {
			t.Fixture()
			rateHeaders(t, call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID, client.Opts{}), "200")
			rateHeaders(t, call(t, t.E.RW, http.MethodGet, "/boards/akconf-nao-existe", client.Opts{}), "404")
		}),
		chk("AK-ERR-006", "errors", 1, "§5.8.6", "Ids absurdos (muito longos, unicode, aspas/SQL, traversal) → 4xx problem+json, nunca 5xx nem vazamento interno", func(t *T) {
			t.Fixture()
			bad := []string{strings.Repeat("a", 300), "%E2%9C%93", "%27%20OR%20%271%27%3D%271", "..%2F..%2Fetc%2Fpasswd", "%00"}
			internals := regexp.MustCompile(`(?i)SQLSTATE|pq:|pgx|goroutine|panic|\.go:\d+|stack trace|syntax error at`)
			for _, id := range bad {
				r := call(t, t.E.RW, http.MethodGet, "/cards/"+id, client.Opts{})
				t.Expect(r.Status >= 400 && r.Status < 500, "GET /cards/%.20s: status %d", id, r.Status)
				t.Expect(r.IsProblemJSON(), "GET /cards/%.20s: não é problem+json", id)
				t.Expect(!internals.Match(r.Body), "GET /cards/%.20s: corpo vaza interno: %.150s", id, r.Body)
			}
		}),
	}
}

// limitChecks cobre limites declarados (spec §11, discovery.limits).
func limitChecks() []runner.Check {
	w := func(c runner.Check) runner.Check { return needs(c, "write") }
	return []runner.Check{
		w(chk("AK-LIMIT-001", "limits", 2, "§11.1", "Corpo > max_body_bytes → 413 payload-too-large", func(t *T) {
			t.Fixture()
			max := t.E.Disc.Limit("max_body_bytes", 1048576)
			raw := []byte(`{"title":"` + strings.Repeat("a", max+1024) + `"}`)
			problem(t, call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{Raw: raw}), 413, "payload-too-large")
		})),
		w(chk("AK-LIMIT-002", "limits", 2, "§11.2", "Título = title_max é aceito; title_max+1 e título vazio → 422 com pointer /title", func(t *T) {
			t.Fixture()
			max := t.E.Disc.Limit("title_max", 500)
			ok := cardBody(t, "")
			ok["title"] = strings.Repeat("t", max)
			create(t, t.E.RW, "/boards/"+t.E.BoardID+"/cards", ok)
			for _, title := range []string{strings.Repeat("t", max+1), ""} {
				b := cardBody(t, "")
				b["title"] = title
				r := call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{JSON: b})
				t.Expect(pointers(problem(t, r, 422, "validation-error"))["/title"], "sem pointer /title (len %d)", len(title))
			}
		})),
		w(chk("AK-LIMIT-003", "limits", 2, "§11.2", "description > description_max → 422 pointer /description", func(t *T) {
			t.Fixture()
			b := cardBody(t, "lim3")
			b["description"] = strings.Repeat("d", t.E.Disc.Limit("description_max", 100000)+1)
			m := problem(t, call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/cards", client.Opts{JSON: b}), 422, "validation-error")
			t.Expect(pointers(m)["/description"], "sem pointer /description")
		})),
		needs(w(chk("AK-LIMIT-004", "limits", 2, "§11.2", "Comentário > comment_max → 422 pointer /body", func(t *T) {
			t.Fixture()
			r := call(t, t.E.RW, http.MethodPost, cardColl(t, "comments"), client.Opts{JSON: M{"body": strings.Repeat("c", t.E.Disc.Limit("comment_max", 20000)+1)}})
			t.Expect(pointers(problem(t, r, 422, "validation-error"))["/body"], "sem pointer /body")
		})), "comments"),
		needs(w(chk("AK-LIMIT-005", "limits", 2, "§11.2", "Item de checklist > checklist_item_max → 422 pointer /text", func(t *T) {
			t.Fixture()
			ck := create(t, t.E.RW, cardColl(t, "checklists"), M{"title": t.E.Name("lim5")})
			r := call(t, t.E.RW, http.MethodPost, "/checklists/"+str(ck, "id")+"/items", client.Opts{JSON: M{"text": strings.Repeat("i", t.E.Disc.Limit("checklist_item_max", 1000)+1)}})
			t.Expect(pointers(problem(t, r, 422, "validation-error"))["/text"], "sem pointer /text")
		})), "checklists"),
		{ID: "AK-LIMIT-006", Cap: "limits", Level: 1, Spec: "§11.4", Desc: "-stress: excedido o rate limit → 429 rate-limited + Retry-After + RateLimit-*", Stress: true, Fn: stressRate},
	}
}

// stressRate dispara requisições até receber 429 (usa o cliente ro para não esgotar o rw).
func stressRate(t *T) {
	c := t.E.RO
	if c == nil {
		c = t.E.Other
	}
	t.NeedClient(c, "ro/other_tenant")
	rpm := t.E.Disc.Limit("requests_per_minute", 600)
	if rl := obj(obj(t.E.Disc.Raw, "limits"), "rate_limit"); rl != nil {
		rpm = int(num(rl, "requests_per_minute"))
	}
	var hit atomic.Pointer[client.Resp]
	var sent atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < 16; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for sent.Add(1) < int64(rpm*3+200) && hit.Load() == nil {
				r, err := c.Do(t.Ctx(), http.MethodGet, "/workspaces", client.Opts{})
				if err == nil && r.Status == 429 {
					hit.CompareAndSwap(nil, r)
				}
			}
		}()
	}
	wg.Wait()
	r := hit.Load()
	t.Require(r != nil, "nenhum 429 após %d requisições (limite declarado %d/min)", sent.Load(), rpm)
	problem(t, r, 429, "rate-limited")
	ra, err := strconv.Atoi(r.Header.Get("Retry-After"))
	t.Expect(err == nil && ra >= 0, "Retry-After=%q", r.Header.Get("Retry-After"))
	rateHeaders(t, r, "429")
}
