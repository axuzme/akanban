package app_test

import (
	"fmt"
	"strings"
	"testing"
)

const B = "/akanban/v1"

// TestDiscoveryCoerencia: nível 3 com TODAS as capabilities e limites coerentes (brief).
func TestDiscoveryCoerencia(t *testing.T) {
	e := newEnv(t)
	d := e.call("", "GET", "/.well-known/akanban", nil).must(t, 200)
	caps, _ := d.J["capabilities"].(map[string]any)
	for _, k := range []string{"write", "columns", "columns_mutable", "checklists", "labels", "assignees", "principals", "dates",
		"priority", "dependencies", "attachments", "comments", "subcards", "webhooks", "sync", "idempotency", "etag",
		"external_refs", "workspaces_write"} {
		if caps[k] != true {
			t.Errorf("capability %s não declarada", k)
		}
	}
	cf, _ := caps["custom_fields"].(map[string]any)
	if caps["rank"] != "fractional-index" || len(cf["types"].([]any)) != 8 {
		t.Errorf("rank/custom_fields: %v %v", caps["rank"], cf)
	}
	lim, _ := d.J["limits"].(map[string]any)
	if lim["page_max"] != float64(200) || lim["tombstone_retention_days"].(float64) < 7 || lim["max_body_bytes"] != float64(1048576) {
		t.Errorf("limits: %v", lim)
	}
	if d.J["base_path"] != "/akanban/v1" || !strings.HasSuffix(d.str("token_endpoint"), "/oauth/token") {
		t.Errorf("base: %s", d.Raw)
	}
}

// TestOAuth: credenciais inválidas, grant e escopo errados, e emissão válida.
func TestOAuth(t *testing.T) {
	e := newEnv(t)
	c := e.seed.Clients["rw"]
	post := func(body string) *res {
		return e.call("", "POST", "/oauth/token", body, "Content-Type", "application/x-www-form-urlencoded")
	}
	post("grant_type=client_credentials&client_id="+c.ID+"&client_secret=errado").problem(t, 401, "unauthenticated")
	if r := post("grant_type=password&client_id=x"); r.Status != 400 || r.J["error"] != "unsupported_grant_type" {
		t.Errorf("grant: %s", r.Raw)
	}
	if r := post("grant_type=client_credentials&client_id=" + e.seed.Clients["ro"].ID + "&client_secret=" + e.seed.Clients["ro"].Secret + "&scope=board:write"); r.Status != 400 || r.J["error"] != "invalid_scope" {
		t.Errorf("scope: %s", r.Raw)
	}
	r := post("grant_type=client_credentials&client_id="+c.ID+"&client_secret="+c.Secret+"&scope=board:read").must(t, 200)
	if r.J["token_type"] != "Bearer" || r.J["scope"] != "board:read" || r.H.Get("Cache-Control") != "no-store" {
		t.Errorf("token: %s", r.Raw)
	}
	e.call("", "POST", "/oauth/token", `{"a":1}`).problem(t, 415, "unsupported-media-type")
}

