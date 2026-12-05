package reconciler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/channel"
	"github.com/Cumparator/smart_payment_method/internal/clock"
	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/Cumparator/smart_payment_method/internal/store"
)

type reconciliationMemoryStore struct {
	job       store.ReconciliationJob
	available bool
	attemptTo payment.AttemptState
	paymentTo payment.State
	nextRunAt time.Time
	reason    string
}

func (s *reconciliationMemoryStore) ClaimReconciliation(context.Context, time.Duration) (store.ReconciliationJob, bool, error) {
	if !s.available {
		return store.ReconciliationJob{}, false, nil
	}
	s.available = false
	return s.job, true, nil
}

func (s *reconciliationMemoryStore) ResolveReconciliation(_ context.Context, _ store.ReconciliationJob, attemptTo payment.AttemptState, paymentTo payment.State, nextRunAt time.Time, reason string) (bool, error) {
	s.attemptTo, s.paymentTo, s.nextRunAt, s.reason = attemptTo, paymentTo, nextRunAt, reason
	return true, nil
}

type reconciliationChannel struct {
	id        string
	status    channel.StatusResult
	statusErr error
	cancel    channel.CancelResult
	cancelErr error
	calls     []string
}

func (c *reconciliationChannel) ID() string { return c.id }
func (c *reconciliationChannel) Charge(context.Context, string, int64, string) (channel.ChargeResult, error) {
	return channel.ChargeResult{}, nil
}
func (c *reconciliationChannel) Status(_ context.Context, key string) (channel.StatusResult, error) {
	c.calls = append(c.calls, "status:"+key)
	return c.status, c.statusErr
}
func (c *reconciliationChannel) Cancel(_ context.Context, key string) (channel.CancelResult, error) {
	c.calls = append(c.calls, "cancel:"+key)
	return c.cancel, c.cancelErr
}

func reconciliationFixture(status channel.StatusResult, statusErr error) (*Reconciler, *reconciliationMemoryStore, *reconciliationChannel) {
	job := store.ReconciliationJob{
		Payment: payment.Payment{ID: "p1", Amount: 500, State: payment.Reconciling},
		Attempt: payment.Attempt{PaymentID: "p1", AttemptNo: 2, ChannelID: "ch1", State: payment.AttemptUnknown},
	}
	st := &reconciliationMemoryStore{job: job, available: true}
	ch := &reconciliationChannel{id: "ch1", status: status, statusErr: statusErr}
	r := NewReconciler(st, []channel.PaymentChannel{ch}, clock.NewVirtual(time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)), ReconcilerConfig{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return r, st, ch
}

func TestReconcileProviderOutcomes(t *testing.T) {
	tests := []struct {
		name      string
		status    channel.StatusOutcome
		attemptTo payment.AttemptState
		paymentTo payment.State
	}{
		{name: "approved", status: channel.StatusApproved, attemptTo: payment.AttemptApproved, paymentTo: payment.Succeeded},
		{name: "declined", status: channel.StatusDeclined, attemptTo: payment.AttemptDeclined, paymentTo: payment.Failed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, st, ch := reconciliationFixture(channel.StatusResult{Outcome: tc.status}, nil)
			did, err := r.ProcessOne(context.Background())
			if err != nil || !did {
				t.Fatalf("ProcessOne = %v, %v; want true, nil", did, err)
			}
			if st.attemptTo != tc.attemptTo || st.paymentTo != tc.paymentTo {
				t.Fatalf("resolved attempt/payment = %s/%s, want %s/%s", st.attemptTo, st.paymentTo, tc.attemptTo, tc.paymentTo)
			}
			if len(ch.calls) != 1 || ch.calls[0] != "status:p1:2" {
				t.Fatalf("channel calls = %v, want status lookup only", ch.calls)
			}
		})
	}
}

func TestReconcileNotFoundCancelsBeforeRequeue(t *testing.T) {
	r, st, ch := reconciliationFixture(channel.StatusResult{Outcome: channel.StatusNotFound}, nil)
	ch.cancel = channel.CancelResult{Confirmed: true}

	did, err := r.ProcessOne(context.Background())
	if err != nil || !did {
		t.Fatalf("ProcessOne = %v, %v; want true, nil", did, err)
	}
	if st.attemptTo != payment.AttemptCancelled || st.paymentTo != payment.Received {
		t.Fatalf("resolved attempt/payment = %s/%s, want CANCELLED/RECEIVED", st.attemptTo, st.paymentTo)
	}
	if st.nextRunAt.IsZero() {
		t.Fatal("requeued payment must be eligible immediately")
	}
	if len(ch.calls) != 2 || ch.calls[0] != "status:p1:2" || ch.calls[1] != "cancel:p1:2" {
		t.Fatalf("channel calls = %v, want status then cancel", ch.calls)
	}
}

func TestUnresolvedReconciliationGoesToManualReview(t *testing.T) {
	tests := []struct {
		name   string
		status channel.StatusResult
		err    error
		cancel channel.CancelResult
	}{
		{name: "unknown status", status: channel.StatusResult{}},
		{name: "status error", err: errors.New("provider unavailable")},
		{name: "unconfirmed cancellation", status: channel.StatusResult{Outcome: channel.StatusNotFound}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, st, ch := reconciliationFixture(tc.status, tc.err)
			ch.cancel = tc.cancel
			did, err := r.ProcessOne(context.Background())
			if err != nil || !did {
				t.Fatalf("ProcessOne = %v, %v; want true, nil", did, err)
			}
			if st.attemptTo != "" || st.paymentTo != payment.ManualReview {
				t.Fatalf("resolved attempt/payment = %s/%s, want unchanged/ MANUAL_REVIEW", st.attemptTo, st.paymentTo)
			}
		})
	}
}

func TestProcessOneReturnsFalseWhenQueueIsEmpty(t *testing.T) {
	r, _, _ := reconciliationFixture(channel.StatusResult{}, nil)
	_, _, err := r.store.ClaimReconciliation(context.Background(), r.cfg.ClaimLease)
	if err != nil {
		t.Fatal(err)
	}
	did, err := r.ProcessOne(context.Background())
	if err != nil || did {
		t.Fatalf("ProcessOne = %v, %v; want false, nil", did, err)
	}
}
