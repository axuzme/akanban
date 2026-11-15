package checks

import (
	"net/http"
	"net/url"
	"sort"
	"time"

	"github.com/axuzme/akanban/conformance/client"
	"github.com/axuzme/akanban/conformance/runner"
)

const epoch = "1970-01-01T00:00:00Z"

// pollRes descreve um recurso listável com updated_since (boards, columns, cards, labels).
type pollRes struct {
	kind, prefix string   // "card", "/cards/"
	need         []string // capabilities extras
	list         func(t *T, board string) string
	mk           func(t *T, board, col string) M
	patch        func(t *T) M
}

// pollResources é o catálogo de §7.13.1.
func pollResources() []pollRes {
	return []pollRes{
		{kind: "card", prefix: "/cards/", list: func(t *T, b string) string { return "/boards/" + b + "/cards" },
			mk:    func(t *T, b, col string) M { return cardIn(t, b, col, "pl"+itoa(next())) },
			patch: func(t *T) M { return M{"title": t.E.Name("pl-novo" + itoa(next()))} }},
		{kind: "column", prefix: "/columns/", need: []string{"columns", "columns_mutable"}, list: func(t *T, b string) string { return "/boards/" + b + "/columns" },
			mk: func(t *T, b, col string) M {
				return create(t, t.E.RW, "/boards/"+b+"/columns", M{"name": t.E.Name("pc" + itoa(next())), "category": "doing"})
			},
			patch: func(t *T) M { return M{"name": t.E.Name("pc-novo" + itoa(next()))} }},
		{kind: "board", prefix: "/boards/", list: func(t *T, b string) string { return "/workspaces/" + t.E.WID + "/boards" },
			mk:    func(t *T, b, col string) M { return mkBoard(t, "pb") },
			patch: func(t *T) M { return M{"description": "akconf-pl" + itoa(next())} }},
		{kind: "label", prefix: "/labels/", need: []string{"labels"}, list: func(t *T, b string) string { return "/boards/" + b + "/labels" },
			mk: func(t *T, b, col string) M {
				return create(t, t.E.RW, "/boards/"+b+"/labels", M{"name": t.E.Name("pl" + itoa(next())), "color": "#00AA00"})
			},
			patch: func(t *T) M { return M{"name": t.E.Name("pl-novo" + itoa(next()))} }},
	}
}

// pt interpreta um timestamp RFC 3339 do servidor.
func pt(t *T, s string) time.Time {
	v, err := time.Parse(time.RFC3339Nano, s)
	t.Require(err == nil, "timestamp %q não é RFC 3339: %v", s, err)
	return v
}

// since formata um instante UTC como RFC 3339 (nanos, sem perder precisão).
func since(v time.Time) string { return v.UTC().Format(time.RFC3339Nano) }

// pollList lista com updated_since (paginado com limit 2 para exercitar o cursor na ordem do polling).
func pollList(t *T, path, us string, extra ...string) []M {
	q := "updated_since=" + url.QueryEscape(us)
	for _, e := range extra {
		q += "&" + e
	}
	sep := "?"
	if containsQ(path) {
		sep = "&"
	}
	return listAll(t, t.E.RW, path+sep+q, 2)
}

// pollSetup cria board com colunas e 3 itens do recurso; devolve (board, col, itens).
func pollSetup(t *T, r pollRes) (string, string, []M) {
	t.Fixture()
	b, cols := freshBoard(t, "pl")
	if r.kind == "column" {
		needMutable(t, getBoard(t, b))
	}
	var items []M
	for i := 0; i < 3; i++ {
		items = append(items, r.mk(t, b, cols[0]))
	}
	return b, cols[0], items
}

// getBoard lê um board.
func getBoard(t *T, id string) M { m, _ := getOK(t, t.E.RW, "/boards/"+id); return m }

