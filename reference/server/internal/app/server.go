package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Server é o servidor de referência akanban. Implementa http.Handler.
type Server struct {
	cfg       Config
	db        atomic.Pointer[pgxpool.Pool]
	log       *slog.Logger
	routes    []*route
	rl        *limiter
	cfgErr    string
	ready     atomic.Bool
	secrets   *secretBox
	hookAfter func(q *req) // teste: chamado após commit, antes da resposta
	seed      *SeedResult
}

// New cria o servidor. Configuração inválida NÃO derruba o processo: o servidor sobe degradado
// (healthz 200, readyz 503, demais rotas 503) — fail-closed por feature.
func New(cfg Config, log *slog.Logger) *Server {
	if cfg.Caps.Derived() {
		cfg.Caps.Rank = "dense-integer" // coerência §8.4.4b: derived <=> dense-integer
	} else {
		cfg.Caps.RankStability = "stable"
	}
	s := &Server{cfg: cfg, log: log, rl: newLimiter(cfg.RatePerMin)}
	if len(cfg.JWTSecret) < 32 {
		s.cfgErr = "JWT_SECRET ausente ou < 32 bytes"
		log.Error("configuração inválida; servidor degradado", "motivo", s.cfgErr)
	} else {
		s.secrets = newSecretBox(cfg.JWTSecret)
	}
	s.routes = s.buildRoutes()
	return s
}

// SetPool injeta o pool (boot assíncrono e testes) e marca o servidor como pronto.
func (s *Server) SetPool(p *pgxpool.Pool) { s.db.Store(p); s.ready.Store(p != nil) }

// Pool devolve o pool atual (nil enquanto o Postgres não conectou).
func (s *Server) Pool() *pgxpool.Pool { return s.db.Load() }

// SetAfterCommitHook instala um gancho de teste executado após o commit (simula crash).
func (s *Server) SetAfterCommitHook(f func()) {
	if f == nil {
		s.hookAfter = nil
		return
	}
	s.hookAfter = func(*req) { f() }
}

// req é o contexto de uma requisição em processamento.
type req struct {
	s      *Server
	w      http.ResponseWriter
	r      *http.Request
	ctx    context.Context
	route  *route
	params map[string]string
	trace  string
	ac     *authCtx
	body   []byte
	idem   *idemCtx
	origin string
}

// resp é o resultado de sucesso de um handler.
type resp struct {
	Status int
	Body   any
	Header map[string]string
	raw    []byte
}

type handler func(q *req) (*resp, error)

type statusWriter struct {
	http.ResponseWriter
	status int
	head   bool
}

// WriteHeader memoriza o status para o log.
func (w *statusWriter) WriteHeader(c int) { w.status = c; w.ResponseWriter.WriteHeader(c) }

// Write descarta o corpo em HEAD.
func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	if w.head {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

var originRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)

// ServeHTTP é o pipeline: rota -> auth -> rate limit -> escopo -> capability -> corpo -> idempotência -> handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	sw := &statusWriter{ResponseWriter: w, head: r.Method == http.MethodHead}
	q := &req{s: s, w: sw, r: r, ctx: r.Context(), trace: traceID(r), params: map[string]string{}}
	h := sw.Header()
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Trace-Id", q.trace)
	if v := r.Header.Get("Akanban-Origin"); originRe.MatchString(v) {
		q.origin = v
	}
	defer func() {
		if rec := recover(); rec != nil {
			if rec == http.ErrAbortHandler {
				panic(rec)
			}
			s.log.Error("panic", "trace_id", q.trace, "err", rec)
			if sw.status == 0 {
				writeProblem(sw, newErr(500, "internal", "Erro interno."), r.URL.Path, q.trace)
			}
		}
		s.logReq(q, sw.status, time.Since(start))
	}()
	if e := s.dispatch(q); e != nil {
		writeProblem(sw, e, r.URL.Path, q.trace)
	}
}

// logReq registra a requisição sem corpo e sem query (privacidade).
func (s *Server) logReq(q *req, status int, d time.Duration) {
	client := ""
	if q.ac != nil {
		client = q.ac.ClientID
	}
	s.log.Info("req", "trace_id", q.trace, "method", q.r.Method, "path", q.r.URL.Path,
		"status", status, "ms", d.Milliseconds(), "client", client)
}

// traceID extrai o trace-id do traceparent (W3C) ou gera um novo.
func traceID(r *http.Request) string {
	if tp := strings.Split(r.Header.Get("traceparent"), "-"); len(tp) == 4 && len(tp[1]) == 32 {
		return tp[1]
	}
	return randHex(16)
}

// randHex devolve n bytes aleatórios em hex.
func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// dispatch executa o pipeline e escreve a resposta de sucesso; devolve o erro a ser escrito.
func (s *Server) dispatch(q *req) *apiErr {
	rt, allow, ok := s.match(q)
	if !ok {
		if len(allow) > 0 {
			return &apiErr{Status: 405, Slug: "method-not-allowed", Detail: "Método não suportado.",
				Headers: map[string]string{"Allow": strings.Join(allow, ", ")}}
		}
		return errNotFound()
	}
	q.route = rt
	if q.r.URL.Path == "/healthz" || q.r.URL.Path == "/readyz" || rt.public {
		if e := s.publicGate(q); e != nil {
			return e
		}
	} else if e := s.gate(q); e != nil {
		return e
	}
	return s.run(q)
}

