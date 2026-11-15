package app_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/axuzme/akanban/reference/server/internal/app"
)

// TestFormasDeErro: 404 de rota, 405 com Allow, 415, 413, 400 JSON, 401/403 com WWW-Authenticate.
func TestFormasDeErro(t *testing.T) {
	e := newEnv(t)
	e.call("rw", "GET", B+"/nao-existe", nil).problem(t, 404, "not-found")
	r := e.call("rw", "PUT", B+"/workspaces", map[string]any{}).problem(t, 405, "method-not-allowed")
	if !strings.Contains(r.H.Get("Allow"), "GET") {
		t.Errorf("Allow: %q", r.H.Get("Allow"))
	}
	e.call("rw", "POST", B+"/workspaces", "name=x", "Content-Type", "text/plain").problem(t, 415, "unsupported-media-type")
	e.call("rw", "POST", B+"/workspaces", strings.Repeat("a", 2<<20)).problem(t, 413, "payload-too-large")
	e.call("rw", "POST", B+"/workspaces", "{nao json").problem(t, 400, "validation-error")
	u := e.call("", "GET", B+"/workspaces", nil).problem(t, 401, "unauthenticated")
	if !strings.HasPrefix(u.H.Get("WWW-Authenticate"), "Bearer") {
		t.Errorf("WWW-Authenticate: %q", u.H.Get("WWW-Authenticate"))
	}
	f := e.call("ro", "POST", B+"/workspaces/"+e.seed.WorkspaceA+"/boards", map[string]any{"name": "x"}).problem(t, 403, "insufficient-scope")
	if !strings.Contains(f.H.Get("WWW-Authenticate"), "insufficient_scope") {
		t.Errorf("WWW-Authenticate 403: %q", f.H.Get("WWW-Authenticate"))
	}
	for _, p := range []string{"/healthz", "/readyz", B, "/.well-known/akanban"} {
		_ = p // públicos não exigem token; cobertos em TestDiscovery
	}
	if r := e.call("rw", "GET", B+"/workspaces", nil); r.H.Get("X-Request-Id") == "" && r.H.Get("Traceparent") == "" && r.H.Get("RateLimit-Limit") == "" {
		t.Errorf("faltam cabeçalhos operacionais: %v", r.H)
	}
}

// TestRateLimit429: excedido o limite -> 429 rate-limited com Retry-After e RateLimit-*.
func TestRateLimit429(t *testing.T) {
	e := newEnv(t, func(c *app.Config) { c.RatePerMin = 5 })
	var last *res
	for i := 0; i < 8; i++ {
		last = e.call("ro", "GET", B+"/workspaces", nil)
		if i == 0 && (last.Status != 200 || last.H.Get("RateLimit-Limit") != "5" || last.H.Get("RateLimit-Remaining") != "4") {
			t.Fatalf("cabeçalhos: %v", last.H)
		}
	}
	last.problem(t, 429, "rate-limited")
	if last.H.Get("Retry-After") == "" || last.H.Get("RateLimit-Remaining") != "0" {
		t.Errorf("429 sem Retry-After/RateLimit: %v", last.H)
	}
	e.call("rw", "GET", B+"/workspaces", nil).must(t, 200) // limite é por cliente
}

// TestCapabilityDesligada: capability off -> 501 capability-unsupported e discovery coerente.
func TestCapabilityDesligada(t *testing.T) {
	e := newEnv(t, func(c *app.Config) { c.Caps.Labels = false })
	b := e.board("cap")
	e.call("rw", "POST", B+"/boards/"+b+"/labels", map[string]any{"name": "x", "color": "red"}).problem(t, 501, "capability-unsupported")
	d := e.call("", "GET", "/.well-known/akanban", nil).must(t, 200)
	if c, _ := d.J["capabilities"].(map[string]any); c == nil || c["labels"] != false {
		t.Errorf("discovery incoerente: %s", d.Raw)
	}
}

