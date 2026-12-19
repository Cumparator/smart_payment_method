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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	listener, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		slog.Error("listen", "err", err)
		os.Exit(1)
	}
	if err := run(ctx, cfg, listener, slog.Default()); err != nil {
		slog.Error("server", "err", err)
		os.Exit(1)
	}
}

// run поднимает API, воркеры, уборщик и сверщик и работает до отмены ctx.
// При остановке сервер перестаёт принимать запросы, воркеры доводят уже взятые
// платежи, и только потом run возвращается.
func run(ctx context.Context, cfg config.Config, listener net.Listener, log *slog.Logger) error {
	defer listener.Close()
	db, err := store.New(ctx, cfg.Database)
	if err != nil {
		return fmt.Errorf("db: %w", err)
	}
	defer db.Close()

	strat, err := strategy.ByName(cfg.Strategy)
	if err != nil {
		return err
	}

	// Журнал событий закрывается после остановки воркеров (defer ниже выполнится
	// раньше): доводя взятые платежи, они ещё могут сменить предохранитель.
	events := newEventLog(db, log)
	go events.Run()
	defer events.Close()

	clk := clock.Real{}
	registry := health.New(health.DefaultWindow,
		health.WithBreaker(health.BreakerConfig{}), health.WithClock(clk), health.OnStateChange(events.Add))
	channels, simChans, err := buildSimulatorChannels(ctx, db, registry)
	if err != nil {
		return fmt.Errorf("channels: %w", err)
	}

	// Роутер и воркер получают один и тот же реестр: иначе роутер выбирал бы
	// каналы, в которые воркер не пускает.
	routing := router.NewRepository(db, clk, strat).WithHealth(registry)
	payments := worker.New(db, routing, channels, clk, worker.Config{Workers: cfg.Workers}, log).
		WithHealth(registry, health.NewRetryBudget(0, 0, 0))
	janitor := reconciler.NewJanitor(db, clk, reconciler.JanitorConfig{
		PollInterval: cfg.ReconcilerInterval,
		StaleAfter:   cfg.StaleAttemptAfter,
		BatchSize:    cfg.ReconcilerBatchSize,
	}, log)
	paymentReconciler := reconciler.NewReconciler(db, channels, clk, reconciler.ReconcilerConfig{
		PollInterval: cfg.ReconcilerInterval,
	}, log)

	background, cancel := context.WithCancel(context.WithoutCancel(ctx))
	var wg sync.WaitGroup
	for _, serve := range []func(context.Context){payments.Run, janitor.Run, paymentReconciler.Run} {
		wg.Go(func() { serve(background) })
	}
	defer func() {
		cancel()
		wg.Wait()
	}()

	h := api.New(db)
	h.SetSimulators(simChans)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /payments", h.ListPayments)
	mux.HandleFunc("POST /experiments/run", h.RunExperiment)
	mux.HandleFunc("POST /payments", h.CreatePayment)
	mux.HandleFunc("GET /payments/{id}", h.GetPayment)
	mux.HandleFunc("GET /payments/{id}/timeline", h.GetPaymentTimeline)
	mux.HandleFunc("GET /channels", h.ListChannels)
	mux.HandleFunc("POST /channels/{id}/crash", h.SetChannelCrash)

	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	serving := make(chan error, 1)
	go func() { serving <- server.Serve(listener) }()
	log.Info("listening", "addr", listener.Addr().String(), "workers", cfg.Workers,
		"strategy", strat.Name(), "channels", len(channels))

	select {
	case err := <-serving:
		return err
	case <-ctx.Done():
	}
	log.Info("остановка: ждём завершения обработки")
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelShutdown()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown HTTP: %w", err)
	}
	if err := <-serving; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
