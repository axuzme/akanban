package checks

import (
	"net/http"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

// etagChecks cobre If-Match / ETag / merge patch (spec §5.4, §5.6).
func etagChecks() []runner.Check {
	w := func(c runner.Check) runner.Check { return needs(c, "write", "etag") }
	return []runner.Check{
		w(chk("AK-ETAG-001", "etag", 2, "§5.4.3", "PATCH sem If-Match → 428 precondition-required e nada muda", func(t *T) {
			t.Fixture()
			c := mkCard(t, nil)
			r := call(t, t.E.RW, http.MethodPatch, "/cards/"+str(c, "id"), client.Opts{JSON: M{"title": "x"}, CT: "application/merge-patch+json"})
			problem(t, r, 428, "precondition-required")
			g, _ := getOK(t, t.E.RW, "/cards/"+str(c, "id"))
			t.Expect(num(g, "version") == 1 && str(g, "title") == str(c, "title"), "PATCH sem If-Match foi aplicado")
		})),
		w(chk("AK-ETAG-002", "etag", 2, "§5.4.4", "If-Match defasado → 412 version-conflict com ETag atual e extensão current", func(t *T) {
			t.Fixture()
			c := mkCard(t, nil)
			id := "/cards/" + str(c, "id")
			patchOK(t, t.E.RW, id, `"1"`, M{"title": t.E.Name("v2")})
			r := call(t, t.E.RW, http.MethodPatch, id, client.Opts{JSON: M{"title": "perdido"}, Header: map[string]string{"If-Match": `"1"`}})
			m := problem(t, r, 412, "version-conflict")
			t.Expect(r.ETag() == `"2"`, "ETag do 412 = %q, esperado \"2\"", r.ETag())
			cur := obj(m, "current")
			t.Expect(cur != nil && num(cur, "version") == 2 && str(cur, "id") == str(c, "id"), "extensão current ausente/errada: %s", jsonOf(m["current"]))
			g, _ := getOK(t, t.E.RW, id)
			t.Expect(str(g, "title") == t.E.Name("v2"), "update perdido: título=%q", str(g, "title"))
		})),
		w(chk("AK-ETAG-003", "etag", 2, "§5.4.7", "Sequência de conflito: 412 → reaplica sobre current → 200, sem perder a mudança do outro", func(t *T) {
			t.Fixture()
			c := mkCard(t, nil)
			id := "/cards/" + str(c, "id")
			patchOK(t, t.E.RW, id, `"1"`, M{"title": t.E.Name("do-outro")})
			r := call(t, t.E.RW, http.MethodPatch, id, client.Opts{JSON: M{"description": "minha"}, Header: map[string]string{"If-Match": `"1"`}})
			m := problem(t, r, 412, "version-conflict")
			cur := obj(m, "current")
			t.Require(cur != nil, "412 sem current")
			got, pr := patchOK(t, t.E.RW, id, r.ETag(), M{"description": "minha"})
			t.Expect(pr.ETag() == `"3"` && num(got, "version") == 3, "após merge: ETag %q version %v", pr.ETag(), got["version"])
			t.Expect(str(got, "title") == t.E.Name("do-outro") && str(got, "description") == "minha", "merge perdeu campos: %.200s", jsonOf(got))
		})),
		w(chk("AK-ETAG-004", "etag", 2, "§5.4.3", "DELETE sem If-Match → 428; DELETE defasado → 412; recurso permanece", func(t *T) {
			t.Fixture()
			c := mkCard(t, nil)
			id := "/cards/" + str(c, "id")
			patchOK(t, t.E.RW, id, `"1"`, M{"title": t.E.Name("v2")})
			problem(t, del(t, t.E.RW, id, ""), 428, "precondition-required")
			problem(t, del(t, t.E.RW, id, `"1"`), 412, "version-conflict")
			getOK(t, t.E.RW, id)
		})),
		w(chk("AK-ETAG-005", "etag", 2, "§5.4.1", "Versão cresce estritamente a cada PATCH e o ETag acompanha", func(t *T) {
			t.Fixture()
			c := mkCard(t, nil)
			id, tag := "/cards/"+str(c, "id"), `"1"`
			for v := 2; v <= 4; v++ {
				got, pr := patchOK(t, t.E.RW, id, tag, M{"title": t.E.Name("t" + itoa(v))})
				t.Expect(int(num(got, "version")) == v && pr.ETag() == etagOf(float64(v)), "v=%d: version %v ETag %q", v, got["version"], pr.ETag())
				tag = pr.ETag()
			}
		})),
		w(chk("AK-ETAG-006", "etag", 2, "§5.6.1", "Merge patch aceita application/json e merge-patch+json; null limpa campo opcional", func(t *T) {
			t.Fixture()
			c := mkCard(t, M{"description": "algo"})
			id := "/cards/" + str(c, "id")
			r := call(t, t.E.RW, http.MethodPatch, id, client.Opts{JSON: M{"description": nil}, CT: "application/json", Header: map[string]string{"If-Match": `"1"`}})
			wantStatus(t, r, 200)
			t.Expect(r.Map()["description"] == nil, "description não foi limpa: %v", r.Map()["description"])
			got, _ := patchOK(t, t.E.RW, id, r.ETag(), M{"priority": nil, "title": t.E.Name("ok")})
			t.Expect(str(got, "title") == t.E.Name("ok"), "merge-patch+json falhou")
		})),
		w(chk("AK-ETAG-007", "etag", 2, "§5.6.3", "PATCH {title:null} em campo obrigatório → 422 validation-error com pointer /title", func(t *T) {
			t.Fixture()
			c := mkCard(t, nil)
			r := call(t, t.E.RW, http.MethodPatch, "/cards/"+str(c, "id"), client.Opts{JSON: M{"title": nil}, CT: "application/merge-patch+json", Header: map[string]string{"If-Match": `"1"`}})
			m := problem(t, r, 422, "validation-error")
			t.Expect(pointers(m)["/title"], "errors[] sem pointer /title: %s", jsonOf(m["errors"]))
		})),
		w(chk("AK-ETAG-008", "etag", 2, "§5.4.3", "Todo recurso patchável/excluível exige If-Match (PATCH e DELETE sem ele → 428)", func(t *T) {
			t.Fixture()
			for _, r := range resources() {
				ok := true
				for _, n := range r.needs {
					ok = ok && t.E.Disc.Has(n)
				}
				if !ok {
					continue
				}
				coll, body := r.parent(t)
				m := create(t, t.E.RW, coll, body)
				path := r.itemPath + str(m, "id")
				if !r.noPatch {
					problem(t, call(t, t.E.RW, http.MethodPatch, path, client.Opts{JSON: r.patch(t), CT: "application/merge-patch+json"}), 428, "precondition-required")
				}
				problem(t, del(t, t.E.RW, path, ""), 428, "precondition-required")
			}
		})),
	}
}
