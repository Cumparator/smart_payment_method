// Command server — HTTP API, воркеры и сверщик в одном процессе.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"

	"github.com/Cumparator/smart_payment_method/internal/api"
	"github.com/Cumparator/smart_payment_method/internal/clock"
	"github.com/Cumparator/smart_payment_method/internal/config"
	"github.com/Cumparator/smart_payment_method/internal/reconciler"
	"github.com/Cumparator/smart_payment_method/internal/store"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}

	level := slog.LevelInfo
	switch cfg.LogLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})))

	db, err := store.New(context.Background(), cfg.Database)
	if err != nil {
		slog.Error("db", "err", err)
		os.Exit(1)
	}
	defer db.Close()

	janitor := reconciler.NewJanitor(db, clock.Real{}, reconciler.JanitorConfig{
		PollInterval: cfg.ReconcilerInterval,
		StaleAfter:   cfg.StaleAttemptAfter,
		BatchSize:    cfg.ReconcilerBatchSize,
	}, slog.Default())
	go janitor.Run(context.Background())

	channels, simChans, err := buildSimulatorChannels(context.Background(), db)
	if err != nil {
		slog.Error("channels", "err", err)
		os.Exit(1)
	}
	paymentReconciler := reconciler.NewReconciler(db, channels, clock.Real{}, reconciler.ReconcilerConfig{
		PollInterval: cfg.ReconcilerInterval,
	}, slog.Default())
	go paymentReconciler.Run(context.Background())

	h := api.New(db)
	h.SetSimulators(simChans)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /payments", h.CreatePayment)
	mux.HandleFunc("GET /payments/{id}", h.GetPayment)
	mux.HandleFunc("GET /channels", h.ListChannels)
	mux.HandleFunc("POST /channels/{id}/crash", h.SetChannelCrash)

	slog.Info("listening", "addr", cfg.Addr)
	if err := http.ListenAndServe(cfg.Addr, mux); err != nil {
		slog.Error("server", "err", err)
		os.Exit(1)
	}
}
