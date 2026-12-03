// Command switchyard runs the gateway.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ftzparadevs/switchyard/internal/config"
	"github.com/ftzparadevs/switchyard/internal/server"
)

func main() {
	path := flag.String("config", "config.yaml", "path to the YAML config")
	flag.Parse()
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	cfg, err := config.Load(*path)
	if err != nil {
		log.Error("load config", "err", err)
		os.Exit(1)
	}
	srv, err := server.New(cfg, log)
	if err != nil {
		log.Error("build server", "err", err)
		os.Exit(1)
	}
	hs := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second, // slowloris guard; no WriteTimeout because streams are long
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		log.Info("listening", "addr", cfg.Listen, "providers", len(cfg.Providers), "routes", len(cfg.Routes))
		if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("serve", "err", err)
			os.Exit(1)
		}
	}()
	<-ctx.Done()

	// Kubernetes sends SIGTERM and waits terminationGracePeriodSeconds: let in-flight
	// streams finish instead of cutting users off mid-answer.
	log.Info("shutting down, draining in-flight requests")
	sctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := hs.Shutdown(sctx); err != nil {
		log.Error("shutdown", "err", err)
	}
}
