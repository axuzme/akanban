package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/axuzme/akanban/reference/server/internal/app"
	"github.com/axuzme/akanban/reference/server/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

const testSecret = "test-secret-test-secret-test-secret-0123456789"

// adminURL devolve a URL do Postgres descartável; sem ela os testes de integração FALHAM (não pulam).
func adminURL(t testing.TB) string {
	t.Helper()
	u := os.Getenv("AKANBAN_TEST_DATABASE_URL")
	if u == "" {
		t.Fatal("AKANBAN_TEST_DATABASE_URL não definida: suba um postgres:17-alpine descartável (ver README) — integração não pode pular calada")
	}
	return u
}

// newDB cria um banco isolado para o teste e devolve sua URL (apagado ao final).
func newDB(t testing.TB) string {
	t.Helper()
	admin := adminURL(t)
	ctx := context.Background()
	p, err := pgxpool.New(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("akt_%d_%d", time.Now().UnixNano(), os.Getpid())
	if _, err := p.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(admin)
	u.Path = "/" + name
	t.Cleanup(func() {
		_, _ = p.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		p.Close()
	})
	return u.String()
}

// env é um servidor akanban completo (HTTP + Postgres + seed) para testes.
type env struct {
	t      testing.TB
	srv    *app.Server
	ts     *httptest.Server
	pool   *pgxpool.Pool
	seed   *app.SeedResult
	cfg    app.Config
	tokens map[string]string
	mu     sync.Mutex
	cancel context.CancelFunc
}

type envOpt func(*app.Config)

// newEnv sobe o servidor com banco novo, migrations e seed. O worker NÃO inicia (use startWorker).
func newEnv(t testing.TB, opts ...envOpt) *env {
	t.Helper()
	dburl := newDB(t)
	ts := httptest.NewUnstartedServer(nil)
	cfg := app.DefaultConfig()
	cfg.DatabaseURL, cfg.JWTSecret, cfg.RatePerMin = dburl, testSecret, 1000000
	cfg.BaseURL = "http://" + ts.Listener.Addr().String()
	cfg.BackoffScale, cfg.WorkerPoll, cfg.AllowInsecureTargets = 0.01, 20*time.Millisecond, true
	for _, o := range opts {
		o(&cfg)
	}
	srv := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ts.Config.Handler = srv
	ts.Start()
	pool, err := pgxpool.New(context.Background(), dburl)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate.Up(context.Background(), pool); err != nil {
		t.Fatal(err)
	}
	if err := srv.SeedDev(context.Background(), pool); err != nil {
		t.Fatal(err)
	}
	srv.SetPool(pool)
	e := &env{t: t, srv: srv, ts: ts, pool: pool, seed: srv.Seed(), cfg: cfg, tokens: map[string]string{}}
	t.Cleanup(func() { e.stop() })
	return e
}

// stop encerra worker, HTTP e pool.
func (e *env) stop() {
	if e.cancel != nil {
		e.cancel()
	}
	e.ts.Close()
	e.pool.Close()
}

// startWorker inicia o worker de webhook (para no cleanup).
func (e *env) startWorker() {
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	go e.srv.RunWorker(ctx)
}

// tok devolve (e cacheia) o access token do cliente semeado.
func (e *env) tok(name string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if v, ok := e.tokens[name]; ok {
		return v
	}
	c := e.seed.Clients[name]
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {c.ID}, "client_secret": {c.Secret}}
	r, err := http.Post(e.ts.URL+"/oauth/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		e.t.Fatal(err)
	}
	defer r.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(r.Body).Decode(&out)
	tk, _ := out["access_token"].(string)
	if tk == "" {
		e.t.Fatalf("sem token para %s: %v", name, out)
	}
	e.tokens[name] = tk
	return tk
}

// res é uma resposta HTTP decodificada.
type res struct {
	Status int
	H      http.Header
	Raw    []byte
	J      map[string]any
}