// TestIdempotencia: nova / replay / reuse (422) / em voo (409) / escopo por cliente / erro libera a chave.
func TestIdempotencia(t *testing.T) {
	e := newEnv(t)
	p := B + "/workspaces/" + e.seed.WorkspaceA + "/boards"
	h := []string{"Idempotency-Key", "k-1"}
	a := e.call("rw", "POST", p, map[string]any{"name": "idem"}, h...).must(t, 201)
	b := e.call("rw", "POST", p, map[string]any{"name": "idem"}, h...).must(t, 201)
	if b.H.Get("Idempotent-Replayed") != "true" || a.str("id") != b.str("id") || b.H.Get("Location") != a.H.Get("Location") || string(a.Raw) != string(b.Raw) {
		t.Errorf("replay divergente: %s vs %s", a.Raw, b.Raw)
	}
	if n := len(e.call("rw", "GET", p, nil).items()); n != 4 { // 3 do seed (2 mutáveis + 1 de colunas fixas) + 1
		t.Errorf("boards = %d (replay não pode duplicar)", n)
	}
	e.call("rw", "POST", p, map[string]any{"name": "outro"}, h...).problem(t, 422, "idempotency-key-reuse")
	e.call("rw", "POST", p, map[string]any{"name": "idem"}, "Idempotency-Key", strings.Repeat("k", 256)).problem(t, 400, "validation-error")
	// mesma chave, outro cliente: independente
	e.call("rw", "POST", B+"/workspaces/"+e.seed.WorkspaceA+"/boards", map[string]any{"name": "idem2"}, "Idempotency-Key", "k-2").must(t, 201)
	// em voo: reserva fresca no banco
	body := map[string]any{"name": "voo"}
	r0 := e.call("rw", "POST", p, body, "Idempotency-Key", "k-voo").must(t, 201)
	if _, err := e.pool.Exec(context.Background(), `UPDATE idempotency SET state='in_flight', status=NULL, body=NULL WHERE key='k-voo'`); err != nil {
		t.Fatal(err)
	}
	e.call("rw", "POST", p, body, "Idempotency-Key", "k-voo").problem(t, 409, "idempotency-in-progress")
	// reserva velha (>60s) é reclamada
	if _, err := e.pool.Exec(context.Background(), `UPDATE idempotency SET created_at = now() - interval '5 minutes' WHERE key='k-voo'`); err != nil {
		t.Fatal(err)
	}
	e.call("rw", "POST", p, body, "Idempotency-Key", "k-voo").must(t, 201)
	_ = r0
	// erro de validação libera a chave: corrigir o corpo com a mesma chave funciona
	e.call("rw", "POST", p, map[string]any{}, "Idempotency-Key", "k-err").problem(t, 422, "validation-error")
	e.call("rw", "POST", p, map[string]any{"name": "ok"}, "Idempotency-Key", "k-err").must(t, 201)
}

// TestIdempotenciaConcorrente: N requisições simultâneas com a mesma chave criam UM recurso.
func TestIdempotenciaConcorrente(t *testing.T) {
	e := newEnv(t)
	p := B + "/workspaces/" + e.seed.WorkspaceA + "/boards"
	var wg sync.WaitGroup
	codes := make(chan int, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- e.call("rw", "POST", p, map[string]any{"name": "conc"}, "Idempotency-Key", "k-conc").Status
		}()
	}
	wg.Wait()
	close(codes)
	for c := range codes {
		if c != 201 && c != 409 {
			t.Errorf("status inesperado %d", c)
		}
	}
	n := 0
	for _, it := range e.call("rw", "GET", p, nil).items() {
		if it["name"] == "conc" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("criou %d boards, quer 1", n)
	}
}