// TestCRUDCompleto percorre todos os recursos criando, lendo, editando e listando.
func TestCRUDCompleto(t *testing.T) {
	e := newEnv(t)
	b := e.board("CRUD")
	todo, done := e.col(b, "Todo", "todo"), e.col(b, "Done", "done")
	lab := e.mk("rw", B+"/boards/"+b+"/labels", map[string]any{"name": "Bug", "color": "red"}).str("id")
	ana := "prn-ana-tnt-a"
	cf := e.mk("rw", B+"/boards/"+b+"/custom-fields", map[string]any{"name": "Pts", "type": "number"}).str("id")
	c := e.mk("rw", B+"/boards/"+b+"/cards", map[string]any{"title": "Card", "column_id": todo, "description": "# oi", "priority": "high",
		"start_at": "2026-11-15", "due_at": "2026-11-20", "all_day": true, "assignees": []any{map[string]any{"principal_id": ana}},
		"label_ids": []any{lab}, "custom_fields": map[string]any{cf: 3}, "extensions": map[string]any{"x-teste": 1}})
	if c.J["priority"] != "high" || c.J["completed_at"] != nil || c.J["created_by"] != "prn-client-rw" || c.H.Get("Location") != B+"/cards/"+c.str("id") {
		t.Fatalf("card: %s", c.Raw)
	}
	as := c.J["assignees"].([]any)[0].(map[string]any)
	if as["principal_id"] != ana || as["display_name"] != "Ana Teste" {
		t.Errorf("assignees: %v", as)
	}
	cid := c.str("id")
	cl := e.mk("rw", B+"/cards/"+cid+"/checklists", map[string]any{}).str("id")
	it := e.mk("rw", B+"/checklists/"+cl+"/items", map[string]any{"text": "passo 1", "assignee": ana, "due_at": "2026-11-18"})
	if it.J["done"] != false || it.J["done_at"] != nil {
		t.Errorf("item: %s", it.Raw)
	}
	e.mk("rw", B+"/cards/"+cid+"/comments", map[string]any{"body": "olá"})
	e.mk("rw", B+"/cards/"+cid+"/attachments", map[string]any{"name": "a.pdf", "media_type": "application/pdf", "url": "https://files.example.test/a.pdf", "size_bytes": 10})
	other := e.card(b, done, "Outro")
	e.mk("rw", B+"/cards/"+cid+"/dependencies", map[string]any{"depends_on_card_id": other})
	for _, p := range []string{"/boards/" + b + "/columns", "/boards/" + b + "/cards", "/boards/" + b + "/labels", "/boards/" + b + "/custom-fields",
		"/cards/" + cid + "/checklists", "/checklists/" + cl + "/items", "/cards/" + cid + "/comments", "/cards/" + cid + "/attachments",
		"/cards/" + cid + "/dependencies", "/workspaces/" + e.seed.WorkspaceA + "/boards", "/workspaces/" + e.seed.WorkspaceA + "/principals", "/workspaces"} {
		r := e.call("ro", "GET", B+p, nil).must(t, 200)
		if len(r.items()) == 0 || r.J["has_more"] != false || r.J["next_cursor"] != nil || r.H.Get("X-Page-Limit") != "50" {
			t.Errorf("lista %s: %s", p, r.Raw)
		}
	}
	p := e.patch("rw", B+"/cards/"+cid, map[string]any{"title": "Novo", "priority": "urgent"}).must(t, 200)
	if p.J["version"] != float64(2) || p.etag() != `"2"` || p.J["title"] != "Novo" {
		t.Errorf("patch: %s", p.Raw)
	}
	comm := e.call("rw", "GET", B+"/cards/"+cid+"/comments", nil).items()[0]["id"].(string)
	pc := e.call("rw", "PATCH", B+"/comments/"+comm, map[string]any{"body": "editado"}, "If-Match", `"1"`).must(t, 200)
	if pc.J["edited_at"] == nil {
		t.Errorf("edited_at: %s", pc.Raw)
	}
}

// TestETag: 428, 412 com current+ETag, 200, no-op sem version++, 304.
func TestETag(t *testing.T) {
	e := newEnv(t)
	b := e.board("etag")
	c := e.card(b, e.col(b, "T", "todo"), "x")
	e.call("rw", "PATCH", B+"/cards/"+c, map[string]any{"title": "y"}).problem(t, 428, "precondition-required")
	e.call("rw", "DELETE", B+"/cards/"+c, nil).problem(t, 428, "precondition-required")
	r := e.call("rw", "PATCH", B+"/cards/"+c, map[string]any{"title": "y"}, "If-Match", `"7"`).problem(t, 412, "version-conflict")
	cur, _ := r.J["current"].(map[string]any)
	if r.etag() != `"1"` || cur["id"] != c || cur["title"] != "x" {
		t.Errorf("412: %s etag=%s", r.Raw, r.etag())
	}
	ok := e.call("rw", "PATCH", B+"/cards/"+c, map[string]any{"title": "y"}, "If-Match", `"1"`, "Content-Type", "application/merge-patch+json").must(t, 200)
	if ok.etag() != `"2"` {
		t.Errorf("etag: %s", ok.etag())
	}
	same := e.call("rw", "PATCH", B+"/cards/"+c, map[string]any{"title": "y"}, "If-Match", `"2"`).must(t, 200)
	if same.etag() != `"2"` || same.J["version"] != float64(2) {
		t.Errorf("no-op deveria manter version: %s", same.Raw)
	}
	e.call("rw", "GET", B+"/cards/"+c, nil, "If-None-Match", `"2"`).must(t, 304)
	h := e.call("rw", "HEAD", B+"/cards/"+c, nil).must(t, 200)
	if len(h.Raw) != 0 || h.etag() != `"2"` {
		t.Errorf("HEAD: %q %s", h.Raw, h.etag())
	}
}

