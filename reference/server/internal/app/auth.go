package app

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strings"
	"time"

	"github.com/axuzme/akanban/reference/server/internal/jwtx"
)

const maxBody = 1048576

// authCtx é a identidade verificada: tenant e cliente vêm SÓ do token (spec §9/§10).
type authCtx struct {
	ClientID   string
	Tenant     string
	Principal  string
	Scopes     map[string]bool
	AllBoards  bool
	Boards     map[string]bool
	BoardList  []string
	Workspaces map[string]bool
}

// canBoard informa se o cliente tem grant ao board (deny-by-default).
func (a *authCtx) canBoard(id string) bool {
	return id != "" && (a.AllBoards || a.Boards[id])
}

// canWorkspace informa se o workspace é visível ao cliente.
func (a *authCtx) canWorkspace(id string) bool {
	return a.AllBoards || a.Workspaces[id]
}

// aud devolve a audience esperada nos tokens. O quê: audience = base URL. Onde: emissão e verificação do JWT.
func (s *Server) aud() string { return s.cfg.BaseURL }

// hashSecret deriva o hash armazenado do client_secret (segredo de alta entropia).
func hashSecret(secret string) string {
	h := sha256.Sum256([]byte("akanban-client:" + secret))
	return hex.EncodeToString(h[:])
}

// secretOK compara o segredo em tempo constante.
func secretOK(secret, stored string) bool {
	return subtle.ConstantTimeCompare([]byte(hashSecret(secret)), []byte(stored)) == 1
}

// authenticate valida o Bearer e carrega cliente + grants. Falhas -> 401 sem detalhe.
// O quê: autenticação JWT HS256 (alg allowlist), checa cliente no banco. Onde: gate().
func (s *Server) authenticate(q *req) (*authCtx, *apiErr) {
	unauth := &apiErr{Status: 401, Slug: "unauthenticated", Detail: "Credencial ausente ou inválida.",
		Headers: map[string]string{"WWW-Authenticate": "Bearer"}}
	h := q.r.Header.Get("Authorization")
	if len(h) < 8 || !strings.EqualFold(h[:7], "bearer ") {
		return nil, unauth
	}
	cl, err := jwtx.Verify([]byte(s.cfg.JWTSecret), strings.TrimSpace(h[7:]), s.cfg.BaseURL, s.aud(), time.Now())
	if err != nil {
		return nil, unauth
	}
	ac, err := s.loadAuth(q.ctx, cl)
	if err != nil {
		if ae := mapDBErr(err); ae != nil {
			return nil, ae
		}
		return nil, unauth
	}
	if ac == nil {
		return nil, unauth
	}
	return ac, nil
}

// loadAuth carrega o cliente (precisa existir e pertencer ao tenant do token) e seus grants.
func (s *Server) loadAuth(ctx context.Context, cl *jwtx.Claims) (*authCtx, error) {
	db := s.Pool()
	var tenant, principal string
	var scopes []string
	err := db.QueryRow(ctx, `SELECT tenant_id, principal_id, scopes FROM clients WHERE client_id=$1`, cl.ClientID).
		Scan(&tenant, &principal, &scopes)
	if err != nil {
		if isNoRows(err) {
			return nil, nil
		}
		return nil, err
	}
	if tenant != cl.Tenant {
		return nil, nil
	}
	allowed := map[string]bool{}
	for _, sc := range scopes {
		allowed[sc] = true
	}
	ac := &authCtx{ClientID: cl.ClientID, Tenant: tenant, Principal: principal, Scopes: map[string]bool{},
		Boards: map[string]bool{}, Workspaces: map[string]bool{}}
	for _, sc := range strings.Fields(cl.Scope) {
		if allowed[sc] {
			ac.Scopes[sc] = true
		}
	}
	if err := loadGrants(ctx, s.Pool(), ac); err != nil {
		return nil, err
	}
	return ac, nil
}

// loadGrants preenche boards e workspaces visíveis (NULL = todos os boards do tenant).
func loadGrants(ctx context.Context, db dbq, ac *authCtx) error {
	rows, err := db.Query(ctx, `SELECT board_id FROM client_grants WHERE client_id=$1 AND tenant_id=$2`, ac.ClientID, ac.Tenant)
	if err != nil {
		return err
	}
	for rows.Next() {
		var b *string
		if err := rows.Scan(&b); err != nil {
			rows.Close()
			return err
		}
		if b == nil {
			ac.AllBoards = true
		} else {
			ac.Boards[*b] = true
			ac.BoardList = append(ac.BoardList, *b)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	ws, err := db.Query(ctx, `SELECT workspace_id FROM workspace_access WHERE client_id=$1 AND tenant_id=$2
		UNION SELECT workspace_id FROM resources WHERE tenant_id=$2 AND kind='board' AND id = ANY($3)`,
		ac.ClientID, ac.Tenant, ac.BoardList)
	if err != nil {
		return err
	}
	defer ws.Close()
	for ws.Next() {
		var w string
		if err := ws.Scan(&w); err != nil {
			return err
		}
		ac.Workspaces[w] = true
	}
	return ws.Err()
}