// call executa uma requisição; body pode ser string, []byte ou any (JSON). hdr = pares k,v.
func (e *env) call(client, method, path string, body any, hdr ...string) *res {
	e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		bs, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(bs)
	}
	rq, err := http.NewRequest(method, e.ts.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if client != "" {
		rq.Header.Set("Authorization", "Bearer "+e.tok(client))
	}
	if body != nil && method != "GET" {
		rq.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		if hdr[i+1] == "" {
			rq.Header.Del(hdr[i])
		} else {
			rq.Header.Set(hdr[i], hdr[i+1])
		}
	}
	rp, err := http.DefaultClient.Do(rq)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rp.Body.Close()
	raw, _ := io.ReadAll(rp.Body)
	out := &res{Status: rp.StatusCode, H: rp.Header, Raw: raw}
	_ = json.Unmarshal(raw, &out.J)
	return out
}

// str lê um campo string do JSON de topo.
func (r *res) str(k string) string { s, _ := r.J[k].(string); return s }

// etag devolve o ETag da resposta.
func (r *res) etag() string { return r.H.Get("ETag") }

// must exige o status esperado.
func (r *res) must(t testing.TB, want int) *res {
	t.Helper()
	if r.Status != want {
		t.Fatalf("status %d, quer %d; corpo: %s", r.Status, want, r.Raw)
	}
	return r
}

// problem exige application/problem+json com o slug e status.
func (r *res) problem(t testing.TB, status int, slug string) *res {
	t.Helper()
	if r.Status != status {
		t.Fatalf("status %d, quer %d; corpo: %s", r.Status, status, r.Raw)
	}
	if ct := r.H.Get("Content-Type"); !strings.HasPrefix(ct, "application/problem+json") {
		t.Fatalf("content-type %q; corpo: %s", ct, r.Raw)
	}
	if r.J["code"] != slug || r.J["type"] != "urn:akanban:problem:"+slug || r.J["trace_id"] == nil || r.J["instance"] == nil {
		t.Fatalf("problem inesperado (quer %s): %s", slug, r.Raw)
	}
	return r
}

// item devolve items[i] como mapa.
func (r *res) items() []map[string]any {
	var out []map[string]any
	l, _ := r.J["items"].([]any)
	for _, x := range l {
		out = append(out, x.(map[string]any))
	}
	return out
}

// mk cria um recurso (201) e devolve o JSON.
func (e *env) mk(client, path string, body any) *res {
	e.t.Helper()
	return e.call(client, "POST", path, body).must(e.t, 201)
}

// patch faz PATCH com If-Match do ETag atual do recurso.
func (e *env) patch(client, path string, body any) *res {
	e.t.Helper()
	g := e.call(client, "GET", path, nil).must(e.t, 200)
	return e.call(client, "PATCH", path, body, "If-Match", g.etag())
}

// del faz DELETE com If-Match atual.
func (e *env) del(client, path string) *res {
	e.t.Helper()
	g := e.call(client, "GET", path, nil).must(e.t, 200)
	return e.call(client, "DELETE", path, nil, "If-Match", g.etag())
}

// board cria um board novo (rw) e devolve seu id; col cria coluna.
func (e *env) board(name string) string {
	return e.mk("rw", "/akanban/v1/workspaces/"+e.seed.WorkspaceA+"/boards", map[string]any{"name": name}).str("id")
}

func (e *env) col(board, name, cat string) string {
	return e.mk("rw", "/akanban/v1/boards/"+board+"/columns", map[string]any{"name": name, "category": cat}).str("id")
}

func (e *env) card(board, col, title string) string {
	b := map[string]any{"title": title}
	if col != "" {
		b["column_id"] = col
	}
	return e.mk("rw", "/akanban/v1/boards/"+board+"/cards", b).str("id")
}

// eventually repete f até true ou timeout.
func eventually(t testing.TB, d time.Duration, msg string, f func() bool) {
	t.Helper()
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if f() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout: %s", msg)
}
