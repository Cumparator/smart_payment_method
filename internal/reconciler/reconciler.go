package reconciler

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/channel"
	"github.com/Cumparator/smart_payment_method/internal/clock"
	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/Cumparator/smart_payment_method/internal/store"
)

// ReconciliationStore is the persistence required to claim and resolve an
// ambiguous payment attempt.
type ReconciliationStore interface {
	ClaimReconciliation(context.Context, time.Duration) (store.ReconciliationJob, bool, error)
	ResolveReconciliation(context.Context, store.ReconciliationJob, payment.AttemptState, payment.State, time.Time, string) (bool, error)
}

var _ ReconciliationStore = (*store.DB)(nil)

// ReconcilerConfig controls polling and the time for which a claimed job is
// protected from another reconciler instance.
type ReconcilerConfig struct {
	PollInterval time.Duration
	ClaimLease   time.Duration
	Timeout      time.Duration
}

func (c ReconcilerConfig) withDefaults() ReconcilerConfig {
	if c.PollInterval <= 0 {
		c.PollInterval = 5 * time.Second
	}
	if c.ClaimLease <= 0 {
		c.ClaimLease = 30 * time.Second
	}
	if c.Timeout <= 0 {
		c.Timeout = 10 * time.Second
	}
	return c
}

// Reconciler checks the provider's final status for payments that cannot be
// safely retried yet.
type Reconciler struct {
	store    ReconciliationStore
	channels map[string]channel.PaymentChannel
	clock    clock.Clock
	cfg      ReconcilerConfig
	log      *slog.Logger
}

func NewReconciler(st ReconciliationStore, channels []channel.PaymentChannel, clk clock.Clock, cfg ReconcilerConfig, log *slog.Logger) *Reconciler {
	if clk == nil {
		clk = clock.Real{}
	}
	if log == nil {
		log = slog.Default()
	}
	byID := make(map[string]channel.PaymentChannel, len(channels))
	for _, ch := range channels {
		if ch != nil {
			byID[ch.ID()] = ch
		}
	}
	return &Reconciler{store: st, channels: byID, clock: clk, cfg: cfg.withDefaults(), log: log}
}

// Run drains ready jobs on startup and polls again when the queue is empty.
func (r *Reconciler) Run(ctx context.Context) {
	ticker := time.NewTicker(r.cfg.PollInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		did, err := r.ProcessOne(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			r.log.Error("сверка платежа", "err", err)
		}
		if did && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// ProcessOne claims and reconciles one due UNKNOWN attempt. It returns false
// when no job is ready.
func (r *Reconciler) ProcessOne(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, r.cfg.Timeout)
	defer cancel()
	job, found, err := r.store.ClaimReconciliation(ctx, r.cfg.ClaimLease)
	if err != nil {
		return false, fmt.Errorf("reconciler: claim payment: %w", err)
	}
	if !found {
		return false, nil
	}

	ch := r.channels[job.Attempt.ChannelID]
	if ch == nil {
		return true, r.manualReview(ctx, job, "канал попытки недоступен для сверки")
	}
	key := job.Attempt.ChannelKey()
	status, err := ch.Status(ctx, key)
	if ctx.Err() != nil {
		// Leave the leased job unresolved. Another process can pick it up after
		// the lease expires; a shutdown must not turn a transient cancel into a
		// manual-review decision.
		return true, ctx.Err()
	}
	if err != nil {
		return true, r.manualReview(ctx, job, "не удалось получить статус канала: "+err.Error())
	}

	switch status.Outcome {
	case channel.StatusApproved:
		return true, r.resolve(ctx, job, payment.AttemptApproved, payment.Succeeded, time.Time{}, "канал подтвердил списание")
	case channel.StatusDeclined:
		return true, r.resolve(ctx, job, payment.AttemptDeclined, payment.Failed, time.Time{}, "канал подтвердил отказ")
	case channel.StatusNotFound:
		cancelResult, err := ch.Cancel(ctx, key)
		if ctx.Err() != nil {
			return true, ctx.Err()
		}
		if err != nil {
			return true, r.manualReview(ctx, job, "не удалось отменить попытку, не найденную каналом: "+err.Error())
		}
		if !cancelResult.Confirmed {
			return true, r.manualReview(ctx, job, "канал не подтвердил отмену ненайденной попытки")
		}
		return true, r.resolve(ctx, job, payment.AttemptCancelled, payment.Received, r.clock.Now(), "канал не нашёл и подтвердил отмену попытки; платёж возвращён в очередь")
	default:
		return true, r.manualReview(ctx, job, fmt.Sprintf("канал вернул неразрешимый статус %q", status.Outcome))
	}
}

func (r *Reconciler) manualReview(ctx context.Context, job store.ReconciliationJob, reason string) error {
	return r.resolve(ctx, job, "", payment.ManualReview, time.Time{}, reason)
}

func (r *Reconciler) resolve(ctx context.Context, job store.ReconciliationJob, attemptTo payment.AttemptState, paymentTo payment.State, nextRunAt time.Time, reason string) error {
	resolved, err := r.store.ResolveReconciliation(ctx, job, attemptTo, paymentTo, nextRunAt, reason)
	if err != nil {
		return fmt.Errorf("reconciler: resolve payment %s: %w", job.Payment.ID, err)
	}
	if resolved {
		r.log.Info("платёж после сверки переведён", "payment", job.Payment.ID, "attempt", job.Attempt.AttemptNo, "state", paymentTo)
	}
	return nil
}
