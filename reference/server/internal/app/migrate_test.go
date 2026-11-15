package app_test

import (
	"context"
	"testing"

	"github.com/axuzme/akanban/reference/server/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

// tableCount conta tabelas do schema public.
func tableCount(t *testing.T, p *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := p.QueryRow(context.Background(), `SELECT count(*) FROM information_schema.tables WHERE table_schema='public' AND table_name <> 'schema_migrations'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestMigrationsUpDownUp: up cria o schema, down remove tudo, up de novo funciona (reversível e idempotente).
func TestMigrationsUpDownUp(t *testing.T) {
	p, err := pgxpool.New(context.Background(), newDB(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx := context.Background()
	if err := migrate.Up(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := migrate.Up(ctx, p); err != nil {
		t.Fatalf("up repetido deve ser no-op: %v", err)
	}
	if n := tableCount(t, p); n < 9 {
		t.Fatalf("tabelas após up: %d", n)
	}
	if err := migrate.Down(ctx, p, 100); err != nil {
		t.Fatal(err)
	}
	if n := tableCount(t, p); n != 0 {
		t.Fatalf("down deixou %d tabelas", n)
	}
	if err := migrate.Up(ctx, p); err != nil {
		t.Fatalf("up após down: %v", err)
	}
	if n := tableCount(t, p); n < 9 {
		t.Fatalf("tabelas após re-up: %d", n)
	}
}

// scopeOf lê o escopo de ordenação de um recurso.
func scopeOf(t *testing.T, p *pgxpool.Pool, id string) string {
	t.Helper()
	var s string
	if err := p.QueryRow(context.Background(), `SELECT scope FROM resources WHERE id=$1`, id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// hasTable informa se a tabela existe no schema public.
func hasTable(t *testing.T, p *pgxpool.Pool, name string) bool {
	t.Helper()
	var n int
	if err := p.QueryRow(context.Background(), `SELECT count(*) FROM information_schema.tables WHERE table_schema='public' AND table_name=$1`, name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

// TestMigration0002: tabela reorders (feed op:reorder) e escopo de cards (board,coluna) sem o pai — up e down com dados.
func TestMigration0002(t *testing.T) {
	ctx := context.Background()
	p, err := pgxpool.New(ctx, newDB(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := migrate.Up(ctx, p); err != nil {
		t.Fatal(err)
	}
	if !hasTable(t, p, "reorders") {
		t.Fatal("reorders ausente após up")
	}
	ins := `INSERT INTO resources (tenant_id,kind,id,workspace_id,board_id,parent_id,column_id,scope,rank,ck,version,seq,created_at,updated_at,data)
		VALUES ('t','card',$1,'w','b1',$2,'c1',$3,'V','k',1,1,now(),now(),'{}')`
	if _, err := p.Exec(ctx, ins, "k-filho", "k-pai", "card:b1:c1"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exec(ctx, ins, "k-raiz", nil, "card:b1:c1"); err != nil {
		t.Fatal(err)
	}
	if err := migrate.Down(ctx, p, 2); err != nil { // 0003 e 0002
		t.Fatalf("down 0002: %v", err)
	}
	if hasTable(t, p, "reorders") || !hasTable(t, p, "resources") {
		t.Fatal("down 0002 deve remover reorders e manter o esquema base")
	}
	if got := scopeOf(t, p, "k-filho"); got != "card:b1:c1:k-pai" {
		t.Errorf("escopo antigo do subcard: %q", got)
	}
	if got := scopeOf(t, p, "k-raiz"); got != "card:b1:c1:" {
		t.Errorf("escopo antigo da raiz: %q", got)
	}
	if err := migrate.Up(ctx, p); err != nil {
		t.Fatalf("up após down: %v", err)
	}
	for _, id := range []string{"k-filho", "k-raiz"} {
		if got := scopeOf(t, p, id); got != "card:b1:c1" {
			t.Errorf("escopo novo de %s: %q", id, got)
		}
	}
	if !hasTable(t, p, "reorders") {
		t.Fatal("reorders ausente após re-up")
	}
}

// revType devolve o tipo da coluna reorders.order_revision.
func revType(t *testing.T, p *pgxpool.Pool) string {
	t.Helper()
	var ty string
	if err := p.QueryRow(context.Background(), `SELECT data_type FROM information_schema.columns WHERE table_name='reorders' AND column_name='order_revision'`).Scan(&ty); err != nil {
		t.Fatal(err)
	}
	return ty
}

// TestMigration0003: order_revision vira string opaca (text) no feed e o contador legado some do data das colunas;
// down volta ao tipo inteiro (reversível) e up de novo funciona.
func TestMigration0003(t *testing.T) {
	ctx := context.Background()
	p, err := pgxpool.New(ctx, newDB(t))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := migrate.Up(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got := revType(t, p); got != "text" {
		t.Fatalf("order_revision de reorders deve ser text, veio %s", got)
	}
	if _, err := p.Exec(ctx, `INSERT INTO reorders (tenant_id,workspace_id,seq,board_id,column_id,ordered_ids,order_revision,at)
		VALUES ('t','w',1,'b','c','[]','e3b0c44298fc1c149afbf4c8996fb924',now())`); err != nil {
		t.Fatalf("revisão opaca deve ser aceita: %v", err)
	}
	if err := migrate.Down(ctx, p, 1); err != nil {
		t.Fatalf("down 0003: %v", err)
	}
	if got := revType(t, p); got != "integer" {
		t.Fatalf("down 0003 volta a integer, veio %s", got)
	}
	if _, err := p.Exec(ctx, `INSERT INTO resources (tenant_id,kind,id,workspace_id,board_id,scope,rank,ck,version,seq,created_at,updated_at,data)
		VALUES ('t','column','col-legado','w','b1','column:b1','V','k',1,1,now(),now(),'{"order_revision":7,"name":"x"}')`); err != nil {
		t.Fatal(err)
	}
	if err := migrate.Up(ctx, p); err != nil {
		t.Fatalf("up após down: %v", err)
	}
	var has bool
	if err := p.QueryRow(ctx, `SELECT data ? 'order_revision' FROM resources WHERE id='col-legado'`).Scan(&has); err != nil {
		t.Fatal(err)
	}
	if has {
		t.Error("o contador legado order_revision deve ser removido do data das colunas")
	}
}