// TestMassAssignment: campos somente leitura/tenant => 422 com pointer, nunca aplicados.
func TestMassAssignment(t *testing.T) {
	e := newEnv(t)
	b := e.board("mass")
	col := e.col(b, "T", "todo")
	c := e.card(b, col, "x")
	bad := map[string]any{"id": "hack", "version": 99, "created_at": "2020-01-01T00:00:00Z", "updated_at": "2020-01-01T00:00:00Z",
		"created_by": "x", "deleted_at": "2020-01-01T00:00:00Z", "completed_at": "2020-01-01T00:00:00Z", "rank": "a", "tenant": "t",
		"tenant_id": "t", "team": "t", "team_id": "t", "workspace_id": "w", "board_id": "b", "implicit": true, "author": "x", "card_id": "c"}
	for _, path := range []string{"/boards/" + b + "/cards", "/boards/" + b + "/columns", "/boards/" + b + "/labels", "/workspaces/" + e.seed.WorkspaceA + "/boards"} {
		body := map[string]any{"title": "t", "name": "n", "category": "todo", "color": "red"}
		for k, v := range bad {
			body[k] = v
		}
		r := e.call("rw", "POST", B+path, body).problem(t, 422, "validation-error")
		ptrs := map[string]bool{}
		for _, x := range r.J["errors"].([]any) {
			ptrs[x.(map[string]any)["pointer"].(string)] = true
		}
		for k := range bad {
			if !ptrs["/"+k] {
				t.Errorf("%s: faltou pointer /%s", path, k)
			}
		}
	}
	r := e.call("rw", "PATCH", B+"/cards/"+c, map[string]any{"tenant_id": "x", "rank": "a", "board_id": "z"}, "If-Match", `"1"`).problem(t, 422, "validation-error")
	if len(r.J["errors"].([]any)) != 3 {
		t.Errorf("patch errors: %s", r.Raw)
	}
	g := e.call("rw", "GET", B+"/cards/"+c, nil).must(t, 200)
	if g.J["version"] != float64(1) || g.J["rank"] != "V" {
		t.Errorf("aplicou mass assignment: %s", g.Raw)
	}
	r = e.call("rw", "POST", B+"/boards/"+b+"/cards", map[string]any{"title": ""}).problem(t, 422, "validation-error")
	e.call("rw", "POST", B+"/boards/"+b+"/cards", `{"title":`).problem(t, 400, "validation-error")
	e.call("rw", "POST", B+"/boards/"+b+"/cards", map[string]any{"title": strings.Repeat("x", 501)}).problem(t, 422, "validation-error")
	e.call("rw", "PATCH", B+"/cards/"+c, map[string]any{"title": nil}, "If-Match", `"1"`).problem(t, 422, "validation-error")
}

