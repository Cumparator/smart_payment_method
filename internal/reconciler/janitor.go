package reconciler

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/clock"
	"github.com/Cumparator/smart_payment_method/internal/store"
)

// StaleAttemptStore atomically moves abandoned attempts and payments into the
// reconciler queue.
type StaleAttemptStore interface {
	RequeueStaleClaims(ctx context.Context, staleBefore, nextRunAt time.Time, limit int) (int, error)
	MoveStaleAttemptsToReconciliation(ctx context.Context, staleBefore, nextRunAt time.Time, limit int) (int, error)
}

var _ StaleAttemptStore = (*store.DB)(nil)

// JanitorConfig controls how aggressively the service looks for crashed workers.
type JanitorConfig struct {
	PollInterval time.Duration
	StaleAfter   time.Duration
	BatchSize    int
}

func (c JanitorConfig) withDefaults() JanitorConfig {
	if c.PollInterval <= 0 {
		c.PollInterval = 30 * time.Second
	}
	if c.StaleAfter <= 0 {
		c.StaleAfter = time.Minute
	}
	if c.BatchSize <= 0 {
		c.BatchSize = 100
	}
	return c
}

// Janitor finds old STARTED attempts and places them in RECONCILING. It never
// treats an abandoned request as a decline because the channel may have charged.
type Janitor struct {
	store StaleAttemptStore
	clock clock.Clock
	cfg   JanitorConfig
	log   *slog.Logger
}

func NewJanitor(st StaleAttemptStore, clk clock.Clock, cfg JanitorConfig, log *slog.Logger) *Janitor {
	if clk == nil {
		clk = clock.Real{}
	}
	if log == nil {
		log = slog.Default()
	}
	return &Janitor{store: st, clock: clk, cfg: cfg.withDefaults(), log: log}
}

// Run scans immediately on startup, then repeats on the configured interval.
func (j *Janitor) Run(ctx context.Context) {
	j.scan(ctx)
	ticker := time.NewTicker(j.cfg.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			j.scan(ctx)
		}
	}
}

// ScanOnce exposes one bounded scan for deterministic tests and manual use.
func (j *Janitor) ScanOnce(ctx context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, min(j.cfg.PollInterval, 5*time.Second))
	defer cancel()
	now := j.clock.Now()
	cutoff := now.Add(-j.cfg.StaleAfter)
	moved, err := j.store.MoveStaleAttemptsToReconciliation(ctx, cutoff, now, j.cfg.BatchSize)
	if err != nil {
		return 0, fmt.Errorf("reconciler: find stale attempts: %w", err)
	}
	if moved > 0 {
		j.log.Warn("зависшие попытки переданы на сверку", "count", moved)
	}
	requeued, err := j.store.RequeueStaleClaims(ctx, cutoff, now, j.cfg.BatchSize)
	if err != nil {
		return moved, fmt.Errorf("reconciler: find stale claims: %w", err)
	}
	if requeued > 0 {
		j.log.Warn("платежи без начатой попытки возвращены в очередь", "count", requeued)
	}
	return moved + requeued, nil
}

func (j *Janitor) scan(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	if _, err := j.ScanOnce(ctx); err != nil && ctx.Err() == nil {
		j.log.Error("уборщик зависших попыток", "err", err)
	}
}
