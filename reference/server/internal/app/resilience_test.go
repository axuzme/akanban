package app_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/axuzme/akanban/reference/server/internal/app"
	"github.com/jackc/pgx/v5/pgxpool"
)

// eventIDs devolve os event ids distintos recebidos (e o total de chamadas).
func eventIDs(r *receiver) (map[string]int, int) {
	m := map[string]int{}
	hs := r.got()
	for _, h := range hs {
		m[h.H.Get("Akanban-Event-Id")]++
	}
	return m, len(hs)
}

// quiet é um logger descartável.
func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// TestResiliencia1_BootSemDependencias: sem Postgres o serviço sobe (healthz 200, readyz 503, API 503) e
// fica pronto sozinho quando o banco aparece — sem crash e sem reiniciar.
func TestResiliencia1_BootSemDependencias(t *testing.T) {
	admin := adminURL(t)
	pool, err := pgxpool.New(context.Background(), admin)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	name := "akt_boot_" + strings.ReplaceAll(time.Now().Format("150405.000"), ".", "")
	u, _ := url.Parse(admin)
	u.Path = "/" + name
	cfg := app.DefaultConfig()
	cfg.DatabaseURL, cfg.JWTSecret, cfg.Seed, cfg.AutoMigrate = u.String(), testSecret, true, true
	srv := app.New(cfg, quiet())
	ts := httptest.NewServer(srv)
	defer ts.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { srv.Run(ctx); close(done) }()
	get := func(p string) int {
		r, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Body.Close()
		return r.StatusCode
	}
	time.Sleep(300 * time.Millisecond)
	if get("/healthz") != 200 || get("/readyz") != 503 || get("/akanban/v1/workspaces") != 503 {
		t.Fatalf("sem banco: healthz=%d readyz=%d api=%d", get("/healthz"), get("/readyz"), get("/akanban/v1/workspaces"))
	}
	if _, err := pool.Exec(context.Background(), "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)") }()
	eventually(t, 15*time.Second, "readyz 200 após o banco surgir", func() bool { return get("/readyz") == 200 })
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run não encerrou no cancelamento")
	}
	srv.Close()
}

// TestResiliencia2_DependenciaFora: destino recusa conexão / dá 5xx -> a entrega fica na fila durável
// (retrying, com próxima tentativa), a escrita da API segue 201 e o serviço continua saudável.
func TestResiliencia2_DependenciaFora(t *testing.T) {
	e := newEnv(t)
	e.startWorker()
	dead := httptest.NewServer(http.NotFoundHandler())
	target := dead.URL
	dead.Close() // conexão recusada
	id, _ := e.sub(target, map[string]any{"event_types": []any{"akanban.v1.board.created"}})
	e.board("fila-recusada")
	r500 := newReceiver(t, func(int) int { return 500 })
	id2, _ := e.sub(r500.URL, map[string]any{"event_types": []any{"akanban.v1.board.created"}})
	e.board("fila-5xx")
	for _, sid := range []string{id, id2} {
		eventually(t, 5*time.Second, "delivery retrying", func() bool {
			d := e.call("rw", "GET", B+"/webhook-subscriptions/"+sid+"/deliveries", nil).items()
			return len(d) >= 1 && d[0]["state"] == "retrying" && d[0]["next_attempt_at"] != nil && d[0]["last_error"] != nil
		})
	}
	if e.call("", "GET", "/readyz", nil).Status != 200 || e.call("rw", "GET", B+"/workspaces", nil).Status != 200 {
		t.Error("serviço deveria seguir saudável")
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM deliveries WHERE state IN ('pending','retrying')`).Scan(&n); err != nil || n < 2 {
		t.Errorf("fila durável vazia: %d %v", n, err)
	}
}

// TestResiliencia3_ReinicioComFilaCheia: 15 eventos enfileirados sem worker; um servidor NOVO (reinício)
// drena tudo: cada evento exatamente uma vez, sem perda nem duplicata.
func TestResiliencia3_ReinicioComFilaCheia(t *testing.T) {
	e := newEnv(t)
	rc := newReceiver(t, ok200)
	e.sub(rc.URL, map[string]any{"event_types": []any{"akanban.v1.board.created"}})
	for i := 0; i < 15; i++ {
		e.board("fila")
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM deliveries WHERE state='pending'`).Scan(&n)
	if n != 15 {
		t.Fatalf("pendentes = %d, quer 15", n)
	}
	srv2 := app.New(e.cfg, quiet()) // "reinício": processo novo sobre o mesmo banco
	srv2.SetPool(e.pool)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv2.RunWorker(ctx)
	eventually(t, 10*time.Second, "15 entregas", func() bool { _, c := eventIDs(rc); return c >= 15 })
	time.Sleep(300 * time.Millisecond)
	ids, total := eventIDs(rc)
	if len(ids) != 15 || total != 15 {
		t.Errorf("distintos=%d chamadas=%d (quer 15/15)", len(ids), total)
	}
}

