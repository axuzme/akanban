package checks

import (
	"net/http"
	"strings"
	"sync"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

// ikey gera uma Idempotency-Key única.
func ikey(t *T, tag string) string { return "akconf-" + t.E.Tag + "-" + tag + "-" + itoa(next()) }

// countByTitle conta cards do board com o título.
func countByTitle(t *T, board, title string) int {
	n := 0
	for _, c := range listAll(t, t.E.RW, "/boards/"+board+"/cards", 0) {
		if str(c, "title") == title {
			n++
		}
	}
	return n
}

// idemChecks cobre Idempotency-Key (spec §5.7).
func idemChecks() []runner.Check {
	w := func(c runner.Check) runner.Check { return needs(c, "write", "idempotency") }
	post := func(t *T, c *client.Client, path string, body M, key string) *client.Resp {
		return call(t, c, http.MethodPost, path, client.Opts{JSON: body, Header: map[string]string{"Idempotency-Key": key}})
	}
	return []runner.Check{
		w(chk("AK-IDEM-001", "idempotency", 2, "§5.7.3", "Replay idêntico → mesma resposta (status+corpo+Location+ETag), Idempotent-Replayed: true, um único recurso criado", func(t *T) {
			t.Fixture()
			path, body, key := "/boards/"+t.E.BoardID+"/cards", cardBody(t, "idem1"), ikey(t, "a")
			r1 := post(t, t.E.RW, path, body, key)
			t.Require(r1.Status == 201, "primeiro POST: status %d", r1.Status)
			t.Expect(r1.Header.Get("Idempotent-Replayed") == "", "primeira resposta já marcada como replay")
			r2 := post(t, t.E.RW, path, body, key)
			t.Expect(r2.Status == r1.Status, "replay status %d != %d", r2.Status, r1.Status)
			t.Expect(string(r2.Body) == string(r1.Body), "replay com corpo diferente")
			t.Expect(r2.Header.Get("Idempotent-Replayed") == "true", "Idempotent-Replayed=%q", r2.Header.Get("Idempotent-Replayed"))
			t.Expect(r2.Header.Get("Location") == r1.Header.Get("Location") && r2.ETag() == r1.ETag(), "Location/ETag do replay diferem")
			t.Expect(countByTitle(t, t.E.BoardID, str(body, "title")) == 1, "replay criou duplicata")
		})),
		w(chk("AK-IDEM-002", "idempotency", 2, "§5.7.3", "Mesma chave com corpo diferente → 422 idempotency-key-reuse", func(t *T) {
			t.Fixture()
			path, key := "/boards/"+t.E.BoardID+"/cards", ikey(t, "b")
			r1 := post(t, t.E.RW, path, cardBody(t, "idem2a"), key)
			t.Require(r1.Status == 201, "primeiro POST: status %d", r1.Status)
			problem(t, post(t, t.E.RW, path, cardBody(t, "idem2b"), key), 422, "idempotency-key-reuse")
		})),
		w(chk("AK-IDEM-003", "idempotency", 2, "§5.7.1.4", "Escopo inclui o path: mesma chave em path diferente é independente", func(t *T) {
			t.Fixture()
			b2 := mkBoard(t, "idem3")
			key := ikey(t, "c")
			colB2 := ""
			if len(t.E.ColIDs) > 0 && t.E.Disc.Has("columns") {
				colB2 = "x"
			}
			_ = colB2
			r1 := post(t, t.E.RW, "/boards/"+t.E.BoardID+"/cards", cardBody(t, "idem3"), key)
			t.Require(r1.Status == 201, "POST 1: status %d", r1.Status)
			r2 := post(t, t.E.RW, "/workspaces/"+t.E.WID+"/boards", M{"name": t.E.Name("idem3-" + str(b2, "id"))}, key)
			t.Expect(r2.Status == 201 && r2.Header.Get("Idempotent-Replayed") != "true", "path diferente com mesma chave: status %d replay=%q", r2.Status, r2.Header.Get("Idempotent-Replayed"))
		})),
		w(chk("AK-IDEM-004", "idempotency", 2, "§5.7.3", "Concorrência: 8 POSTs simultâneos com a mesma chave criam UM recurso; os demais replay ou 409 idempotency-in-progress + Retry-After", func(t *T) {
			t.Fixture()
			path, body, key := "/boards/"+t.E.BoardID+"/cards", cardBody(t, "idem4"), ikey(t, "d")
			var wg sync.WaitGroup
			rs := make([]*client.Resp, 8)
			for i := range rs {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					rs[i], _ = t.E.RW.Do(t.Ctx(), http.MethodPost, path, client.Opts{JSON: body, Header: map[string]string{"Idempotency-Key": key}})
				}(i)
			}
			wg.Wait()
			created := 0
			for _, r := range rs {
				switch {
				case r == nil:
					t.Errorf("erro de transporte em requisição concorrente")
				case r.Status == 201:
					created++
				case r.Status == 409:
					problem(t, r, 409, "idempotency-in-progress")
					t.Expect(r.Header.Get("Retry-After") != "", "409 sem Retry-After")
				default:
					t.Errorf("status inesperado %d: %.150s", r.Status, r.Body)
				}
			}
			t.Expect(created >= 1, "nenhuma requisição concluiu com 201")
			t.Expect(countByTitle(t, t.E.BoardID, str(body, "title")) == 1, "concorrência criou %d recursos (esperado 1)", countByTitle(t, t.E.BoardID, str(body, "title")))
		})),
		w(chk("AK-IDEM-005", "idempotency", 2, "§5.7.3.2", "Chave é escopada por cliente/tenant: outro tenant com a mesma chave não recebe a resposta do primeiro", func(t *T) {
			t.Fixture()
			o := t.NeedClient(t.E.Other, "other_tenant")
			path, key := "/boards/"+t.E.BoardID+"/cards", ikey(t, "e")
			body := cardBody(t, "idem5")
			r1 := post(t, t.E.RW, path, body, key)
			t.Require(r1.Status == 201, "POST: status %d", r1.Status)
			r2 := post(t, o, path, body, key)
			t.Expect(r2.Status == 404, "outro tenant: status %d, esperado 404", r2.Status)
			t.Expect(r2.Header.Get("Idempotent-Replayed") != "true", "resposta de outro cliente servida como replay")
			noLeak(t, r2, str(body, "title"), str(r1.Map(), "id"))
		})),
		w(chk("AK-IDEM-006", "idempotency", 2, "§5.7.1.2", "Sem Idempotency-Key o POST funciona e não deduplica", func(t *T) {
			t.Fixture()
			path, body := "/boards/"+t.E.BoardID+"/cards", cardBody(t, "idem6")
			a, b := create(t, t.E.RW, path, body), create(t, t.E.RW, path, body)
			t.Expect(str(a, "id") != str(b, "id"), "dois POSTs sem chave devolveram o mesmo id")
		})),
		w(chk("AK-IDEM-007", "idempotency", 2, "§5.7.1.1", "Idempotency-Key com 256 caracteres → 400/422 validation-error", func(t *T) {
			t.Fixture()
			r := post(t, t.E.RW, "/boards/"+t.E.BoardID+"/cards", cardBody(t, "idem7"), strings.Repeat("k", 256))
			t.Expect(r.Status == 400 || r.Status == 422, "status %d", r.Status)
			problem(t, r, r.Status, "validation-error")
		})),
		needs(w(chk("AK-IDEM-008", "idempotency", 2, "§5.7.1.1", "Ação (move) com Idempotency-Key: replay devolve a mesma resposta", func(t *T) {
			t.Fixture()
			a, b := mkCard(t, nil), mkCard(t, nil)
			path, key := "/cards/"+str(b, "id")+"/move", ikey(t, "f")
			body := M{"before_id": str(a, "id")}
			r1 := post(t, t.E.RW, path, body, key)
			t.Require(r1.Status == 200, "move: status %d (%.150s)", r1.Status, r1.Body)
			r2 := post(t, t.E.RW, path, body, key)
			t.Expect(r2.Status == 200 && string(r2.Body) == string(r1.Body) && r2.Header.Get("Idempotent-Replayed") == "true", "replay do move: status %d replay=%q", r2.Status, r2.Header.Get("Idempotent-Replayed"))
		})), "rank"),
	}
}
