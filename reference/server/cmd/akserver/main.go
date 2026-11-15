// Comando akserver: servidor de referência do akanban (L3).
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/axuzme/akanban/reference/server/internal/app"
)

// main sobe o HTTP imediatamente (healthz/readyz) e deixa conexão com o Postgres, migrations,
// seed e worker rodando em segundo plano com retry. Encerra com SIGINT/SIGTERM de forma graciosa.
func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg := app.FromEnv()
	srv := app.New(cfg, log)
	hs := &http.Server{Addr: cfg.Addr, Handler: srv, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	bgDone := make(chan struct{})
	go func() { srv.Run(ctx); close(bgDone) }()
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	log.Info("akserver iniciado", "addr", cfg.Addr)
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("http", "err", err.Error())
		}
	case <-ctx.Done():
		log.Info("encerrando (SIGTERM)")
	}
	sctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := hs.Shutdown(sctx); err != nil {
		log.Error("shutdown http", "err", err.Error())
	}
	stop()
	<-bgDone
	srv.Close()
	log.Info("encerrado")
}