// pollStrictChecks: updated_since estrito e ordem (updated_at,id) por recurso.
func pollStrictCheck(n int, r pollRes) runner.Check {
	c := chk("AK-POLL-"+pad3(n), "polling", 2, "§5.11.2, §7.13.1", "polling "+r.kind+": updated_since é ESTRITO (updated_at > valor) e a listagem sai por (updated_at,id) através das páginas", func(t *T) {
		b, _, items := pollSetup(t, r)
		path := r.list(t, b)
		all := pollList(t, path, epoch)
		for _, it := range items {
			t.Expect(has(all, str(it, "id")), "%s %s ausente de updated_since=epoch", r.kind, str(it, "id"))
		}
		assertPollOrder(t, all)
		a := items[0]
		u := pt(t, str(a, "updated_at"))
		for _, it := range pollList(t, path, since(u)) {
			if ua := str(it, "updated_at"); ua != "" {
				t.Expect(pt(t, ua).After(u), "updated_since=%s devolveu %s com updated_at=%s (não estrito)", since(u), str(it, "id"), ua)
			}
		}
		t.Expect(has(pollList(t, path, since(u.Add(-time.Second))), str(a, "id")), "updated_since com 1s de sobreposição perdeu %s", str(a, "id"))
		time.Sleep(1100 * time.Millisecond)
		small := items[0]
		maxOld := u
		for _, it := range items {
			if str(it, "id") < str(small, "id") {
				small = it
			}
			if v := pt(t, str(it, "updated_at")); v.After(maxOld) {
				maxOld = v
			}
		}
		pm, _ := patchOK(t, t.E.RW, r.prefix+str(small, "id"), etagOf(num(small, "version")), r.patch(t))
		t.Require(pt(t, str(pm, "updated_at")).After(maxOld), "updated_at não avançou após PATCH")
		after := pollList(t, path, since(maxOld))
		t.Expect(has(after, str(small, "id")), "item alterado ausente de updated_since=%s", since(maxOld))
		for _, it := range items {
			t.Expect(str(it, "id") == str(small, "id") || !has(after, str(it, "id")), "item %s não alterado reapareceu em updated_since=%s", str(it, "id"), since(maxOld))
		}
		full := pollList(t, path, epoch)
		assertPollOrder(t, full)
		last := ""
		for _, it := range full {
			if has(items, str(it, "id")) {
				last = str(it, "id")
			}
		}
		t.Expect(last == str(small, "id"), "o item alterado por último deve vir por último na ordem (updated_at,id); último=%s esperado=%s", last, str(small, "id"))
	})
	return needs(c, append([]string{"polling", "write"}, r.need...)...)
}

// assertPollOrder verifica (updated_at ASC, id ASC) em itens vivos.
func assertPollOrder(t *T, items []M) {
	live := make([]M, 0, len(items))
	for _, it := range items {
		if str(it, "updated_at") != "" {
			live = append(live, it)
		}
	}
	ok := sort.SliceIsSorted(live, func(i, j int) bool {
		ti, tj := pt(t, str(live[i], "updated_at")), pt(t, str(live[j], "updated_at"))
		if !ti.Equal(tj) {
			return ti.Before(tj)
		}
		return str(live[i], "id") < str(live[j], "id")
	})
	t.Expect(ok, "ordem fora de (updated_at,id): %s", jsonOf(pollKeys(live)))
}

// pollKeys resume (updated_at,id) para diagnóstico.
func pollKeys(items []M) []string {
	var out []string
	for _, it := range items {
		out = append(out, str(it, "updated_at")+"|"+str(it, "id"))
	}
	return out
}

