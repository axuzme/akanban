package app

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// route é uma operação do contrato (uma por operação do openapi.yaml).
type route struct {
	method, pattern string
	segs            []string
	params          []string
	h               handler
	write, public   bool
	noRL, form      bool
	list, idem      bool
	cap             string
	query           []string
}

// opt configura uma rota no registro.
type opt func(*route)

// wr marca a rota como escrita. Onde: registro de rotas.
func wr() opt { return func(r *route) { r.write = true } }

// idm marca escrita com Idempotency-Key. Onde: registro de rotas.
func idm() opt { return func(r *route) { r.write, r.idem = true, true } }

// lst marca listagem paginada com filtros permitidos. Onde: registro de rotas.
func lst(q ...string) opt { return func(r *route) { r.list, r.query = true, q } }

// capab liga a rota a uma capability (501 se off). Onde: registro de rotas.
func capab(c string) opt { return func(r *route) { r.cap = c } }

// pub marca rota pública (sem token). Onde: registro de rotas.
func pub() opt { return func(r *route) { r.public = true } }

// pubNoRL marca rota pública sem rate limit. Onde: healthz/readyz.
func pubNoRL() opt { return func(r *route) { r.public, r.noRL = true, true } }

// formBody aceita application/x-www-form-urlencoded. Onde: /oauth/token.
func formBody() opt { return func(r *route) { r.form = true } }

// and compõe várias opções de rota. Onde: cw e registro.
func and(a ...opt) opt {
	return func(r *route) {
		for _, o := range a {
			o(r)
		}
	}
}

// cw combina capability e opções. Onde: registro de rotas.
func cw(c string, o ...opt) opt { return and(append(o, capab(c))...) }

// add registra uma rota calculando segmentos e nomes de parâmetros.
func (s *Server) add(rs *[]*route, method, pattern string, h handler, opts ...opt) {
	r := &route{method: method, pattern: pattern, h: h, segs: strings.Split(strings.Trim(pattern, "/"), "/")}
	for _, sg := range r.segs {
		if strings.HasPrefix(sg, "{") {
			r.params = append(r.params, sg[1:len(sg)-1])
		}
	}
	for _, o := range opts {
		o(r)
	}
	*rs = append(*rs, r)
}

// match localiza a rota por caminho+método; se só o caminho casa devolve os métodos permitidos.
// O quê: roteador próprio para erros 404/405 em problem+json. Onde: dispatch().
func (s *Server) match(q *req) (*route, []string, bool) {
	segs := strings.Split(strings.Trim(q.r.URL.Path, "/"), "/")
	if q.r.URL.Path == "" || strings.HasSuffix(q.r.URL.Path, "/") && q.r.URL.Path != "/" {
		return nil, nil, false
	}
	method := q.r.Method
	if method == http.MethodHead {
		method = http.MethodGet
	}
	var allow []string
	for _, r := range s.routes {
		params, ok := matchSegs(r.segs, segs)
		if !ok {
			continue
		}
		if r.method == method {
			q.params = params
			return r, nil, true
		}
		allow = append(allow, r.method)
		if r.method == http.MethodGet {
			allow = append(allow, http.MethodHead)
		}
	}
	return nil, allow, false
}

// matchSegs casa segmentos de padrão com os do caminho, extraindo parâmetros.
func matchSegs(pat, got []string) (map[string]string, bool) {
	if len(pat) != len(got) {
		return nil, false
	}
	params := map[string]string{}
	for i, p := range pat {
		if strings.HasPrefix(p, "{") {
			if got[i] == "" {
				return nil, false
			}
			name := p[1 : len(p)-1]
			params[name] = got[i]
			if name == "wid" {
				params["id"] = got[i]
			}
			continue
		}
		if p != got[i] {
			return nil, false
		}
	}
	return params, true
}

// hHealth implementa GET /healthz (liveness, sem dependências).
func (s *Server) hHealth(q *req) (*resp, error) {
	return &resp{Status: 200, Body: map[string]string{"status": "ok"}}, nil
}

// hReady implementa GET /readyz: 200 com o banco acessível, 503 caso contrário.
func (s *Server) hReady(q *req) (*resp, error) {
	db := s.Pool()
	if s.cfgErr != "" || db == nil {
		return nil, errUnavailable("Dependência indisponível.")
	}
	ctx, cancel := context.WithTimeout(q.ctx, 2*time.Second)
	defer cancel()
	if err := db.Ping(ctx); err != nil {
		return nil, errUnavailable("Dependência indisponível.")
	}
	return &resp{Status: 200, Body: map[string]string{"status": "ready"}}, nil
}

// hDiscovery implementa GET /.well-known/akanban.
func (s *Server) hDiscovery(q *req) (*resp, error) {
	c := s.cfg.Caps
	cf := any(false)
	if c.CustomFields {
		cf = map[string]any{"types": c.CFTypes}
	}
	return &resp{Status: 200, Body: map[string]any{
		"protocol": "akanban", "versions": []string{"0.1.0"},
		"implementation": map[string]any{"name": "akanban-reference-server", "version": "0.1.0"},
		"base_path":      "/akanban/v1", "token_endpoint": s.cfg.BaseURL + "/oauth/token", "auth": []string{"oauth2_client_credentials"},
		"level": 3,
		"capabilities": map[string]any{"write": c.Write, "columns": c.Columns, "columns_mutable": c.ColumnsMutable,
			"checklists": c.Checklists, "labels": c.Labels, "assignees": c.Assignees, "principals": c.Principals,
			"dates": c.Dates, "priority": c.Priority, "dependencies": c.Dependencies, "attachments": c.Attachments,
			"comments": c.Comments, "subcards": c.Subcards, "custom_fields": cf, "webhooks": c.Webhooks, "sync": c.Sync,
			"idempotency": c.Idempotency, "etag": c.ETag, "rank": c.Rank, "external_refs": c.ExternalRefs,
			"workspaces_write": c.WorkspacesWrite, "rank_stability": c.RankStability, "move_position": c.MovePosition,
			"polling": c.Polling},
		"limits": map[string]any{"page_max": pageMax, "title_max": 500, "description_max": s.descriptionMax(), "comment_max": 20000,
			"checklist_item_max": 1000, "max_subcard_depth": maxSubcardDepth, "max_body_bytes": maxBody,
			"idempotency_retention_hours": idemRetentionHours, "tombstone_retention_days": s.cfg.TombstoneDays,
			"webhook_max_subscriptions": webhookMaxSubs, "rate_limit": map[string]any{"requests_per_minute": s.cfg.RatePerMin}},
		"event_types": s.eventTypeList()}}, nil
}

// Routes lista "MÉTODO padrão" de toda operação registrada (usado pelo teste de matriz M == N).
// O quê: inventário das rotas do servidor. Onde: matrix_test.go.
func (s *Server) Routes() []string {
	out := make([]string, 0, len(s.routes))
	for _, r := range s.routes {
		out = append(out, r.method+" "+r.pattern)
	}
	return out
}
