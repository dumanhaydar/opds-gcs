// Command opds-gcs serves a Google Cloud Storage bucket as an OPDS catalog.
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

	"github.com/dumanhaydar/opds-gcs/internal/config"
	"github.com/dumanhaydar/opds-gcs/internal/gcs"
	"github.com/dumanhaydar/opds-gcs/internal/server"
)

var version = "dev"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	cfg, err := config.Load(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		log.Error("config", "err", err)
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	backend, err := gcs.New(ctx, cfg.Bucket, cfg.Prefix)
	if err != nil {
		log.Error("gcs", "err", err)
		os.Exit(1)
	}
	defer backend.Close()

	srv := &http.Server{
		Addr: cfg.Addr,
		Handler: server.New(backend, server.Options{
			Title:      cfg.Title,
			BaseURL:    cfg.BaseURL,
			User:       cfg.User,
			Password:   cfg.Password,
			Extensions: cfg.Extensions,
			CacheTTL:   cfg.CacheTTL,
			SearchMax:  cfg.SearchMax,
			Logger:     log,
		}).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()

	log.Info("listening", "addr", cfg.Addr, "bucket", cfg.Bucket,
		"prefix", cfg.Prefix, "auth", cfg.User != "", "version", version)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("serve", "err", err)
		os.Exit(1)
	}
}
