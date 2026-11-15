package app_test

import (
	"net/url"
	"testing"
	"time"
)

// pollPaths lista as 4 listagens com polling (boards, columns, cards, labels) de um board novo.
func pollPaths(e *env, b string) map[string]string {
	return map[string]string{
		"boards":  B + "/workspaces/" + e.seed.WorkspaceA + "/boards",
		"columns": B + "/boards/" + b + "/columns",
		"cards":   B + "/boards/" + b + "/cards",
		"labels":  B + "/boards/" + b + "/labels",
	}
}

// TestPollingUpdatedSince: `updated_at > valor` ESTRITO, ordem (updated_at,id), cursor consistente, nos 4 recursos.
func TestPollingUpdatedSince(t *testing.T) {
	e := newEnv(t)
	b := e.board("poll")
	col := e.col(b, "C", "todo")
	l1 := e.mk("rw", B+"/boards/"+b+"/labels", map[string]any{"name": "l1", "color": "red"}).str("id")
	l2 := e.mk("rw", B+"/boards/"+b+"/labels", map[string]any{"name": "l2", "color": "red"}).str("id")
	a, c, d := e.card(b, col, "a"), e.card(b, col, "c"), e.card(b, col, "d")
	time.Sleep(5 * time.Millisecond)
	e.patch("rw", B+"/cards/"+a, map[string]any{"title": "a2"}).must(t, 200) // a passa a ser o mais recente
	e.call("rw", "PATCH", B+"/labels/"+l1, map[string]any{"name": "l1b"}, "If-Match", `"1"`).must(t, 200)

	got := func(path, since string, lim int) []map[string]any {
		u := path + "?updated_since=" + url.QueryEscape(since) + "&limit=" + ptr(lim)
		return e.call("rw", "GET", u, nil).must(t, 200).items()
	}
	// ordem (updated_at asc, id asc) em cards: c, d (criação) depois a (patch)
	items := got(pollPaths(e, b)["cards"], "2000-01-01T00:00:00Z", 100)
	if len(items) != 3 || items[2]["id"] != a || items[0]["id"] != c || items[1]["id"] != d {
		t.Fatalf("ordem de polling: %v", items)
	}
	for i := 1; i < len(items); i++ {
		if items[i-1]["updated_at"].(string) > items[i]["updated_at"].(string) {
			t.Errorf("updated_at fora de ordem: %v", items)
		}
	}
	// estrito: since == updated_at do último exclui o último; 1ns antes inclui
	last := items[2]["updated_at"].(string)
	if n := len(got(pollPaths(e, b)["cards"], last, 100)); n != 0 {
		t.Errorf("updated_since igual ao updated_at deve excluir (estrito): %d", n)
	}
	lt, _ := time.Parse(time.RFC3339Nano, last)
	if n := len(got(pollPaths(e, b)["cards"], lt.Add(-time.Microsecond).Format(time.RFC3339Nano), 100)); n != 1 {
		t.Errorf("1µs antes deve incluir só o último: %d", n)
	}
	// paginação com cursor segue a mesma ordem (limit 1)
	u := pollPaths(e, b)["cards"] + "?updated_since=2000-01-01T00:00:00Z&limit=1"
	var seen []string
	for i := 0; i < 5; i++ {
		r := e.call("rw", "GET", u, nil).must(t, 200)
		for _, it := range r.items() {
			seen = append(seen, it["id"].(string))
		}
		nc, _ := r.J["next_cursor"].(string)
		if r.J["has_more"] != true {
			break
		}
		u = pollPaths(e, b)["cards"] + "?updated_since=2000-01-01T00:00:00Z&limit=1&cursor=" + nc
	}
	if len(seen) != 3 || seen[0] != c || seen[2] != a {
		t.Errorf("paginação em polling: %v", seen)
	}
	// labels, colunas e boards também aceitam o filtro
	if ls := got(pollPaths(e, b)["labels"], "2000-01-01T00:00:00Z", 100); len(ls) != 2 || ls[0]["id"] != l2 || ls[1]["id"] != l1 {
		t.Errorf("labels em polling: %v", ls)
	}
	if cs := got(pollPaths(e, b)["columns"], "2000-01-01T00:00:00Z", 100); len(cs) != 1 || cs[0]["id"] != col {
		t.Errorf("columns em polling: %v", cs)
	}
	if bs := got(pollPaths(e, b)["boards"], "2999-01-01T00:00:00Z", 100); len(bs) != 0 {
		t.Errorf("boards no futuro: %v", bs)
	}
	if bs := got(pollPaths(e, b)["boards"], "2000-01-01T00:00:00Z", 100); len(bs) < 1 {
		t.Errorf("boards em polling: %v", bs)
	}
	e.call("rw", "GET", pollPaths(e, b)["cards"]+"?updated_since=ontem", nil).problem(t, 400, "validation-error")
}

