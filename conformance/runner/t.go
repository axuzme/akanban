package runner

import (
	"context"
	"fmt"
	"runtime"
	"sync"

	"github.com/axuzme/akanban/conformance/client"
)

// T é o contexto de um check (análogo ao testing.T).
type T struct {
	E   *Env
	ctx context.Context

	mu       sync.Mutex
	msgs     []string
	failed   bool
	skipped  bool
	skipWhy  string
	exchange []client.Exchange
}

// Ctx devolve o contexto do check (cancelado no timeout).
func (t *T) Ctx() context.Context { return t.ctx }

// record guarda as últimas 6 trocas HTTP (hook dos clientes).
func (t *T) record(ex client.Exchange) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.exchange = append(t.exchange, ex)
	if len(t.exchange) > 6 {
		t.exchange = t.exchange[1:]
	}
}

// Errorf marca falha e continua.
func (t *T) Errorf(f string, a ...any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.failed = true
	t.msgs = append(t.msgs, client.Redact(fmt.Sprintf(f, a...)))
}

// Fatalf marca falha e interrompe o check.
func (t *T) Fatalf(f string, a ...any) {
	t.Errorf(f, a...)
	runtime.Goexit()
}

// Skipf interrompe o check como SKIP em tempo de execução (não verificável).
func (t *T) Skipf(f string, a ...any) {
	t.mu.Lock()
	t.skipped, t.skipWhy = true, fmt.Sprintf(f, a...)
	t.mu.Unlock()
	runtime.Goexit()
}

// Expect falha (sem interromper) se cond for falso; devolve cond.
func (t *T) Expect(cond bool, f string, a ...any) bool {
	if !cond {
		t.Errorf(f, a...)
	}
	return cond
}

// Require falha e interrompe se cond for falso.
func (t *T) Require(cond bool, f string, a ...any) {
	if !cond {
		t.Fatalf(f, a...)
	}
}

// Fixture interrompe o check se o board de teste não pôde ser criado.
func (t *T) Fixture() {
	if t.E.FixErr != nil {
		t.Fatalf("fixture indisponível: %v", t.E.FixErr)
	}
}

// NeedClient devolve c ou pula o check se o cliente opcional não foi configurado.
func (t *T) NeedClient(c *client.Client, name string) *client.Client {
	if c == nil {
		t.Skipf("cliente %q não configurado/autenticado", name)
	}
	return c
}
