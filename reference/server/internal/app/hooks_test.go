package app_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/axuzme/akanban/reference/server/internal/app"
)

// hit é uma requisição recebida pelo receptor de teste.
type hit struct {
	H    http.Header
	Body []byte
}

// receiver é um destino de webhook de teste; status(n) decide a resposta da n-ésima chamada.
type receiver struct {
	*httptest.Server
	mu   sync.Mutex
	hits []hit
	code func(n int) int
}

// newReceiver sobe o receptor (127.0.0.1; só alcançável com AllowInsecureTargets).
func newReceiver(t *testing.T, code func(n int) int) *receiver {
	r := &receiver{code: code}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		b, _ := io.ReadAll(q.Body)
		r.mu.Lock()
		r.hits = append(r.hits, hit{q.Header.Clone(), b})
		n := len(r.hits)
		r.mu.Unlock()
		w.WriteHeader(r.code(n))
	}))
	t.Cleanup(r.Close)
	return r
}

// got devolve uma cópia das chamadas recebidas.
func (r *receiver) got() []hit {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]hit(nil), r.hits...)
}

func ok200(int) int { return 200 }

// verifyIndep confere Akanban-Signature recalculando o HMAC-SHA256 sem usar o pacote sig do servidor.
func verifyIndep(t *testing.T, h hit, secret string) bool {
	t.Helper()
	var ts string
	var vs []string
	for _, p := range strings.Split(h.H.Get("Akanban-Signature"), ",") {
		switch {
		case strings.HasPrefix(p, "t="):
			ts = p[2:]
		case strings.HasPrefix(p, "v1="):
			vs = append(vs, p[3:])
		}
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(ts + "."))
	m.Write(h.Body)
	want := hex.EncodeToString(m.Sum(nil))
	for _, v := range vs {
		if hmac.Equal([]byte(v), []byte(want)) {
			return true
		}
	}
	return false
}

// sub cria uma subscription para o receptor e devolve (id, secret).
func (e *env) sub(url string, extra map[string]any) (string, string) {
	body := map[string]any{"url": url, "event_types": []any{"*"}}
	for k, v := range extra {
		body[k] = v
	}
	r := e.mk("rw", B+"/webhook-subscriptions", body)
	return r.str("id"), r.str("secret")
}

// TestWebhookEntrega: assinatura independente, akanbanseq == seq do feed, Akanban-Origin -> akanbanorigin, headers.
func TestWebhookEntrega(t *testing.T) {
	e := newEnv(t)
	e.startWorker()
	rc := newReceiver(t, ok200)
	_, secret := e.sub(rc.URL, nil)
	b := e.board("hook")
	col := e.col(b, "T", "todo")
	card := e.call("rw", "POST", B+"/boards/"+b+"/cards", map[string]any{"title": "x", "column_id": col}, "Akanban-Origin", "cli-a").must(t, 201).str("id")
	var ev map[string]any
	eventually(t, 5*time.Second, "condição", func() bool {
		for _, h := range rc.got() {
			var x map[string]any
			_ = json.Unmarshal(h.Body, &x)
			if x["type"] == "akanban.v1.card.created" && x["subject"] == card {
				ev = x
				if !verifyIndep(t, h, secret) {
					t.Error("assinatura inválida")
				}
				for _, k := range []string{"Akanban-Delivery-Id", "Akanban-Event-Id", "Akanban-Attempt", "Akanban-Signature"} {
					if h.H.Get(k) == "" {
						t.Errorf("header %s ausente", k)
					}
				}
				if h.H.Get("Akanban-Event-Id") != x["id"] || h.H.Get("Akanban-Attempt") != "1" {
					t.Errorf("headers inconsistentes: %v", h.H)
				}
				return true
			}
		}
		return false
	})
	if ev["akanbanorigin"] != "cli-a" || ev["specversion"] != "1.0" {
		t.Errorf("evento: %v", ev)
	}
	feed := e.call("rw", "GET", B+"/workspaces/"+e.seed.WorkspaceA+"/changes?limit=500", nil).must(t, 200).items()
	var seq float64
	for _, it := range feed {
		if it["id"] == card {
			seq = it["seq"].(float64)
			if it["origin"] != "cli-a" {
				t.Errorf("origin no feed: %v", it["origin"])
			}
		}
	}
	if ev["akanbanseq"] != seq || seq == 0 {
		t.Errorf("akanbanseq %v != seq do feed %v", ev["akanbanseq"], seq)
	}
	// Akanban-Origin inválido é tratado como ausente
	c2 := e.call("rw", "POST", B+"/boards/"+b+"/cards", map[string]any{"title": "y", "column_id": col}, "Akanban-Origin", "inválido com espaço!").must(t, 201).str("id")
	for _, it := range e.call("rw", "GET", B+"/workspaces/"+e.seed.WorkspaceA+"/changes?limit=500", nil).items() {
		if it["id"] == c2 && it["origin"] != nil {
			t.Errorf("origin inválido deveria ser null: %v", it["origin"])
		}
	}
}