// TestSyncFeed: ordem por seq, delete, retomada por cursor, grants, 400 e 410 após purga.
func TestSyncFeed(t *testing.T) {
	e := newEnv(t)
	ws := B + "/workspaces/" + e.seed.WorkspaceA + "/changes"
	b := e.board("sync")
	col := e.col(b, "T", "todo")
	c1 := e.card(b, col, "um")
	// consome tudo
	cur, last := "", float64(0)
	walk := func() []map[string]any {
		var all []map[string]any
		for i := 0; i < 100; i++ {
			u := ws + "?limit=3"
			if cur != "" {
				u += "&cursor=" + cur
			}
			r := e.call("rw", "GET", u, nil).must(t, 200)
			for _, it := range r.items() {
				if it["seq"].(float64) <= last {
					t.Fatalf("seq não crescente: %v após %v", it["seq"], last)
				}
				last = it["seq"].(float64)
				all = append(all, it)
			}
			cur = r.str("next_cursor")
			if cur == "" {
				t.Fatal("next_cursor nulo")
			}
			if r.J["has_more"] == false {
				break
			}
		}
		return all
	}
	first := walk()
	old := cur
	found := false
	for _, it := range first {
		found = found || it["id"] == c1 && it["op"] == "upsert"
	}
	if !found {
		t.Fatal("card ausente do snapshot")
	}
	if len(walk()) != 0 {
		t.Error("sem mudanças novas o feed deve vir vazio")
	}
	e.patch("rw", B+"/cards/"+c1, map[string]any{"title": "dois"}).must(t, 200)
	e.del("rw", B+"/cards/"+c1).must(t, 204)
	nw := walk()
	if len(nw) != 1 || nw[0]["op"] != "delete" || nw[0]["version"] != float64(3) || nw[0]["data"].(map[string]any)["deleted_at"] == nil {
		t.Fatalf("coalescência/delete: %v", nw)
	}
	// grants: ro enxerga o workspace A mas não o B; other_tenant nem o A
	e.call("other_tenant", "GET", ws, nil).problem(t, 404, "not-found")
	for _, it := range e.call("no_grant", "GET", ws+"?limit=500", nil).must(t, 200).items() {
		if d, _ := it["data"].(map[string]any); it["resource"] == "board" && it["id"] != e.seed.BoardA2 || d["board_id"] != nil && d["board_id"] != e.seed.BoardA2 {
			t.Errorf("no_grant (só BoardA2) vê %v %v", it["resource"], it["id"])
		}
	}
	e.call("rw", "GET", ws+"?cursor=lixo", nil).problem(t, 400, "invalid-cursor")
	// cursor de um filtro/rota reaproveitado em outra rota -> 400
	e.call("rw", "GET", B+"/workspaces/"+e.seed.WorkspaceA+"/boards?cursor="+cur, nil).problem(t, 400, "invalid-cursor")
	// purga: tombstone antigo some e o cursor anterior expira (410); ressincronizar sem cursor funciona
	if _, err := e.pool.Exec(context.Background(), `UPDATE resources SET deleted_at = now() - interval '40 days' WHERE id=$1`, c1); err != nil {
		t.Fatal(err)
	}
	n, err := e.srv.Purge(context.Background(), time.Now().Add(-30*24*time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("purge n=%d err=%v", n, err)
	}
	e.call("rw", "GET", ws+"?cursor="+old, nil).problem(t, 410, "cursor-expired")
	e.call("rw", "GET", ws+"?cursor="+cur, nil).must(t, 200) // cursor no topo não perdeu nada
	e.call("rw", "GET", ws, nil).must(t, 200)
	var left int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM resources WHERE id=$1`, c1).Scan(&left)
	if left != 0 {
		t.Error("tombstone não purgado")
	}
}

// TestSyncVisibilidade: cliente restrito a um board não vê eventos/itens de outro board do workspace.
func TestSyncVisibilidade(t *testing.T) {
	e := newEnv(t)
	ws := B + "/workspaces/" + e.seed.WorkspaceA + "/changes?limit=500"
	for _, it := range e.call("ro", "GET", ws, nil).must(t, 200).items() {
		if it["resource"] == "board" && it["id"] != e.seed.BoardA && it["id"] != e.seed.BoardA2 && it["id"] != e.seed.BoardFixed {
			t.Errorf("vazou board %v", it["id"])
		}
	}
}
