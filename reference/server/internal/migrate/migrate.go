// Package migrate aplica migrations SQL embutidas (NNNN_nome.up.sql / .down.sql).
package migrate

import (
	"context"
	"embed"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed sql/*.sql
var files embed.FS

const lockID = 7342001

// versions lista as versões presentes, ordenadas.
// O quê: lê nomes embutidos. Onde: Up e Down.
func versions() ([]int, error) {
	ents, err := files.ReadDir("sql")
	if err != nil {
		return nil, err
	}
	var out []int
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".up.sql") {
			continue
		}
		n, err := strconv.Atoi(strings.SplitN(e.Name(), "_", 2)[0])
		if err != nil {
			return nil, fmt.Errorf("migration %s: %w", e.Name(), err)
		}
		out = append(out, n)
	}
	sort.Ints(out)
	return out, nil
}

// find devolve o conteúdo do arquivo da versão v e direção dir ("up"/"down").
func find(v int, dir string) (string, error) {
	pre := fmt.Sprintf("%04d_", v)
	ents, _ := files.ReadDir("sql")
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), pre) && strings.HasSuffix(e.Name(), "."+dir+".sql") {
			b, err := files.ReadFile("sql/" + e.Name())
			return string(b), err
		}
	}
	return "", fmt.Errorf("migration %d %s ausente", v, dir)
}

// Up aplica todas as migrations pendentes, sob advisory lock, cada uma em transação.
// O quê: migra o esquema. Onde: boot do servidor (AKANBAN_AUTO_MIGRATE) e testes.
func Up(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", lockID); err != nil {
		return err
	}
	defer func() { _, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", lockID) }()
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	vs, err := versions()
	if err != nil {
		return err
	}
	for _, v := range vs {
		var n int
		if err := conn.QueryRow(ctx, "SELECT count(*) FROM schema_migrations WHERE version=$1", v).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		if err := apply(ctx, conn.Conn(), v, "up"); err != nil {
			return err
		}
	}
	return nil
}

// Down reverte as últimas steps migrations aplicadas (mais nova primeiro).
// O quê: rollback de esquema. Onde: teste de migration reversível.
func Down(ctx context.Context, pool *pgxpool.Pool, steps int) error {
	rows, err := pool.Query(ctx, "SELECT version FROM schema_migrations ORDER BY version DESC LIMIT $1", steps)
	if err != nil {
		return err
	}
	var vs []int
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return err
		}
		vs = append(vs, v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	for _, v := range vs {
		if err := apply(ctx, conn.Conn(), v, "down"); err != nil {
			return err
		}
	}
	return nil
}
