package checks

import (
	"net/http"
	"regexp"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

var (
	roles = map[string]bool{"backlog": true, "in_progress": true, "review": true, "done": true}
	idRe  = regexp.MustCompile(`^[A-Za-z0-9._~-]{1,128}$`)
)

// columnShape valida is_terminal (bool), role (null|enum) e order_revision (string opaca não vazia) de uma coluna.
func columnShape(t *T, c M) {
	_, term := c["is_terminal"].(bool)
	t.Expect(term, "coluna %s: is_terminal ausente/não booleano: %.200s", str(c, "id"), jsonOf(c))
	rv, hasRole := c["role"]
	t.Expect(hasRole && (rv == nil || roles[str(c, "role")]), "coluna %s: role deve estar presente como null ou enum, veio %v", str(c, "id"), rv)
	rev, isStr := c["order_revision"].(string)
	t.Expect(isStr && rev != "", "coluna %s: order_revision deve ser string opaca não vazia: %v", str(c, "id"), c["order_revision"])
}

// columnExtChecks cobre is_terminal/role/order_revision, columns_mutable por board e ids opacos.
func columnExtChecks() []runner.Check {
	cm := func(c runner.Check) runner.Check { return needs(c, "write", "columns", "columns_mutable") }
	return []runner.Check{
		chk("AK-CORE-007", "core", 1, "§2.5", "Column expõe is_terminal (bool), role (null|backlog|in_progress|review|done) e order_revision (string opaca), tipados", func(t *T) {
			t.Fixture()
			cols := listAll(t, t.E.RW, "/boards/"+t.E.BoardID+"/columns", 0)
			t.Require(len(cols) > 0, "board sem colunas")
			for _, c := range cols {
				columnShape(t, c)
			}
		}),
		cm(chk("AK-COLUMN-011", "columns", 2, "§2.5.1, §2.5.5", "Column aceita is_terminal e role no create/PATCH (ortogonais a category); defaults false/null; role null limpa", func(t *T) {
			t.Fixture()
			b := mkBoard(t, "col11")
			bid := str(b, "id")
			needMutable(t, b)
			path := "/boards/" + bid + "/columns"
			d := create(t, t.E.RW, path, M{"name": t.E.Name("d"), "category": "done"})
			t.Expect(d["is_terminal"] == false && d["role"] == nil, "defaults is_terminal=false/role=null: %.200s", jsonOf(d))
			columnShape(t, d)
			for role := range roles {
				c := create(t, t.E.RW, path, M{"name": t.E.Name("r-" + role), "category": "cancelled", "is_terminal": true, "role": role})
				t.Expect(c["is_terminal"] == true && str(c, "role") == role, "create role=%s: %.200s", role, jsonOf(c))
				g, _ := getOK(t, t.E.RW, "/columns/"+str(c, "id"))
				t.Expect(g["is_terminal"] == true && str(g, "role") == role && str(g, "category") == "cancelled", "GET após create role=%s: %.200s", role, jsonOf(g))
			}
			p, pr := patchOK(t, t.E.RW, "/columns/"+str(d, "id"), etagOf(num(d, "version")), M{"role": "review", "is_terminal": true})
			t.Expect(str(p, "role") == "review" && p["is_terminal"] == true && str(p, "category") == "done", "PATCH role/is_terminal: %.200s", jsonOf(p))
			q, _ := patchOK(t, t.E.RW, "/columns/"+str(d, "id"), pr.ETag(), M{"role": nil})
			t.Expect(q["role"] == nil && q["is_terminal"] == true, "PATCH role:null deve limpar o role e manter is_terminal: %.200s", jsonOf(q))
		})),
		cm(chk("AK-COLUMN-012", "columns", 2, "§2.5.1, §5.6.4", "role inválido e is_terminal não booleano → 422 validation-error com pointer; order_revision é somente leitura (422); coluna intacta", func(t *T) {
			t.Fixture()
			b := mkBoard(t, "col12")
			bid := str(b, "id")
			needMutable(t, b)
			path := "/boards/" + bid + "/columns"
			for field, val := range map[string]any{"role": "bogus", "is_terminal": "yes", "order_revision": 7} {
				m := problem(t, call(t, t.E.RW, http.MethodPost, path, client.Opts{JSON: M{"name": t.E.Name("x"), "category": "todo", field: val}}), 422, "validation-error")
				t.Expect(pointers(m)["/"+field], "POST com %s inválido: errors[] sem pointer /%s", field, field)
			}
			c := create(t, t.E.RW, path, M{"name": t.E.Name("ok"), "category": "todo", "role": "backlog"})
			for field, val := range map[string]any{"role": "bogus", "is_terminal": 1, "order_revision": 99} {
				r := mergePatch(t, "/columns/"+str(c, "id"), `"1"`, M{field: val})
				m := problem(t, r, 422, "validation-error")
				t.Expect(pointers(m)["/"+field], "PATCH com %s inválido: errors[] sem pointer /%s", field, field)
			}
			g, _ := getOK(t, t.E.RW, "/columns/"+str(c, "id"))
			t.Expect(num(g, "version") == 1 && str(g, "role") == "backlog" && str(g, "order_revision") == str(c, "order_revision"), "coluna mudou após PATCH rejeitado: %.200s", jsonOf(g))
		})),
		needs(chk("AK-COLUMN-013", "columns", 1, "§2.4.3, §8.3", "Board.columns_mutable=false (por board): POST/PATCH/DELETE/move de coluna → 501 capability-unsupported; GET funciona", func(t *T) {
			t.Fixture()
			var fixed M
			for _, bd := range listAll(t, t.E.RW, "/workspaces/"+t.E.WID+"/boards", 0) {
				if bd["columns_mutable"] == false {
					if cols := listAll(t, t.E.RW, "/boards/"+str(bd, "id")+"/columns", 0); len(cols) > 0 && cols[0]["implicit"] != true {
						fixed = bd
						break
					}
				}
			}
			if fixed == nil {
				t.Skipf("nenhum board com colunas reais e columns_mutable=false visível (host sem board de colunas fixas)")
			}
			bid := str(fixed, "id")
			cols := listAll(t, t.E.RW, "/boards/"+bid+"/columns", 0)
			col, h := str(cols[0], "id"), map[string]string{"If-Match": etagOf(num(cols[0], "version"))}
			for _, q := range []struct {
				m, p string
				b    M
			}{{"POST", "/boards/" + bid + "/columns", M{"name": "x", "category": "todo"}}, {"PATCH", "/columns/" + col, M{"name": "x"}},
				{"DELETE", "/columns/" + col, nil}, {"POST", "/columns/" + col + "/move", M{"position": 0}}} {
				ct := ""
				if q.m == "PATCH" {
					ct = "application/merge-patch+json"
				}
				problem(t, call(t, t.E.RW, q.m, q.p, client.Opts{JSON: q.b, Header: h, CT: ct}), 501, "capability-unsupported")
			}
			alive(t, "/columns/"+col)
		}), "write", "columns"),
		chk("AK-DISC-011", "discovery", 1, "§8.2, §8.4.4b", "rank_stability ∈ {stable,derived} coerente com rank (dense-integer ⇒ derived; fractional-index ⇒ stable); derived + sync ⇒ column.reordered em event_types", func(t *T) {
			d := t.E.Disc
			rs := d.Str("rank_stability", "stable")
			t.Expect(rs == "stable" || rs == "derived", "rank_stability=%q inválido", rs)
			switch d.Str("rank", "none") {
			case "dense-integer":
				t.Expect(rs == "derived", "rank=dense-integer exige rank_stability=derived (veio %q)", rs)
			case "fractional-index":
				t.Expect(rs == "stable", "rank=fractional-index exige rank_stability=stable (veio %q)", rs)
			}
			if rs == "derived" && d.Has("sync") {
				t.Expect(contains(arr(d.Raw, "event_types"), "akanban.v1.column.reordered"), "derived + sync exige akanban.v1.column.reordered em event_types")
			}
			for _, k := range []string{"move_position", "polling"} {
				if v, has := d.Caps()[k]; has {
					_, isBool := v.(bool)
					t.Expect(isBool, "capability %q deve ser booleana, veio %v", k, v)
				}
			}
		}),
		chk("AK-DISC-012", "discovery", 1, "§2.4.3, §8.3", "Board.columns_mutable (bool, efetivo) presente em todo board; capability columns_mutable=false ou columns=false ⇒ todo board false", func(t *T) {
			t.Fixture()
			caps := t.E.Disc.Caps()
			capMut := t.E.Disc.Has("columns")
			if v, declared := caps["columns_mutable"].(bool); declared && !v {
				capMut = false
			}
			boards := listAll(t, t.E.RW, "/workspaces/"+t.E.WID+"/boards", 0)
			t.Require(len(boards) > 0, "workspace sem boards")
			for _, b := range boards {
				v, isBool := b["columns_mutable"].(bool)
				t.Expect(isBool, "board %s sem columns_mutable booleano: %.150s", str(b, "id"), jsonOf(b))
				t.Expect(capMut || !v, "capability global impede colunas mutáveis mas board %s declara columns_mutable=true", str(b, "id"))
			}
			g, _ := getOK(t, t.E.RW, "/boards/"+t.E.BoardID)
			t.Expect(g["columns_mutable"] != nil, "GET /boards/{id} sem columns_mutable")
		}),
		chk("AK-ID-001", "ids", 1, "§1.5.1, §5.15", "ids são strings opacas [A-Za-z0-9._~-]{1,128}; GET devolve exatamente o id recebido (a suíte nunca parseia ids)", func(t *T) {
			t.Fixture()
			seen := map[string]string{}
			note := func(kind string, items []M) {
				for _, it := range items {
					seen[str(it, "id")] = kind
				}
			}
			note("boards", listAll(t, t.E.RW, "/workspaces/"+t.E.WID+"/boards", 0))
			note("columns", listAll(t, t.E.RW, "/boards/"+t.E.BoardID+"/columns", 0))
			note("cards", listAll(t, t.E.RW, "/boards/"+t.E.BoardID+"/cards", 0))
			if t.E.Disc.Has("write") {
				note("cards", []M{mkCard(t, nil)})
			}
			t.Require(len(seen) > 0, "nenhum id observado")
			t.Expect(idRe.MatchString(t.E.WID), "workspace id %q fora do charset/tamanho", t.E.WID)
			for id, kind := range seen {
				t.Expect(idRe.MatchString(id), "id de %s %q fora de [A-Za-z0-9._~-]{1,128}", kind, id)
			}
			for _, p := range []struct{ prefix, id string }{{"/boards/", t.E.BoardID}, {"/columns/", t.E.ColIDs[0]}} {
				g, _ := getOK(t, t.E.RW, p.prefix+p.id)
				t.Expect(str(g, "id") == p.id, "GET %s%s devolveu id %q", p.prefix, p.id, str(g, "id"))
			}
		}),
	}
}

// contains informa se l (array JSON) contém a string s.
func contains(l []any, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
