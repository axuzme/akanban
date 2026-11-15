package app

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// fieldErr é um item de errors[] de um problem de validação (RFC 6901 pointer).
type fieldErr struct {
	Pointer string `json:"pointer"`
	Detail  string `json:"detail"`
}

// apiErr é o erro de domínio convertido em application/problem+json.
type apiErr struct {
	Status  int
	Slug    string
	Detail  string
	Errors  []fieldErr
	Headers map[string]string
	Extra   map[string]any
}

// Error implementa error.
func (e *apiErr) Error() string { return e.Slug + ": " + e.Detail }

var titles = map[string]string{
	"validation-error": "Validation error", "invalid-cursor": "Invalid cursor",
	"unauthenticated": "Unauthenticated", "insufficient-scope": "Insufficient scope",
	"forbidden": "Forbidden", "not-found": "Not found", "method-not-allowed": "Method not allowed",
	"version-conflict": "Version conflict", "precondition-required": "Precondition required",
	"idempotency-key-reuse": "Idempotency key reuse", "idempotency-in-progress": "Idempotency in progress",
	"conflict": "Conflict", "dependency-cycle": "Dependency cycle", "payload-too-large": "Payload too large",
	"unsupported-media-type": "Unsupported media type", "rate-limited": "Rate limited",
	"cursor-expired": "Cursor expired", "capability-unsupported": "Capability unsupported",
	"internal": "Internal error", "unavailable": "Unavailable", "column-not-empty": "Column not empty",
	"has-dependents": "Card has dependents", "order-conflict": "Order conflict",
}

// newErr cria um apiErr simples.
func newErr(status int, slug, detail string) *apiErr {
	return &apiErr{Status: status, Slug: slug, Detail: detail}
}

// errNotFound é o 404 anti-enumeração (nunca confirma existência).
func errNotFound() *apiErr { return newErr(404, "not-found", "Recurso não encontrado.") }

// errValidation cria um 422 com a lista completa de erros.
func errValidation(errs ...fieldErr) *apiErr {
	return &apiErr{Status: 422, Slug: "validation-error", Detail: "Corpo inválido.", Errors: errs}
}

// errBadRequest cria um 400 validation-error (sintaxe/parâmetro) com pointer opcional.
func errBadRequest(detail, pointer string) *apiErr {
	e := newErr(400, "validation-error", detail)
	if pointer != "" {
		e.Errors = []fieldErr{{Pointer: pointer, Detail: detail}}
	}
	return e
}

// errUnavailable cria o 503 com Retry-After.
func errUnavailable(detail string) *apiErr {
	return &apiErr{Status: 503, Slug: "unavailable", Detail: detail, Headers: map[string]string{"Retry-After": "5"}}
}

// problemBody monta o corpo RFC 9457 do erro.
func problemBody(e *apiErr, instance, trace string) map[string]any {
	title := titles[e.Slug]
	if title == "" {
		title = e.Slug
	}
	b := map[string]any{"type": "urn:akanban:problem:" + e.Slug, "title": title, "status": e.Status,
		"detail": e.Detail, "instance": instance, "trace_id": trace, "code": e.Slug}
	if len(e.Errors) > 0 {
		b["errors"] = e.Errors
	}
	for k, v := range e.Extra {
		b[k] = v
	}
	return b
}

// writeProblem escreve o problem com cabeçalhos próprios do erro (WWW-Authenticate, Allow...).
// O quê: serialização única de erros. Onde: pipeline e todos os handlers.
func writeProblem(w http.ResponseWriter, e *apiErr, instance, trace string) {
	for k, v := range e.Headers {
		w.Header().Set(k, v)
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(e.Status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(problemBody(e, instance, trace))
}

// retryAfter formata segundos inteiros >= 1 para o cabeçalho Retry-After.
func retryAfter(sec float64) string {
	n := int(sec)
	if float64(n) < sec {
		n++
	}
	if n < 1 {
		n = 1
	}
	return strconv.Itoa(n)
}