// TestPaginacao: keyset sem omitir/duplicar, clamp, cursor adulterado/outra rota/outros filtros, inserção concorrente.
func TestPaginacao(t *testing.T) {
	e := newEnv(t)
	b := e.board("pag")
	col := e.col(b, "T", "todo")
	want := map[string]bool{}
	for i := 0; i < 7; i++ {
		want[e.card(b, col, fmt.Sprintf("c%d", i))] = true
	}
	seen := map[string]bool{}
	cursor, pages := "", 0
	for {
		path := B + "/boards/" + b + "/cards?limit=3"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		r := e.call("rw", "GET", path, nil).must(t, 200)
		if r.H.Get("X-Page-Limit") != "3" {
			t.Fatalf("X-Page-Limit %q", r.H.Get("X-Page-Limit"))
		}
		for _, it := range r.items() {
			id := it["id"].(string)
			if seen[id] {
				t.Fatalf("duplicado %s", id)
			}
			seen[id] = true
		}
		pages++
		if pages == 1 { // inserção concorrente DEPOIS da chave: aparece; nenhum presente é omitido
			want[e.card(b, col, "tarde")] = true
		}
		if r.J["has_more"] != true {
			break
		}
		cursor = r.J["next_cursor"].(string)
	}
	for id := range want {
		if !seen[id] {
			t.Errorf("omitido %s", id)
		}
	}
	e.call("rw", "GET", B+"/boards/"+b+"/cards?limit=1000", nil).must(t, 200)
	if r := e.call("rw", "GET", B+"/boards/"+b+"/cards?limit=1000", nil); r.H.Get("X-Page-Limit") != "200" {
		t.Errorf("clamp: %s", r.H.Get("X-Page-Limit"))
	}
	for _, l := range []string{"0", "-1", "abc"} {
		e.call("rw", "GET", B+"/boards/"+b+"/cards?limit="+l, nil).problem(t, 400, "validation-error")
	}
	first := e.call("rw", "GET", B+"/boards/"+b+"/cards?limit=2", nil).must(t, 200)
	cur := first.J["next_cursor"].(string)
	e.call("rw", "GET", B+"/boards/"+b+"/cards?cursor="+cur+"x", nil).problem(t, 400, "invalid-cursor")
	e.call("rw", "GET", B+"/boards/"+b+"/cards?cursor=lixo", nil).problem(t, 400, "invalid-cursor")
	e.call("rw", "GET", B+"/boards/"+b+"/labels?cursor="+cur, nil).problem(t, 400, "invalid-cursor")
	e.call("rw", "GET", B+"/boards/"+b+"/cards?cursor="+cur+"&q=zz", nil).problem(t, 400, "invalid-cursor")
	e.call("rw", "GET", B+"/boards/"+b+"/cards?desconhecido=1", nil).problem(t, 400, "validation-error")
	if _, has := first.J["total"]; has {
		t.Error("total proibido")
	}
}

// TestFiltrosCards: assignee, label, column, parent_card_id=null, q, updated_since.
func TestFiltrosCards(t *testing.T) {
	e := newEnv(t)
	b := e.board("filtros")
	c1, c2 := e.col(b, "A", "todo"), e.col(b, "B", "doing")
	lab := e.mk("rw", B+"/boards/"+b+"/labels", map[string]any{"name": "L", "color": "blue"}).str("id")
	x := e.mk("rw", B+"/boards/"+b+"/cards", map[string]any{"title": "alpha busca", "column_id": c1, "label_ids": []any{lab},
		"assignees": []any{map[string]any{"principal_id": "prn-ana-tnt-a"}}}).str("id")
	y := e.card(b, c2, "beta")
	sub := e.mk("rw", B+"/boards/"+b+"/cards", map[string]any{"title": "filho", "column_id": c1, "parent_card_id": x}).str("id")
	ids := func(q string) []string {
		var out []string
		for _, it := range e.call("rw", "GET", B+"/boards/"+b+"/cards?"+q, nil).must(t, 200).items() {
			out = append(out, it["id"].(string))
		}
		return out
	}
	cases := map[string]int{"column_id=" + c2: 1, "label_id=" + lab: 1, "assignee=prn-ana-tnt-a": 1, "parent_card_id=null": 2,
		"parent_card_id=" + x: 1, "q=ALPHA": 1, "updated_since=2000-01-01T00:00:00Z": 3, "updated_since=2999-01-01T00:00:00Z": 0, "column_id=inexistente": 0}
	for q, n := range cases {
		if got := ids(q); len(got) != n {
			t.Errorf("%s: %d itens, quer %d (%v)", q, len(got), n, got)
		}
	}
	_ = y
	_ = sub
	e.call("rw", "GET", B+"/boards/"+b+"/cards?updated_since=ontem", nil).problem(t, 400, "validation-error")
}
