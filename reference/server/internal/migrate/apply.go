package migrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// apply executa o SQL da versão v/dir numa transação e atualiza schema_migrations.
// O quê: aplica ou desfaz uma migration atomicamente. Onde: Up e Down.
func apply(ctx context.Context, c *pgx.Conn, v int, dir string) error {
	sqlText, err := find(v, dir)
	if err != nil {
		return err
	}
	tx, err := c.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, sqlText); err != nil {
		return fmt.Errorf("migration %d %s: %w", v, dir, err)
	}
	if dir == "up" {
		_, err = tx.Exec(ctx, "INSERT INTO schema_migrations (version) VALUES ($1)", v)
	} else {
		_, err = tx.Exec(ctx, "DELETE FROM schema_migrations WHERE version=$1", v)
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