// TestWebhookRetryMesmoEvento: 500 -> reentrega com MESMO event id, nova assinatura e novo delivery id.
func TestWebhookRetryMesmoEvento(t *testing.T) {
	e := newEnv(t, func(c *app.Config) { c.BackoffScale = 0.001 })
	e.startWorker()
	rc := newReceiver(t, func(n int) int {
		if n <= 2 {
			return 500
		}
		return 200
	})
	id, secret := e.sub(rc.URL, map[string]any{"event_types": []any{"akanban.v1.board.created"}})
	e.board("retry")
	eventually(t, 8*time.Second, "condição", func() bool { return len(rc.got()) >= 3 })
	hs := rc.got()
	seen := map[string]bool{}
	for i, h := range hs[:3] {
		if h.H.Get("Akanban-Event-Id") != hs[0].H.Get("Akanban-Event-Id") || h.H.Get("Akanban-Attempt") != strconv.Itoa(i+1) || seen[h.H.Get("Akanban-Delivery-Id")] {
			t.Errorf("tentativa %d: %v", i+1, h.H)
		}
		seen[h.H.Get("Akanban-Delivery-Id")] = true
		if !verifyIndep(t, h, secret) {
			t.Errorf("assinatura da tentativa %d", i+1)
		}
	}
	eventually(t, 5*time.Second, "condição", func() bool {
		d := e.call("rw", "GET", B+"/webhook-subscriptions/"+id+"/deliveries", nil).items()
		return len(d) == 1 && d[0]["state"] == "delivered" && d[0]["attempt"] == float64(3)
	})
}

// TestWebhookDLQRedeliver: sempre 500 -> dead após 12 tentativas; redeliver reenvia o MESMO evento.
func TestWebhookDLQRedeliver(t *testing.T) {
	e := newEnv(t, func(c *app.Config) { c.BackoffScale = 0.0001 })
	e.startWorker()
	fail := true
	var mu sync.Mutex
	rc := newReceiver(t, func(int) int {
		mu.Lock()
		defer mu.Unlock()
		if fail {
			return 500
		}
		return 200
	})
	id, _ := e.sub(rc.URL, map[string]any{"event_types": []any{"akanban.v1.board.created"}})
	e.board("dlq")
	var did string
	eventually(t, 15*time.Second, "condição", func() bool {
		d := e.call("rw", "GET", B+"/webhook-subscriptions/"+id+"/deliveries?state=dead", nil).items()
		if len(d) == 1 {
			did = d[0]["id"].(string)
		}
		return len(d) == 1 && d[0]["attempt"] == float64(12)
	})
	if n := len(rc.got()); n != 12 {
		t.Errorf("tentativas = %d, quer 12", n)
	}
	first := rc.got()[0].H.Get("Akanban-Event-Id")
	mu.Lock()
	fail = false
	mu.Unlock()
	e.call("rw", "POST", B+"/webhook-subscriptions/"+id+"/deliveries/"+did+"/redeliver", nil, "Idempotency-Key", "rd-1").must(t, 202)
	eventually(t, 5*time.Second, "condição", func() bool {
		hs := rc.got()
		return len(hs) == 13 && hs[12].H.Get("Akanban-Event-Id") == first
	})
	e.call("rw", "POST", B+"/webhook-subscriptions/"+id+"/deliveries/inexistente/redeliver", nil, "Idempotency-Key", "rd-2").problem(t, 404, "not-found")
}

