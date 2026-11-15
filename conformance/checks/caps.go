package checks

import (
	"net/http"
	"strings"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

// anyCard devolve o id de um card existente do board (ou um id fictício).
func anyCard(t *T) string {
	r := call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID+"/cards?limit=1", client.Opts{})
	if r.Status == 200 && len(r.Items()) > 0 {
		return str(r.Items()[0], "id")
	}
	return "akconf-sem-card"
}

// anyColumn devolve o id de uma coluna do board fixture.
func anyColumn(t *T) string {
	if len(t.E.ColIDs) > 0 {
		return t.E.ColIDs[0]
	}
	return "akconf-sem-coluna"
}

// capProbe liga uma capability ausente às requisições que devem responder 501.
type capProbe struct {
	cap  string
	reqs func(t *T) []probe
}

func capProbes() []capProbe {
	ifm := func(p probe) probe { return p }
	return []capProbe{
		{"checklists", func(t *T) []probe {
			c := anyCard(t)
			return []probe{{"GET", "/cards/" + c + "/checklists", nil}, {"POST", "/cards/" + c + "/checklists", M{"title": "x"}}}
		}},
		{"labels", func(t *T) []probe {
			b := t.E.BoardID
			return []probe{{"GET", "/boards/" + b + "/labels", nil}, {"POST", "/boards/" + b + "/labels", M{"name": "x", "color": "#FF0000"}}}
		}},
		{"custom_fields", func(t *T) []probe {
			b := t.E.BoardID
			return []probe{{"GET", "/boards/" + b + "/custom-fields", nil}, {"POST", "/boards/" + b + "/custom-fields", M{"name": "x", "type": "text"}}}
		}},
		{"comments", func(t *T) []probe {
			c := anyCard(t)
			return []probe{{"GET", "/cards/" + c + "/comments", nil}, {"POST", "/cards/" + c + "/comments", M{"body": "x"}}}
		}},
		{"attachments", func(t *T) []probe {
			c := anyCard(t)
			return []probe{{"GET", "/cards/" + c + "/attachments", nil},
				{"POST", "/cards/" + c + "/attachments", M{"name": "a", "media_type": "text/plain", "url": "https://x.example.test/a"}}}
		}},
		{"dependencies", func(t *T) []probe {
			c := anyCard(t)
			return []probe{{"GET", "/cards/" + c + "/dependencies", nil}, {"POST", "/cards/" + c + "/dependencies", M{"depends_on_card_id": "akconf-x"}}}
		}},
		{"principals", func(t *T) []probe { return []probe{{"GET", "/workspaces/" + t.E.WID + "/principals", nil}} }},
		{"webhooks", func(t *T) []probe {
			return []probe{{"GET", "/webhook-subscriptions", nil}, {"POST", "/webhook-subscriptions", M{"url": "https://x.example.test/h", "event_types": []any{"*"}}}}
		}},
		{"sync", func(t *T) []probe { return []probe{{"GET", "/workspaces/" + t.E.WID + "/changes", nil}} }},
		{"workspaces_write", func(t *T) []probe { return []probe{{"POST", "/workspaces", M{"name": "x"}}} }},
		{"write", func(t *T) []probe {
			return []probe{{"POST", "/workspaces/" + t.E.WID + "/boards", M{"name": "x"}}, {"POST", "/boards/" + t.E.BoardID + "/cards", M{"title": "x"}},
				ifm(probe{"PATCH", "/boards/" + t.E.BoardID, M{"name": "x"}}), ifm(probe{"DELETE", "/boards/" + t.E.BoardID, nil})}
		}},
		{"rank", func(t *T) []probe {
			return []probe{{"POST", "/cards/" + anyCard(t) + "/move", M{"column_id": anyColumn(t)}}}
		}},
		{"assignees", func(t *T) []probe {
			return []probe{{"GET", "/boards/" + t.E.BoardID + "/cards?assignee=akconf-x", nil}}
		}},
	}
}

// capChecks: endpoints de capability não declarada → 501 capability-unsupported (nunca 404 mudo).
func capChecks() []runner.Check {
	var out []runner.Check
	n := 0
	for _, p := range capProbes() {
		p := p
		n++
		out = append(out, missing(chk("AK-CAP-"+pad3(n), "capabilities", 1, "§8.6, §5.12.2",
			"capability "+p.cap+" não declarada → endpoints respondem 501 capability-unsupported", func(t *T) {
				t.Fixture()
				for _, q := range p.reqs(t) {
					r := q.run(t, t.E.RW, client.Opts{})
					problem(t, r, 501, "capability-unsupported")
				}
			}), p.cap))
	}
	n++
	out = append(out, missing(chk("AK-CAP-"+pad3(n), "capabilities", 1, "§5.12.4, §2.4.1", "columns=false: GET columns devolve UMA coluna implícita (implicit:true); POST/DELETE de coluna → 501", func(t *T) {
		t.Fixture()
		r := call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID+"/columns", client.Opts{})
		wantStatus(t, r, 200)
		it := r.Items()
		t.Require(len(it) == 1, "esperava exatamente 1 coluna implícita, vieram %d", len(it))
		t.Expect(it[0]["implicit"] == true, "coluna não marcada implicit:true: %s", jsonOf(it[0]))
		problem(t, call(t, t.E.RW, http.MethodPost, "/boards/"+t.E.BoardID+"/columns", client.Opts{JSON: M{"name": "x", "category": "todo"}}), 501, "capability-unsupported")
		problem(t, call(t, t.E.RW, http.MethodDelete, "/columns/"+str(it[0], "id"), client.Opts{Header: map[string]string{"If-Match": `"1"`}}), 501, "capability-unsupported")
	}), "columns"))
	n++
	cm := needs(missing(chk("AK-CAP-"+pad3(n), "capabilities", 1, "§5.12, ADENDO columns_mutable", "columns_mutable=false: POST/PATCH/DELETE/move de coluna → 501 capability-unsupported; GET lista as colunas fixas", func(t *T) {
		t.Fixture()
		r := call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID+"/columns", client.Opts{})
		wantStatus(t, r, 200)
		t.Require(len(r.Items()) > 0, "board sem colunas fixas")
		col, h := str(r.Items()[0], "id"), map[string]string{"If-Match": `"1"`}
		for _, q := range []struct {
			m, p string
			b    M
		}{{"POST", "/boards/" + t.E.BoardID + "/columns", M{"name": "x", "category": "todo"}}, {"PATCH", "/columns/" + col, M{"name": "x"}},
			{"DELETE", "/columns/" + col, nil}, {"POST", "/columns/" + col + "/move", M{"after_id": col}}} {
			problem(t, call(t, t.E.RW, q.m, q.p, client.Opts{JSON: q.b, Header: h}), 501, "capability-unsupported")
		}
	}), "columns_mutable"), "columns")
	out = append(out, cm)
	return out
}

// pad3 formata n com 3 dígitos.
func pad3(n int) string { return strings.Repeat("0", 3-len(itoa(n))) + itoa(n) }
