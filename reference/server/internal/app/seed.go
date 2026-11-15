package app

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"github.com/axuzme/akanban/reference/server/internal/rank"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SeedClient descreve um cliente semeado e seu segredo (para a config da suíte de conformidade).
type SeedClient struct {
	Name, ID, Secret string
}

// SeedResult devolve ids e credenciais do seed (usado por testes e pelo arquivo de config).
type SeedResult struct {
	WorkspaceA, BoardA, BoardA2, BoardFixed, WorkspaceB, BoardB string
	Clients                                                     map[string]SeedClient
}

// SeedDev cria dados de desenvolvimento/teste (domínio .test; nenhum e-mail). Idempotente: recria os
// segredos dos clientes a cada chamada (env AKANBAN_SEED_SECRET_<NOME> fixa o valor).
// O quê: workspace, boards, colunas, principals e clientes rw/ro/other_tenant/no_grant. Onde: AKANBAN_SEED=1.
func (s *Server) SeedDev(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	res := &SeedResult{WorkspaceA: "seed-wsp-a", BoardA: "seed-brd-a1", BoardA2: "seed-brd-a2", BoardFixed: "seed-brd-a3",
		WorkspaceB: "seed-wsp-b", BoardB: "seed-brd-b1", Clients: map[string]SeedClient{}}
	if err := seedWorkspace(ctx, tx, "tnt-a", res.WorkspaceA, "Workspace de teste", []string{res.BoardA, res.BoardA2}); err != nil {
		return err
	}
	if err := seedBoard(ctx, tx, "tnt-a", res.WorkspaceA, res.BoardFixed, "Board de colunas fixas", false); err != nil {
		return err
	}
	if err := seedWorkspace(ctx, tx, "tnt-b", res.WorkspaceB, "Workspace de outro tenant", []string{res.BoardB}); err != nil {
		return err
	}
	defs := []struct {
		name, tenant, ws string
		scopes           []string
		boards           []string
	}{
		{"rw", "tnt-a", res.WorkspaceA, []string{"board:read", "board:write"}, nil},
		{"ro", "tnt-a", res.WorkspaceA, []string{"board:read"}, nil},
		{"no_grant", "tnt-a", res.WorkspaceA, []string{"board:read", "board:write"}, []string{res.BoardA2}},
		{"other_tenant", "tnt-b", res.WorkspaceB, []string{"board:read", "board:write"}, nil},
	}
	for _, d := range defs {
		c, err := seedClient(ctx, tx, d.name, d.tenant, d.ws, d.scopes, d.boards)
		if err != nil {
			return err
		}
		res.Clients[d.name] = c
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.seed = res
	return s.writeSeedConfig(res)
}

// Seed devolve o resultado do último seed (nil se não houve).
func (s *Server) Seed() *SeedResult { return s.seed }

// seedClient grava/atualiza um cliente, seus grants, acesso ao workspace e o principal correspondente.
func seedClient(ctx context.Context, tx pgx.Tx, name, tenant, ws string, scopes, boards []string) (SeedClient, error) {
	id := "akanban-test-" + name
	secret := os.Getenv("AKANBAN_SEED_SECRET_" + upper(name))
	if secret == "" {
		secret = randHex(24)
	}
	pr := "prn-client-" + name
	if _, err := tx.Exec(ctx, `INSERT INTO clients (client_id, secret_hash, tenant_id, scopes, principal_id) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (client_id) DO UPDATE SET secret_hash=EXCLUDED.secret_hash, scopes=EXCLUDED.scopes`,
		id, hashSecret(secret), tenant, scopes, pr); err != nil {
		return SeedClient{}, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM client_grants WHERE client_id=$1`, id); err != nil {
		return SeedClient{}, err
	}
	if len(boards) == 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO client_grants (client_id, tenant_id, board_id) VALUES ($1,$2,NULL)`, id, tenant); err != nil {
			return SeedClient{}, err
		}
	}
	for _, b := range boards {
		if _, err := tx.Exec(ctx, `INSERT INTO client_grants (client_id, tenant_id, board_id) VALUES ($1,$2,$3)`, id, tenant, b); err != nil {
			return SeedClient{}, err
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO principals (tenant_id, workspace_id, id, kind, display_name) VALUES ($1,$2,$3,'bot',$4) ON CONFLICT DO NOTHING`,
		tenant, ws, pr, "Cliente "+name)
	return SeedClient{Name: name, ID: id, Secret: secret}, err
}

// upper converte o nome do cliente para MAIÚSCULAS (AKANBAN_SEED_SECRET_<NOME>). Onde: seedClient.
func upper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}

// seedWorkspace cria workspace, boards, colunas (todo/doing/done) e principals de exemplo (idempotente).
func seedWorkspace(ctx context.Context, tx pgx.Tx, tenant, ws, name string, boards []string) error {
	if _, err := tx.Exec(ctx, `INSERT INTO workspace_seq (tenant_id, workspace_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, tenant, ws); err != nil {
		return err
	}
	if err := seedRow(ctx, tx, tenant, ws, "workspace", ws, "", "", "", "", map[string]any{"name": name}); err != nil {
		return err
	}
	for i, b := range boards {
		if err := seedBoard(ctx, tx, tenant, ws, b, "Board de teste "+itoa(i+1), true); err != nil {
			return err
		}
	}
	for _, p := range [][2]string{{"prn-ana", "Ana Teste"}, {"prn-bruno", "Bruno Teste"}} {
		if _, err := tx.Exec(ctx, `INSERT INTO principals (tenant_id, workspace_id, id, kind, display_name) VALUES ($1,$2,$3,'user',$4) ON CONFLICT DO NOTHING`,
			tenant, ws, p[0]+"-"+tenant, p[1]); err != nil {
			return err
		}
	}
	return nil
}

// seedBoard cria um board com as colunas todo/doing/done; mutable=false gera um board de colunas FIXAS
// (Board.columns_mutable=false => POST/PATCH/DELETE/move de coluna respondem 501).
// O quê: board de seed idempotente. Onde: seedWorkspace e SeedDev.
func seedBoard(ctx context.Context, tx pgx.Tx, tenant, ws, id, name string, mutable bool) error {
	data := map[string]any{"name": name, "archived": false, "columns_mutable": mutable}
	if err := seedRow(ctx, tx, tenant, ws, "board", id, id, "", "", "", data); err != nil {
		return err
	}
	ranks := rank.Rebalance(3)
	for j, c := range []struct{ n, cat string }{{"A fazer", "todo"}, {"Em andamento", "doing"}, {"Concluído", "done"}} {
		cid := id + "-col" + itoa(j+1)
		if err := seedRow(ctx, tx, tenant, ws, "column", cid, id, "", "column:"+id, ranks[j], map[string]any{"name": c.n, "category": c.cat}); err != nil {
			return err
		}
	}
	return nil
}

// seedRow insere um recurso do seed se ainda não existir, consumindo um seq do workspace.
func seedRow(ctx context.Context, tx pgx.Tx, tenant, ws, kind, id, board, parent, scope, rk string, data map[string]any) error {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM resources WHERE tenant_id=$1 AND id=$2)`, tenant, id).Scan(&exists); err != nil || exists {
		return err
	}
	var seq int64
	if err := tx.QueryRow(ctx, `UPDATE workspace_seq SET last=last+1 WHERE tenant_id=$1 AND workspace_id=$2 RETURNING last`, tenant, ws).Scan(&seq); err != nil {
		return err
	}
	now := nowUS()
	data["external_refs"], data["extensions"] = []any{}, map[string]any{}
	_, err := tx.Exec(ctx, insertSQL, tenant, kind, id, ws, nilIfEmpty(board), nilIfEmpty(parent), nil, scope, rk, ckOf(now), "akanban-host",
		"prn-seed", 1, seq, now, now, nil, data)
	return err
}

// writeSeedConfig grava a config da suíte de conformidade (0600) se AKANBAN_SEED_CONFIG_OUT estiver definido.
func (s *Server) writeSeedConfig(r *SeedResult) error {
	if s.cfg.SeedConfigOut == "" {
		return nil
	}
	cl := map[string]any{}
	for n, c := range r.Clients {
		cl[n] = map[string]string{"client_id": c.ID, "client_secret": c.Secret}
	}
	b, err := json.MarshalIndent(map[string]any{"base_url": s.cfg.BaseURL, "token_endpoint": s.cfg.BaseURL + "/oauth/token",
		"clients": cl, "webhook_receiver": map[string]string{"listen": "127.0.0.1:0", "public_url": ""}}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.cfg.SeedConfigOut, b, 0o600)
}

var _ = time.Now