// TestWebhookBreaker: 20 falhas consecutivas pausam a subscription (circuit breaker); ping sadio reativa.
func TestWebhookBreaker(t *testing.T) {
	e := newEnv(t, func(c *app.Config) { c.BackoffScale = 0.0001 })
	e.startWorker()
	var mu sync.Mutex
	fail := true
	rc := newReceiver(t, func(int) int {
		mu.Lock()
		defer mu.Unlock()
		if fail {
			return 503
		}
		return 200
	})
	id, _ := e.sub(rc.URL, map[string]any{"event_types": []any{"akanban.v1.board.created"}})
	e.board("brk")
	e.board("brk2") // 12 tentativas por entrega: duas entregas somam 24 >= 20 falhas
	eventually(t, 15*time.Second, "condição", func() bool {
		return e.call("rw", "GET", B+"/webhook-subscriptions/"+id, nil).str("state") == "paused"
	})
	mu.Lock()
	fail = false
	mu.Unlock()
	e.call("rw", "POST", B+"/webhook-subscriptions/"+id+"/ping", nil, "Idempotency-Key", "p1").must(t, 202)
	eventually(t, 8*time.Second, "condição", func() bool {
		return e.call("rw", "GET", B+"/webhook-subscriptions/"+id, nil).str("state") == "active"
	})
}

// TestWebhookRotacaoEPing: durante a rotação o header leva dois v1; o ping chega assinado.
func TestWebhookRotacaoEPing(t *testing.T) {
	e := newEnv(t)
	e.startWorker()
	rc := newReceiver(t, ok200)
	id, old := e.sub(rc.URL, nil)
	nw := e.call("rw", "POST", B+"/webhook-subscriptions/"+id+"/rotate-secret", nil, "Idempotency-Key", "r1").must(t, 200).str("secret")
	if nw == "" || nw == old {
		t.Fatal("secret não rotacionado")
	}
	e.call("rw", "POST", B+"/webhook-subscriptions/"+id+"/ping", nil, "Idempotency-Key", "p1").must(t, 202)
	eventually(t, 5*time.Second, "condição", func() bool { return len(rc.got()) == 1 })
	h := rc.got()[0]
	if strings.Count(h.H.Get("Akanban-Signature"), "v1=") != 2 || !verifyIndep(t, h, old) || !verifyIndep(t, h, nw) {
		t.Errorf("assinatura dupla inválida: %s", h.H.Get("Akanban-Signature"))
	}
	var ev map[string]any
	_ = json.Unmarshal(h.Body, &ev)
	if ev["type"] != "akanban.v1.webhook.ping" {
		t.Errorf("ping: %v", ev["type"])
	}
}

// TestWebhookSSRF: sem AllowInsecureTargets, alvos internos/não-https são recusados com 422.
func TestWebhookSSRF(t *testing.T) {
	e := newEnv(t, func(c *app.Config) { c.AllowInsecureTargets = false })
	for _, u := range []string{"http://example.test/h", "https://127.0.0.1/h", "https://localhost/h", "https://169.254.169.254/latest",
		"https://10.0.0.5/h", "https://[::1]/h", "https://user:pw@example.test/h", "ftp://example.test/h", "https://192.168.1.1:8443/h", "https://0.0.0.0/h"} {
		r := e.call("rw", "POST", B+"/webhook-subscriptions", map[string]any{"url": u, "event_types": []any{"*"}})
		if r.Status != 422 || r.J["code"] != "validation-error" {
			t.Errorf("%s => %d %s", u, r.Status, r.Raw)
		}
	}
}

// TestWebhookIsolamento: subscription de outro cliente/tenant é 404; grants filtram eventos.
func TestWebhookIsolamento(t *testing.T) {
	e := newEnv(t)
	e.startWorker()
	id, _ := e.sub(newReceiver(t, ok200).URL, nil)
	e.call("other_tenant", "GET", B+"/webhook-subscriptions/"+id, nil).problem(t, 404, "not-found")
	e.call("ro", "GET", B+"/webhook-subscriptions/"+id, nil).problem(t, 404, "not-found")
	if n := len(e.call("ro", "GET", B+"/webhook-subscriptions", nil).items()); n != 0 {
		t.Errorf("ro enxerga %d subs", n)
	}
	e.call("rw", "DELETE", B+"/webhook-subscriptions/"+id, nil, "If-Match", `"1"`).must(t, 204)
	e.call("rw", "GET", B+"/webhook-subscriptions/"+id, nil).problem(t, 404, "not-found")
}
