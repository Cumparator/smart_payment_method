package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/payment"
)

var oldQueueTime = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)

func claimTestPayment(t *testing.T, db *DB) payment.Payment {
	t.Helper()
	ctx := context.Background()
	id := newUUID(t)
	_, _, err := db.CreatePayment(ctx, payment.Payment{
		ID: id, IdempotencyKey: "claim-" + id, Amount: 100, Currency: "RUB",
		State: payment.Received, NextRunAt: oldQueueTime,
	})
	if err != nil {
		t.Fatal(err)
	}
	p, ok, err := db.ClaimPaymentFor(ctx, time.Now(), time.Hour)
	if err != nil || !ok || p.ID != id {
		t.Fatalf("ClaimPaymentFor = %s, %v, %v; want %s", p.ID, ok, err, id)
	}
	return p
}

func TestJanitorLeavesActiveAttemptForWorker(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	p := claimTestPayment(t, db)
	a, err := db.StartClaimedAttempt(ctx, p, "ch_balanced", nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	cutoff := a.StartedAt.Add(time.Millisecond)

	if _, err := db.MoveStaleAttemptsToReconciliation(ctx, cutoff, time.Now(), 100); err != nil {
		t.Fatal(err)
	}
	completed, err := db.CompleteAttempt(ctx, Completion{
		PaymentID: p.ID, AttemptNo: a.AttemptNo,
		AttemptTo: payment.AttemptApproved, PaymentTo: payment.Succeeded,
	})
	if err != nil || !completed {
		t.Fatalf("CompleteAttempt after scan = %v, %v, want saved approval", completed, err)
	}
}

func TestJanitorRecoversUnstartedClaimAndFencesOldWorker(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	p := claimTestPayment(t, db)
	cutoff := p.UpdatedAt.Add(time.Millisecond)
	if _, err := db.RequeueStaleClaims(ctx, cutoff, time.Now(), 1000); err != nil {
		t.Fatal(err)
	}
	current, err := db.GetPayment(ctx, p.ID)
	if err != nil || current.State != payment.Processing {
		t.Fatalf("active claim = %+v, %v", current, err)
	}

	if _, err := db.Pool.Exec(ctx, "UPDATE payments SET next_run_at = $1 WHERE id = $2", oldQueueTime, p.ID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if _, err := db.RequeueStaleClaims(ctx, cutoff, now, 1000); err != nil {
		t.Fatal(err)
	}
	current, err = db.GetPayment(ctx, p.ID)
	if err != nil || current.State != payment.Received || current.AttemptsCount != 0 || !current.NextRunAt.Equal(now) {
		t.Fatalf("recovered payment = %+v, %v", current, err)
	}

	// Give this payment priority over unrelated fixtures in the shared test DB.
	if _, err := db.Pool.Exec(ctx, "UPDATE payments SET next_run_at = $1 WHERE id = $2", oldQueueTime, p.ID); err != nil {
		t.Fatal(err)
	}
	again, ok, err := db.ClaimPaymentFor(ctx, now, time.Hour)
	if err != nil || !ok || again.ID != p.ID {
		t.Fatalf("reclaim = %+v, %v, %v", again, ok, err)
	}

	if _, err := db.StartClaimedAttempt(ctx, p, "ch_balanced", nil, time.Hour); !errors.Is(err, ErrStateChanged) {
		t.Fatalf("old worker start: %v, want ErrStateChanged", err)
	}
	if ok, err := db.TransitionClaimedPayment(ctx, p, payment.Failed, time.Time{}, "old worker"); err != nil || ok {
		t.Fatalf("old worker finish = %v, %v", ok, err)
	}
	if _, err := db.StartClaimedAttempt(ctx, again, "ch_balanced", nil, time.Hour); err != nil {
		t.Fatalf("new worker start: %v", err)
	}
}

func TestJanitorSkipsLockedPaymentAndProcessesOtherAttempts(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	lockedID, freeID := newPayment(t, db), newPayment(t, db)
	cutoff := time.Date(1998, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, id := range []string{lockedID, freeID} {
		if _, err := db.StartAttempt(ctx, id, "ch_balanced"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, "UPDATE attempts SET started_at = $1 WHERE payment_id = $2", cutoff, id); err != nil {
			t.Fatal(err)
		}
	}
	lock, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(ctx)
	if _, err := lock.Exec(ctx, "SELECT id FROM payments WHERE id = $1 FOR UPDATE", lockedID); err != nil {
		t.Fatal(err)
	}

	scanCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if _, err := db.MoveStaleAttemptsToReconciliation(scanCtx, cutoff, time.Now(), 100); err != nil {
		t.Fatalf("scan blocked by a locked payment: %v", err)
	}
	for id, want := range map[string]payment.State{lockedID: payment.Processing, freeID: payment.Reconciling} {
		p, err := db.GetPayment(ctx, id)
		if err != nil || p.State != want {
			t.Fatalf("payment %s = %s, %v; want %s", id, p.State, err, want)
		}
	}
	if _, err := lock.Exec(ctx, "UPDATE attempts SET started_at = clock_timestamp() WHERE payment_id = $1", lockedID); err != nil {
		t.Fatal(err)
	}
	if err := lock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}
