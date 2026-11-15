package checks

import (
	"net/http"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

var roCommon = []string{"id", "version", "created_at", "updated_at", "deleted_at", "tenant_id", "team_id"}

// withRO devolve base + um valor para cada campo somente leitura.
func withRO(base M, fields ...string) M {
	b := M{}
	for k, v := range base {
		b[k] = v
	}
	for _, f := range fields {
		b[f] = "akconf-injetado"
	}
	return b
}

// mergePatch faz PATCH merge com If-Match.
func mergePatch(t *T, path, etag string, body M) *client.Resp {
	return call(t, t.E.RW, http.MethodPatch, path, client.Opts{JSON: body, CT: "application/merge-patch+json", Header: map[string]string{"If-Match": etag}})
}

// massChecks cobre mass assignment: campos read-only → 422 com pointer, nunca ignorados/aplicados (§5.6.4).
func massChecks() []runner.Check {
	w := func(c runner.Check) runner.Check { return needs(c, "write") }
	return []runner.Check{
		w(chk("AK-MASS-001", "mass_assignment", 2, "§5.6.4", "POST card com campos somente leitura (todos juntos e um a um) → 422 com pointer de CADA campo; nada criado", func(t *T) {
			t.Fixture()
			path := "/boards/" + t.E.BoardID + "/cards"
			fields := append(append([]string{}, roCommon...), "created_by", "completed_at", "workspace_id", "rank")
			before := len(listAll(t, t.E.RW, path, 0))
			m := problem(t, call(t, t.E.RW, http.MethodPost, path, client.Opts{JSON: withRO(cardBody(t, "mass1"), fields...)}), 422, "validation-error")
			for _, f := range fields {
				t.Expect(pointers(m)["/"+f], "errors[] sem pointer /%s", f)
			}
			for _, f := range fields {
				r := call(t, t.E.RW, http.MethodPost, path, client.Opts{JSON: withRO(cardBody(t, "mass1"), f)})
				t.Expect(r.Status == 422 && r.IsProblemJSON(), "POST com %s: status %d (esperado 422)", f, r.Status)
			}
			t.Expect(len(listAll(t, t.E.RW, path, 0)) == before, "campo somente leitura criou card")
		})),
		w(chk("AK-MASS-002", "mass_assignment", 2, "§5.6.4", "PATCH card com campo somente leitura (board_id, rank, version…) → 422 e o card não muda", func(t *T) {
			t.Fixture()
			c := mkCard(t, nil)
			path := "/cards/" + str(c, "id")
			for _, f := range append(append([]string{}, roCommon...), "created_by", "completed_at", "workspace_id", "rank", "board_id") {
				r := mergePatch(t, path, `"1"`, M{f: "akconf-injetado", "title": t.E.Name("alterado")})
				t.Expect(r.Status == 422 && r.IsProblemJSON(), "PATCH com %s: status %d (esperado 422)", f, r.Status)
				if r.Status == 422 {
					t.Expect(pointers(r.Map())["/"+f], "PATCH %s: errors[] sem pointer /%s", f, f)
				}
			}
			g, _ := getOK(t, t.E.RW, path)
			t.Expect(num(g, "version") == 1 && str(g, "title") == str(c, "title") && str(g, "created_at") == str(c, "created_at"), "card foi alterado por PATCH rejeitado: %.200s", jsonOf(g))
		})),
		w(chk("AK-MASS-003", "mass_assignment", 2, "§5.6.4", "POST/PATCH board com tenant_id, id, version… → 422; board não muda", func(t *T) {
			t.Fixture()
			path := "/workspaces/" + t.E.WID + "/boards"
			for _, f := range roCommon {
				r := call(t, t.E.RW, http.MethodPost, path, client.Opts{JSON: withRO(M{"name": t.E.Name("mass3")}, f)})
				t.Expect(r.Status == 422 && r.IsProblemJSON(), "POST board com %s: status %d", f, r.Status)
			}
			b := mkBoard(t, "mass3")
			for _, f := range roCommon {
				r := mergePatch(t, "/boards/"+str(b, "id"), `"1"`, M{f: "akconf-injetado"})
				t.Expect(r.Status == 422 && r.IsProblemJSON(), "PATCH board com %s: status %d", f, r.Status)
			}
			g, _ := getOK(t, t.E.RW, "/boards/"+str(b, "id"))
			t.Expect(num(g, "version") == 1 && str(g, "id") == str(b, "id"), "board alterado: %.150s", jsonOf(g))
		})),
		needs(w(chk("AK-MASS-004", "mass_assignment", 2, "§5.6.4", "Comentário: author no POST e card_id no PATCH → 422", func(t *T) {
			t.Fixture()
			coll := cardColl(t, "comments")
			r := call(t, t.E.RW, http.MethodPost, coll, client.Opts{JSON: M{"body": "x", "author": M{"principal_id": "akconf-fake"}}})
			t.Expect(pointers(problem(t, r, 422, "validation-error"))["/author"], "sem pointer /author")
			c := create(t, t.E.RW, coll, M{"body": "ok"})
			r2 := mergePatch(t, "/comments/"+str(c, "id"), `"1"`, M{"card_id": "akconf-outro"})
			t.Expect(pointers(problem(t, r2, 422, "validation-error"))["/card_id"], "sem pointer /card_id")
		})), "comments"),
		needs(w(chk("AK-MASS-005", "mass_assignment", 2, "§5.6.4", "Coluna: rank e implicit no POST → 422", func(t *T) {
			t.Fixture()
			for _, f := range []string{"rank", "implicit", "id"} {
				r := call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/columns", client.Opts{JSON: withRO(M{"name": t.E.Name("mass5"), "category": "todo"}, f)})
				t.Expect(r.Status == 422 && r.IsProblemJSON(), "POST coluna com %s: status %d", f, r.Status)
			}
		})), "columns", "columns_mutable"),
		needs(w(chk("AK-MASS-006", "mass_assignment", 2, "§5.6.4", "Item de checklist: done_at no PATCH → 422", func(t *T) {
			t.Fixture()
			ck := create(t, t.E.RW, cardColl(t, "checklists"), M{"title": t.E.Name("mass6")})
			it := create(t, t.E.RW, "/checklists/"+str(ck, "id")+"/items", M{"text": t.E.Name("i")})
			r := mergePatch(t, "/items/"+str(it, "id"), `"1"`, M{"done_at": "2020-01-01T00:00:00Z"})
			t.Expect(pointers(problem(t, r, 422, "validation-error"))["/done_at"], "sem pointer /done_at")
		})), "checklists"),
	}
}