// TestPollingTombstones: include_deleted devolve tombstones mínimos no fluxo (updated_at = instante da exclusão).
func TestPollingTombstones(t *testing.T) {
	e := newEnv(t)
	b := e.board("poll-del")
	col := e.col(b, "C", "todo")
	lab := e.mk("rw", B+"/boards/"+b+"/labels", map[string]any{"name": "gone", "color": "red"}).str("id")
	cd := e.card(b, col, "vai-embora")
	keep := e.card(b, col, "fica")
	col2 := e.col(b, "C2", "done")
	time.Sleep(5 * time.Millisecond)
	e.del("rw", B+"/cards/"+cd).must(t, 204)
	e.call("rw", "DELETE", B+"/labels/"+lab, nil, "If-Match", `"1"`).must(t, 204)
	e.del("rw", B+"/columns/"+col2).must(t, 204)
	for kind, path := range pollPaths(e, b) {
		if kind == "boards" {
			continue
		}
		plain := e.call("rw", "GET", path, nil).must(t, 200).items()
		for _, it := range plain {
			if it["deleted_at"] != nil {
				t.Errorf("%s: tombstone sem include_deleted: %v", kind, it)
			}
		}
		inc := e.call("rw", "GET", path+"?include_deleted=true&updated_since=2000-01-01T00:00:00Z&limit=100", nil).must(t, 200).items()
		var tomb map[string]any
		for _, it := range inc {
			if it["deleted_at"] != nil {
				tomb = it
			}
		}
		if tomb == nil {
			t.Errorf("%s: sem tombstone em include_deleted: %v", kind, inc)
			continue
		}
		if len(tomb) != 4 || tomb["resource"] == nil || tomb["version"] == nil || tomb["id"] == nil {
			t.Errorf("%s: tombstone deve ser {id,resource,version,deleted_at}: %v", kind, tomb)
		}
		for i := 1; i < len(inc); i++ {
			if updatedKey(inc[i-1]) > updatedKey(inc[i]) {
				t.Errorf("%s: ordem (updated_at,id) violada com tombstones", kind)
			}
		}
	}
	// board excluído aparece em include_deleted da listagem de boards
	e.del("rw", B+"/boards/"+b).must(t, 204)
	found := false
	for _, it := range e.call("rw", "GET", pollPaths(e, b)["boards"]+"?include_deleted=true&updated_since=2000-01-01T00:00:00Z&limit=200", nil).must(t, 200).items() {
		if it["id"] == b && it["deleted_at"] != nil && it["resource"] == "board" {
			found = true
		}
	}
	if !found {
		t.Errorf("board tombstone ausente em include_deleted")
	}
	_ = keep
}

// updatedKey devolve o instante usado na ordenação do polling (deleted_at do tombstone ou updated_at).
func updatedKey(it map[string]any) string {
	if d, ok := it["deleted_at"].(string); ok {
		return d
	}
	s, _ := it["updated_at"].(string)
	return s
}

// TestPollingCapabilities: sem polling updated_since => 501; include_deleted exige sync OU polling.
func TestPollingCapabilities(t *testing.T) {
	cases := []struct {
		name           string
		sync, polling  bool
		sinceOK, incOK bool
	}{
		{"nenhuma", false, false, false, false}, {"só sync", true, false, false, true},
		{"só polling", false, true, true, true}, {"ambas", true, true, true, true},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, func(cf *appConfig) { cf.Caps.Sync, cf.Caps.Polling = c.sync, c.polling })
			b := e.board("caps")
			col := e.col(b, "C", "todo")
			e.card(b, col, "x")
			for kind, path := range pollPaths(e, b) {
				since := e.call("rw", "GET", path+"?updated_since=2000-01-01T00:00:00Z", nil)
				inc := e.call("rw", "GET", path+"?include_deleted=true", nil)
				if c.sinceOK {
					since.must(t, 200)
				} else {
					since.problem(t, 501, "capability-unsupported")
				}
				if c.incOK {
					inc.must(t, 200)
				} else {
					inc.problem(t, 501, "capability-unsupported")
				}
				_ = kind
			}
			e.call("ro", "GET", pollPaths(e, b)["cards"]+"?updated_since=2000-01-01T00:00:00Z", nil)
			e.call("", "GET", pollPaths(e, b)["cards"]+"?updated_since=2000-01-01T00:00:00Z", nil).problem(t, 401, "unauthenticated")
		})
	}
}