// publicGate aplica rate limit por IP e leitura de corpo nas rotas públicas.
func (s *Server) publicGate(q *req) *apiErr {
	if q.route.noRL {
		return nil
	}
	if e := s.limit(q, "ip:"+clientIP(q.r)); e != nil {
		return e
	}
	return s.readBody(q)
}

// clientIP devolve o IP remoto (ignora X-Forwarded-For: não confiável sem proxy declarado).
func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// limit consome o rate limit e escreve os cabeçalhos; 429 se excedido.
func (s *Server) limit(q *req, key string) *apiErr {
	st := s.rl.take(key, time.Now())
	st.headers(func(k, v string) { q.w.Header().Set(k, v) })
	if !st.Allowed {
		return newErr(429, "rate-limited", "Limite de requisições excedido.")
	}
	return nil
}

// gate autentica, aplica rate limit, escopo, capability e lê o corpo.
func (s *Server) gate(q *req) *apiErr {
	if s.cfgErr != "" || s.Pool() == nil {
		return errUnavailable("Serviço indisponível.")
	}
	ac, e := s.authenticate(q)
	if e != nil {
		_ = s.limit(q, "ip:"+clientIP(q.r))
		return e
	}
	q.ac = ac
	if e := s.limit(q, "c:"+ac.ClientID); e != nil {
		return e
	}
	need := "board:read"
	if q.route.write {
		need = "board:write"
	}
	if !ac.Scopes[need] {
		return &apiErr{Status: 403, Slug: "insufficient-scope", Detail: "Escopo insuficiente.",
			Headers: map[string]string{"WWW-Authenticate": `Bearer error="insufficient_scope", scope="` + need + `"`}}
	}
	if !s.cfg.Caps.has(q.route.cap) {
		return newErr(501, "capability-unsupported", "Capability não suportada por este servidor.")
	}
	if e := s.checkQuery(q); e != nil {
		return e
	}
	return s.readBody(q)
}

// readBody lê o corpo com teto e valida o Content-Type quando há corpo.
func (s *Server) readBody(q *req) *apiErr {
	m := q.r.Method
	if m == http.MethodGet || m == http.MethodHead || m == http.MethodDelete || q.r.Body == nil {
		return nil
	}
	q.r.Body = http.MaxBytesReader(q.w, q.r.Body, maxBody)
	b, err := io.ReadAll(q.r.Body)
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return newErr(413, "payload-too-large", "Corpo acima do limite.")
	}
	if err != nil {
		return errBadRequest("Corpo ilegível.", "")
	}
	q.body = b
	if len(b) == 0 {
		return nil
	}
	mt, _, _ := mime.ParseMediaType(q.r.Header.Get("Content-Type"))
	ok := mt == "application/json" || (m == http.MethodPatch && mt == "application/merge-patch+json")
	if q.route.form {
		ok = mt == "application/x-www-form-urlencoded"
	}
	if !ok {
		return newErr(415, "unsupported-media-type", "Content-Type não suportado.")
	}
	return nil
}

// checkQuery rejeita parâmetros de query desconhecidos em listagens (spec/05 §5.11.1).
func (s *Server) checkQuery(q *req) *apiErr {
	if !q.route.list {
		return nil
	}
	allowed := map[string]bool{"limit": true, "cursor": true}
	for _, k := range q.route.query {
		allowed[k] = true
	}
	for k := range q.r.URL.Query() {
		if !allowed[k] {
			return errBadRequest("Parâmetro desconhecido: "+k, "?"+k)
		}
	}
	return nil
}

// run executa idempotência + handler e escreve a resposta.
func (s *Server) run(q *req) *apiErr {
	if q.route.idem && s.cfg.Caps.Idempotency {
		done, e := s.idemBegin(q)
		if e != nil {
			return e
		}
		if done {
			return nil
		}
	}
	res, err := q.route.h(q)
	if err != nil {
		s.idemRelease(q)
		return s.mapErr(q, err)
	}
	s.writeResp(q, res)
	return nil
}

// mapErr converte qualquer erro em apiErr (pg único -> 409; conexão -> 503; resto -> 500).
func (s *Server) mapErr(q *req, err error) *apiErr {
	var ae *apiErr
	if errors.As(err, &ae) {
		return ae
	}
	if e := mapDBErr(err); e != nil {
		if e.Status >= 500 {
			s.log.Error("db", "trace_id", q.trace, "err", err.Error())
		}
		return e
	}
	s.log.Error("erro interno", "trace_id", q.trace, "err", err.Error())
	return newErr(500, "internal", "Erro interno.")
}

// writeResp serializa e escreve a resposta de sucesso.
func (s *Server) writeResp(q *req, res *resp) {
	h := q.w.Header()
	for k, v := range res.Header {
		h.Set(k, v)
	}
	if res.Status == http.StatusNoContent || res.Status == http.StatusNotModified {
		q.w.WriteHeader(res.Status)
		return
	}
	raw := res.raw
	if raw == nil {
		raw = marshalJSON(res.Body)
	}
	h.Set("Content-Type", "application/json")
	h.Set("Content-Length", strconv.Itoa(len(raw)))
	q.w.WriteHeader(res.Status)
	_, _ = q.w.Write(raw)
}

// marshalJSON codifica sem escapar HTML e sem newline final.
func marshalJSON(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return []byte(`{}`)
	}
	return bytes.TrimRight(b.Bytes(), "\n")
}