// TestResiliencia4_ReentregaIdempotente: reentrega após falha mantém o MESMO event id (dedupe por id no
// consumidor) e a API repete a resposta pela Idempotency-Key sem duplicar o recurso.
func TestResiliencia4_ReentregaIdempotente(t *testing.T) {
	e := newEnv(t, func(c *app.Config) { c.BackoffScale = 0.001 })
	e.startWorker()
	rc := newReceiver(t, func(n int) int {
		if n == 1 {
			return 503
		}
		return 200
	})
	e.sub(rc.URL, map[string]any{"event_types": []any{"akanban.v1.board.created"}})
	e.board("reentrega")
	eventually(t, 5*time.Second, "2 chamadas", func() bool { _, c := eventIDs(rc); return c >= 2 })
	ids, _ := eventIDs(rc)
	if len(ids) != 1 {
		t.Errorf("reentrega mudou o event id: %v", ids)
	}
	p := B + "/workspaces/" + e.seed.WorkspaceA + "/boards"
	a := e.call("rw", "POST", p, map[string]any{"name": "dup"}, "Idempotency-Key", "re-1").must(t, 201)
	b := e.call("rw", "POST", p, map[string]any{"name": "dup"}, "Idempotency-Key", "re-1").must(t, 201)
	if a.str("id") != b.str("id") {
		t.Error("reentrega criou outro recurso")
	}
}

// TestResiliencia5_VenenoVaiParaDLQ: mensagem que nunca é aceita vai a DLQ após 12 tentativas SEM travar as demais.
func TestResiliencia5_VenenoVaiParaDLQ(t *testing.T) {
	e := newEnv(t, func(c *app.Config) { c.BackoffScale = 0.0001 })
	e.startWorker()
	var mu sync.Mutex
	poison := ""
	good := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var ev struct {
			Data struct{ Snapshot struct{ Name string } }
		}
		_ = json.Unmarshal(b, &ev)
		mu.Lock()
		defer mu.Unlock()
		if ev.Data.Snapshot.Name == "veneno" || strings.Contains(string(b), `"veneno"`) {
			poison = r.Header.Get("Akanban-Event-Id")
			w.WriteHeader(400)
			return
		}
		good++
		w.WriteHeader(200)
	}))
	defer srv.Close()
	id, _ := e.sub(srv.URL, map[string]any{"event_types": []any{"akanban.v1.board.created"}})
	e.board("veneno")
	for i := 0; i < 3; i++ {
		e.board("saudavel")
	}
	eventually(t, 15*time.Second, "veneno em DLQ e saudáveis entregues", func() bool {
		mu.Lock()
		g := good
		mu.Unlock()
		d := e.call("rw", "GET", B+"/webhook-subscriptions/"+id+"/deliveries?state=dead", nil).items()
		return g == 3 && len(d) == 1 && d[0]["attempt"] == float64(12)
	})
	mu.Lock()
	defer mu.Unlock()
	if poison == "" {
		t.Error("veneno nunca chegou")
	}
}