// pollTombstoneCheck: include_deleted devolve tombstones mínimos no fluxo de polling.
func pollTombstoneCheck(n int, r pollRes) runner.Check {
	c := chk("AK-POLL-"+pad3(n), "polling", 2, "§5.11.4, §7.13.3", "polling "+r.kind+": include_deleted=true devolve o tombstone mínimo {id,resource,version,deleted_at}; sem a flag ele some", func(t *T) {
		b, _, items := pollSetup(t, r)
		path := r.list(t, b)
		a, keep := items[0], items[1]
		u := pt(t, str(a, "updated_at")).Add(-time.Second)
		time.Sleep(1100 * time.Millisecond)
		wantStatus(t, del(t, t.E.RW, r.prefix+str(a, "id"), etagOf(num(a, "version"))), 204)
		live := pollList(t, path, since(u))
		t.Expect(!has(live, str(a, "id")) && has(live, str(keep, "id")), "sem include_deleted: tombstone presente=%v, vivo presente=%v", has(live, str(a, "id")), has(live, str(keep, "id")))
		incl := pollList(t, path, since(u), "include_deleted=true")
		var ts M
		for _, it := range incl {
			if str(it, "id") == str(a, "id") {
				ts = it
			}
		}
		t.Require(ts != nil, "include_deleted=true não devolveu o tombstone de %s", str(a, "id"))
		t.Expect(str(ts, "deleted_at") != "" && num(ts, "version") == num(a, "version")+1, "tombstone: %.200s", jsonOf(ts))
		if rs := str(ts, "resource"); rs != "" {
			t.Expect(rs == r.kind, "tombstone.resource=%q, esperado %q", rs, r.kind)
		}
		for _, k := range []string{"title", "name", "description", "color", "body", "custom_fields", "assignees"} {
			t.Expect(ts[k] == nil, "tombstone mantém conteúdo %q", k)
		}
		if r.kind != "label" { // labels não têm GET individual (§5.12)
			problem(t, call(t, t.E.RW, http.MethodGet, r.prefix+str(a, "id"), client.Opts{}), 404, "not-found")
		}
		t.Expect(!has(pollList(t, path, since(time.Now().Add(24*time.Hour)), "include_deleted=true"), str(a, "id")), "tombstone reapareceu com updated_since no futuro")
	})
	return needs(c, append([]string{"polling", "write"}, r.need...)...)
}

// pollingChecks cobre a capability polling (spec §7.13).
func pollingChecks() []runner.Check {
	var out []runner.Check
	rs := pollResources()
	for i, r := range rs {
		out = append(out, pollStrictCheck(i+1, r))
	}
	for i, r := range rs {
		out = append(out, pollTombstoneCheck(len(rs)+i+1, r))
	}
	out = append(out, missing(chk("AK-POLL-009", "polling", 1, "§8.3", "polling não declarado: updated_since → 501 capability-unsupported (e include_deleted, se também não há sync)", func(t *T) {
		t.Fixture()
		problem(t, call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID+"/cards?updated_since="+epoch, client.Opts{}), 501, "capability-unsupported")
		if !t.E.Disc.Has("sync") {
			problem(t, call(t, t.E.RW, http.MethodGet, "/boards/"+t.E.BoardID+"/cards?include_deleted=true", client.Opts{}), 501, "capability-unsupported")
		}
	}), "polling"))
	d := needs(chk("AK-POLL-010", "polling", 2, "§7.13.4", "polling + derived: o updated_at da COLUNA avança quando o move muda a ordem (sem version++), e updated_since de colunas a devolve", func(t *T) {
		t.Fixture()
		b, cols := freshBoard(t, "pl10")
		c := seedCards(t, b, cols[0], 3)
		before, _ := getOK(t, t.E.RW, "/columns/"+cols[0])
		time.Sleep(1100 * time.Millisecond)
		moveCard(t, c[2], M{"before_id": c[0]})
		after, _ := getOK(t, t.E.RW, "/columns/"+cols[0])
		ub, ua := pt(t, str(before, "updated_at")), pt(t, str(after, "updated_at"))
		t.Expect(ua.After(ub), "updated_at da coluna não avançou (%s → %s) após reordenação", ub.Format(time.RFC3339), ua.Format(time.RFC3339))
		t.Expect(num(after, "version") == num(before, "version"), "version da coluna mudou (%v → %v)", before["version"], after["version"])
		t.Expect(has(pollList(t, "/boards/"+b+"/columns", since(ub)), cols[0]), "updated_since=%s de colunas não devolveu a coluna reordenada", since(ub))
	}), "polling", "write", "rank")
	d.Cond = isStability("derived")
	out = append(out, d)
	return out
}
