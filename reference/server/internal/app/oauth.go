package app

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/axuzme/akanban/reference/server/internal/jwtx"
)

// tokenErr cria o erro RFC 6749 §5.2 também como problem+json (campos error/error_description).
func tokenErr(status int, oerr, desc string) *apiErr {
	slug := "validation-error"
	if status == 401 {
		slug = "unauthenticated"
	}
	e := newErr(status, slug, desc)
	e.Extra = map[string]any{"error": oerr, "error_description": desc}
	if status == 401 {
		e.Headers = map[string]string{"WWW-Authenticate": `Basic realm="akanban"`}
	}
	return e
}

// hToken implementa POST /oauth/token (client_credentials, secret por form ou HTTP Basic).
// O quê: emite JWT HS256 com tenant e escopos do cliente. Onde: rota pública /oauth/token.
func (s *Server) hToken(q *req) (*resp, error) {
	if s.cfgErr != "" || s.Pool() == nil {
		return nil, errUnavailable("Serviço indisponível.")
	}
	form, err := url.ParseQuery(string(q.body))
	if err != nil {
		return nil, tokenErr(400, "invalid_request", "Corpo form inválido.")
	}
	if form.Get("grant_type") != "client_credentials" {
		return nil, tokenErr(400, "unsupported_grant_type", "Somente client_credentials.")
	}
	id, secret := form.Get("client_id"), form.Get("client_secret")
	if u, p, ok := q.r.BasicAuth(); ok {
		id, secret = u, p
	}
	var hash, tenant string
	var scopes []string
	err = s.Pool().QueryRow(q.ctx, `SELECT secret_hash, tenant_id, scopes FROM clients WHERE client_id=$1`, id).Scan(&hash, &tenant, &scopes)
	if err != nil && !isNoRows(err) {
		return nil, err
	}
	if err != nil || id == "" || !secretOK(secret, hash) {
		return nil, tokenErr(401, "invalid_client", "Credenciais de cliente inválidas.")
	}
	granted, e := grantScopes(form.Get("scope"), scopes)
	if e != nil {
		return nil, e
	}
	now := time.Now()
	tok, err := jwtx.Sign([]byte(s.cfg.JWTSecret), jwtx.Claims{Iss: s.cfg.BaseURL, Aud: s.aud(), Sub: id, ClientID: id,
		Tenant: tenant, Scope: strings.Join(granted, " "), Exp: now.Add(s.cfg.TokenTTL).Unix(),
		Nbf: now.Add(-5 * time.Second).Unix(), Iat: now.Unix(), Jti: randHex(8)})
	if err != nil {
		return nil, err
	}
	return &resp{Status: http.StatusOK, Header: map[string]string{"Cache-Control": "no-store", "Pragma": "no-cache"},
		Body: map[string]any{"access_token": tok, "token_type": "Bearer",
			"expires_in": int(s.cfg.TokenTTL.Seconds()), "scope": strings.Join(granted, " ")}}, nil
}

// grantScopes intersecta o pedido com os escopos do cliente; pedido fora -> invalid_scope.
func grantScopes(req string, have []string) ([]string, *apiErr) {
	if strings.TrimSpace(req) == "" {
		return have, nil
	}
	set := map[string]bool{}
	for _, h := range have {
		set[h] = true
	}
	var out []string
	for _, r := range strings.Fields(req) {
		if !set[r] {
			return nil, tokenErr(400, "invalid_scope", "Escopo não permitido ao cliente.")
		}
		out = append(out, r)
	}
	return out, nil
}