// TestResiliencia6_ShutdownGraciosoNaoPerdeEmVoo: cancelar o worker durante o envio NÃO perde a entrega em voo.
func TestResiliencia6_ShutdownGraciosoNaoPerdeEmVoo(t *testing.T) {
	e := newEnv(t)
	inflight := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inflight <- struct{}{}
		time.Sleep(500 * time.Millisecond)
		w.WriteHeader(200)
	}))
	defer srv.Close()
	id, _ := e.sub(srv.URL, map[string]any{"event_types": []any{"akanban.v1.board.created"}})
	e.board("shutdown")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.srv.RunWorker(ctx); close(done) }()
	select {
	case <-inflight:
	case <-time.After(5 * time.Second):
		t.Fatal("entrega não começou")
	}
	cancel() // SIGTERM com a entrega em voo
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("worker não drenou o em voo")
	}
	d := e.call("rw", "GET", B+"/webhook-subscriptions/"+id+"/deliveries", nil).items()
	if len(d) != 1 || d[0]["state"] != "delivered" {
		t.Errorf("entrega em voo perdida: %v", d)
	}
}

// TestResiliencia7_CrashEntrePersistirEConfirmar: (a) API cai depois do commit e antes da resposta -> a
// mesma Idempotency-Key devolve o recurso persistido (sem duplicar); (b) worker cai após reivindicar -> o
// item volta quando o lease vence, com o MESMO event id.
func TestResiliencia7_CrashEntrePersistirEConfirmar(t *testing.T) {
	e := newEnv(t)
	p := B + "/workspaces/" + e.seed.WorkspaceA + "/boards"
	crashed := false
	e.srv.SetAfterCommitHook(func() {
		if !crashed {
			crashed = true
			panic(http.ErrAbortHandler) // processo "morre" antes de responder
		}
	})
	rq, _ := http.NewRequest("POST", e.ts.URL+p, strings.NewReader(`{"name":"crash"}`))
	rq.Header.Set("Authorization", "Bearer "+e.tok("rw"))
	rq.Header.Set("Content-Type", "application/json")
	rq.Header.Set("Idempotency-Key", "crash-1")
	if r, err := http.DefaultClient.Do(rq); err == nil {
		_ = r.Body.Close()
		if r.StatusCode == 201 && r.Header.Get("Idempotent-Replayed") != "true" {
			t.Fatal("o crash simulado deveria impedir a resposta original (o transporte Go reenvia POST com Idempotency-Key: só replay é aceitável)")
		}
	}
	e.srv.SetAfterCommitHook(nil)
	if !crashed {
		t.Fatal("gancho de crash não disparou")
	}
	r := e.call("rw", "POST", p, map[string]any{"name": "crash"}, "Idempotency-Key", "crash-1").must(t, 201)
	if r.H.Get("Idempotent-Replayed") != "true" {
		t.Error("deveria ser replay do que foi persistido")
	}
	n := 0
	for _, it := range e.call("rw", "GET", p, nil).items() {
		if it["name"] == "crash" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("boards 'crash' = %d, quer 1", n)
	}
	// (b) worker: reivindica (lease) e "morre" sem concluir
	rc := newReceiver(t, ok200)
	e.sub(rc.URL, map[string]any{"event_types": []any{"akanban.v1.board.created"}})
	e.board("lease")
	if _, err := e.pool.Exec(context.Background(), `UPDATE deliveries SET next_attempt_at = now() + interval '60 seconds' WHERE state='pending'`); err != nil {
		t.Fatal(err) // estado pós-claim sem conclusão
	}
	e.startWorker()
	time.Sleep(400 * time.Millisecond)
	if _, c := eventIDs(rc); c != 0 {
		t.Fatalf("lease vigente não pode reentregar (%d)", c)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE deliveries SET next_attempt_at = now() - interval '1 second' WHERE state='pending'`); err != nil {
		t.Fatal(err)
	}
	eventually(t, 5*time.Second, "reentrega pós-lease", func() bool { _, c := eventIDs(rc); return c == 1 })
}
