package app

import (
	"context"
	"math/rand"
	"time"

	"github.com/axuzme/akanban/reference/server/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Run sobe os componentes de fundo do servidor: conexão resiliente ao Postgres (backoff+jitter),
// migrations, seed, worker de webhook e manutenção. Nunca retorna erro fatal por dependência ausente.
// O quê: boot que não depende do banco para ficar vivo (healthz 200 / readyz 503). Onde: cmd/akserver.
func (s *Server) Run(ctx context.Context) {
	if s.cfgErr != "" {
		<-ctx.Done()
		return
	}
	s.connectLoop(ctx)
	if ctx.Err() != nil {
		return
	}
	go s.maintenanceLoop(ctx)
	s.RunWorker(ctx)
}

// connectLoop tenta conectar/migrar/semear até conseguir (backoff exponencial com jitter, teto 30s).
func (s *Server) connectLoop(ctx context.Context) {
	wait := time.Second
	for ctx.Err() == nil {
		if err := s.tryConnect(ctx); err == nil {
			s.log.Info("postgres conectado; servidor pronto")
			return
		} else {
			s.log.Warn("postgres indisponível; nova tentativa", "err", err.Error(), "em", wait.String())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait + time.Duration(rand.Int63n(int64(wait)/2+1))):
		}
		wait = min(wait*2, 30*time.Second)
	}
}

// tryConnect abre o pool, verifica, migra e semeia; só então publica o pool (readyz 200).
func (s *Server) tryConnect(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(cctx, s.cfg.DatabaseURL)
	if err != nil {
		return err
	}
	if err := pool.Ping(cctx); err != nil {
		pool.Close()
		return err
	}
	if s.cfg.AutoMigrate {
		if err := migrate.Up(cctx, pool); err != nil {
			pool.Close()
			return err
		}
	}
	if s.cfg.Seed {
		if err := s.SeedDev(cctx, pool); err != nil {
			pool.Close()
			return err
		}
	}
	s.SetPool(pool)
	return nil
}

// Close encerra o pool (após o shutdown do HTTP e do worker).
func (s *Server) Close() {
	if p := s.Pool(); p != nil {
		p.Close()
	}
}

// maintenanceLoop faz a limpeza periódica: tombstones vencidos, idempotência expirada, buckets ociosos.
func (s *Server) maintenanceLoop(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	g := time.NewTicker(time.Minute)
	defer g.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-g.C:
			s.rl.gc(time.Now())
		case <-t.C:
			if _, err := s.Purge(ctx, time.Now().AddDate(0, 0, -s.cfg.TombstoneDays)); err != nil {
				s.log.Warn("purge falhou", "err", err.Error())
			}
		}
	}
}

// Purge remove tombstones com deleted_at anterior a before (e suas ext_refs), registra purged_upto
// por workspace (base do 410 cursor-expired) e apaga idempotência expirada. Devolve linhas purgadas.
// O quê: retenção §5.9.6/§7.7.4. Onde: manutenção horária e testes.
func (s *Server) Purge(ctx context.Context, before time.Time) (int64, error) {
	db := s.Pool()
	if db == nil {
		return 0, errUnavailable("indisponível")
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `UPDATE workspace_seq w SET purged_upto = GREATEST(w.purged_upto, p.m)
		FROM (SELECT tenant_id, workspace_id, max(seq) AS m FROM resources WHERE deleted_at < $1 GROUP BY 1,2) p
		WHERE w.tenant_id=p.tenant_id AND w.workspace_id=p.workspace_id`, before); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE workspace_seq w SET purged_upto = GREATEST(w.purged_upto, p.m)
		FROM (SELECT tenant_id, workspace_id, max(seq) AS m FROM reorders WHERE at < $1 GROUP BY 1,2) p
		WHERE w.tenant_id=p.tenant_id AND w.workspace_id=p.workspace_id`, before); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM reorders WHERE at < $1`, before); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM ext_refs e USING resources r WHERE r.tenant_id=e.tenant_id AND r.id=e.resource_id AND r.deleted_at < $1`, before); err != nil {
		return 0, err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM resources WHERE deleted_at < $1`, before)
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM idempotency WHERE created_at < now() - make_interval(hours => $1)`, idemRetentionHours); err != nil {
		return 0, err
	}
	return tag.RowsAffected(), tx.Commit(ctx)
}
