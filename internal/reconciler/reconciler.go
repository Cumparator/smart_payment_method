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

type Channel interface {
	ID() string
	Status(context.Context, string) (channel.StatusResult, error)
	CancelPending(context.Context, string) (channel.StatusResult, error)
}

// Resolve checks the original attempt. A negative lookup only authorizes a
// retry after the provider has atomically closed the key against late charges.
func Resolve(ctx context.Context, ch Channel, key string) (channel.StatusOutcome, error) {
	result, err := ch.Status(ctx, key)
	if err == nil && result.Outcome == channel.StatusNotFound {
		result, err = ch.CancelPending(ctx, key)
	}
	if err != nil {
		return "", err
	}
	switch result.Outcome {
	case channel.StatusApproved, channel.StatusDeclined, channel.StatusCancelled:
		return result.Outcome, nil
	default:
		return "", fmt.Errorf("channel %s: unresolved status %q", ch.ID(), result.Outcome)
	}
}

type ReconciliationStore interface {
	ClaimReconciliation(context.Context, time.Time, time.Duration) (store.ReconciliationClaim, bool, error)
	FinishReconciliation(context.Context, store.ReconciliationClaim, payment.AttemptState, payment.State, time.Time, string) (bool, error)
}

type Reconciler struct {
	store    ReconciliationStore
	channels map[string]Channel
	clock    clock.Clock
	interval time.Duration
	batch    int
	log      *slog.Logger
}

const (
	checkTimeout      = 5 * time.Second
	manualReviewAfter = 5 * time.Minute
)

func New(st ReconciliationStore, channels []Channel, clk clock.Clock, interval time.Duration, batch int, log *slog.Logger) *Reconciler {
	byID := make(map[string]Channel, len(channels))
	for _, ch := range channels {
		byID[ch.ID()] = ch
	}
	return &Reconciler{store: st, channels: byID, clock: clk, interval: interval, batch: batch, log: log}
}

func (r *Reconciler) Run(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		r.scan(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *Reconciler) scan(ctx context.Context) {
	for i := 0; i < r.batch && ctx.Err() == nil; i++ {
		claimCtx, cancel := context.WithTimeout(ctx, checkTimeout)
		claim, found, err := r.store.ClaimReconciliation(claimCtx, r.clock.Now(), 3*checkTimeout)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				r.log.Error("захват платежа на сверку", "err", err)
			}
			return
		}
		if !found {
			return
		}
		if err := r.process(ctx, claim); err != nil && ctx.Err() == nil {
			r.log.Warn("сверка платежа", "payment", claim.Payment.ID, "err", err)
		}
	}
}

func (r *Reconciler) process(ctx context.Context, claim store.ReconciliationClaim) error {
	attempt := claim.Attempt
	ch := r.channels[attempt.ChannelID]
	if attempt.AttemptNo == 0 || ch == nil {
		return r.finish(ctx, claim, "", payment.ManualReview, time.Time{}, "нет попытки или канала для сверки")
	}
	checkCtx, cancel := context.WithTimeout(ctx, checkTimeout)
	outcome, err := Resolve(checkCtx, ch, attempt.ChannelKey())
	cancel()
	if err != nil {
		if r.clock.Now().Sub(attempt.StartedAt) >= manualReviewAfter {
			return r.finish(ctx, claim, "", payment.ManualReview, time.Time{}, "истекло время автоматической сверки")
		}
		return err // reserved until the next eligible check
	}

	switch outcome {
	case channel.StatusApproved:
		return r.finish(ctx, claim, payment.AttemptApproved, payment.Succeeded, time.Time{}, "списание подтверждено сверкой")
	case channel.StatusDeclined:
		return r.finish(ctx, claim, payment.AttemptDeclined, payment.Failed, time.Time{}, "канал подтвердил отказ")
	case channel.StatusCancelled:
		if claim.Payment.AttemptsCount >= payment.MaxAttempts {
			return r.finish(ctx, claim, payment.AttemptCancelled, payment.Failed, time.Time{}, "ключ закрыт, попытки исчерпаны")
		}
		return r.finish(ctx, claim, payment.AttemptCancelled, payment.Received, r.clock.Now(), "ключ закрыт, платёж возвращён в очередь")
	default:
		return fmt.Errorf("unsupported reconciliation outcome %q", outcome)
	}
}

func (r *Reconciler) finish(ctx context.Context, claim store.ReconciliationClaim, attemptTo payment.AttemptState, paymentTo payment.State, nextRunAt time.Time, reason string) error {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	_, err := r.store.FinishReconciliation(ctx, claim, attemptTo, paymentTo, nextRunAt, reason)
	return err
}
