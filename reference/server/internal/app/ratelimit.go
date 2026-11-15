package app

import (
	"math"
	"strconv"
	"sync"
	"time"
)

// limiter é um token bucket por chave (client_id ou IP): capacidade = perMin, reposição perMin/60 por s.
type limiter struct {
	mu     sync.Mutex
	perMin int
	b      map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

// newLimiter cria o limitador com a cota por minuto.
func newLimiter(perMin int) *limiter {
	return &limiter{perMin: perMin, b: map[string]*bucket{}}
}

// rlState é o resultado de uma consulta ao limitador (alimenta os cabeçalhos RateLimit-*).
type rlState struct {
	Allowed    bool
	Limit      int
	Remaining  int
	ResetSec   int
	RetryAfter string
}

// take consome um token da chave e devolve o estado resultante.
// O quê: rate limit por (client_id). Onde: pipeline, antes de qualquer acesso ao banco.
func (l *limiter) take(key string, now time.Time) rlState {
	l.mu.Lock()
	defer l.mu.Unlock()
	rate := float64(l.perMin) / 60
	b := l.b[key]
	if b == nil {
		b = &bucket{tokens: float64(l.perMin), last: now}
		l.b[key] = b
	}
	b.tokens = math.Min(float64(l.perMin), b.tokens+now.Sub(b.last).Seconds()*rate)
	b.last = now
	st := rlState{Limit: l.perMin}
	if b.tokens >= 1 {
		b.tokens--
		st.Allowed = true
	} else {
		st.RetryAfter = retryAfter((1 - b.tokens) / rate)
	}
	st.Remaining = int(b.tokens)
	st.ResetSec = int(math.Ceil((float64(l.perMin) - b.tokens) / rate))
	if st.ResetSec > 60 {
		st.ResetSec = 60
	}
	if st.ResetSec < 1 {
		st.ResetSec = 1
	}
	return st
}

// gc remove buckets cheios e ociosos (evita crescimento sem limite).
func (l *limiter) gc(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, b := range l.b {
		if now.Sub(b.last) > 2*time.Minute {
			delete(l.b, k)
		}
	}
}

// headers aplica RateLimit-Limit/Remaining/Reset (e Retry-After no 429).
func (st rlState) headers(set func(k, v string)) {
	set("RateLimit-Limit", strconv.Itoa(st.Limit))
	set("RateLimit-Remaining", strconv.Itoa(st.Remaining))
	set("RateLimit-Reset", strconv.Itoa(st.ResetSec))
	if !st.Allowed {
		set("Retry-After", st.RetryAfter)
	}
}
