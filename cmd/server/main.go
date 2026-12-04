// Command server — HTTP API, воркеры и сверщик в одном процессе.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/api"
	"github.com/Cumparator/smart_payment_method/internal/clock"
	"github.com/Cumparator/smart_payment_method/internal/config"
	"github.com/Cumparator/smart_payment_method/internal/health"
	"github.com/Cumparator/smart_payment_method/internal/reconciler"
	"github.com/Cumparator/smart_payment_method/internal/router"
	"github.com/Cumparator/smart_payment_method/internal/store"
	"github.com/Cumparator/smart_payment_method/internal/strategy"
	"github.com/Cumparator/smart_payment_method/internal/worker"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}

	var level slog.Level
	if err := level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		level = slog.LevelInfo
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, cfg, log); err != nil {
		log.Error("server", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	db, err := store.New(ctx, cfg.Database)
	if err != nil {
		return err
	}
	defer db.Close()

	records, err := db.ListChannels(ctx)
	if err != nil {
		return err
	}
	// Очередь событий закрывается после остановки воркеров (defer ниже выполнится
	// раньше): доводя взятые платежи, они ещё могут сменить предохранитель.
	events := newEventLog(db, log)
	go events.Run()
	defer events.Close()

	clk := clock.Real{}
	registry := health.New(health.DefaultWindow, health.WithBreaker(health.BreakerConfig{}), health.WithClock(clk),
		health.OnStateChange(events.Add))
	charging, checking, err := runtimeChannels(records, store.NewLedger(db), clk, registry)
	if err != nil {
		return err
	}

	listener, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	background, cancel := context.WithCancel(ctx)

	janitor := reconciler.NewJanitor(db, clk, reconciler.JanitorConfig{
		PollInterval: cfg.ReconcilerInterval, StaleAfter: cfg.StaleAttemptAfter, BatchSize: cfg.ReconcilerBatchSize,
	}, log)
	checker := reconciler.New(db, checking, clk, cfg.ReconcilerInterval, cfg.ReconcilerBatchSize, log)
	var strat strategy.Strategy = strategy.DefaultExpectedCost()
	if cfg.Strategy == "cheapest" {
		strat = strategy.Cheapest{}
	}
	routing := router.NewRepository(db, clk, strat).WithHealth(registry)
	payments := worker.New(db, routing, charging, clk, worker.Config{
		Workers: cfg.Workers, ChargeTimeout: cfg.ChargeTimeout, PersistTimeout: cfg.PersistTimeout, ReconcileDelay: cfg.ReconcileDelay,
	}, log).WithHealth(registry, health.NewRetryBudget(0, 0, 0))

	var workers sync.WaitGroup
	for _, serve := range []func(context.Context){janitor.Run, checker.Run, payments.Run} {
		workers.Go(func() { serve(background) })
	}
	defer func() { cancel(); workers.Wait() }()

	h := api.New(db)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("POST /payments", h.CreatePayment)
	mux.HandleFunc("GET /payments/{id}", h.GetPayment)

	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second}
	serving := make(chan error, 1)
	log.Info("workers started", "workers", cfg.Workers, "strategy", strat.Name(), "channels", len(charging))
	log.Info("listening", "addr", listener.Addr())
	go func() { serving <- server.Serve(listener) }()
	select {
	case err := <-serving:
		return err
	case <-ctx.Done():
		cutoff, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if err := server.Shutdown(cutoff); err != nil {
			server.Close()
			return fmt.Errorf("shutdown HTTP: %w", err)
		}
		if err := <-serving; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
