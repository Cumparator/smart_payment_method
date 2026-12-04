package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/payment"
)

func earliestQueueTime(t *testing.T, db *DB) time.Time {
	t.Helper()
	var at time.Time
	err := db.Pool.QueryRow(context.Background(), `
        SELECT LEAST(MIN(next_run_at), clock_timestamp()) - interval '1 second'
        FROM payments WHERE state = 'RECEIVED'`).Scan(&at)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func claimTestPayment(t *testing.T, db *DB) payment.Payment {
	t.Helper()
	ctx := context.Background()
	id := newUUID(t)
	queueAt := earliestQueueTime(t, db)
	_, _, err := db.CreatePayment(ctx, payment.Payment{
		ID: id, IdempotencyKey: "claim-" + id, Amount: 100, Currency: "RUB",
		State: payment.Received, NextRunAt: queueAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	p, ok, err := db.ClaimPaymentFor(ctx, queueAt, time.Hour)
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
	cutoff := time.Date(1997, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := db.Pool.Exec(ctx, "UPDATE attempts SET started_at = $1 WHERE payment_id = $2", cutoff, p.ID); err != nil {
		t.Fatal(err)
	}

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
	cutoff := time.Date(1997, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := db.Pool.Exec(ctx, "UPDATE payments SET updated_at = $1 WHERE id = $2", cutoff, p.ID); err != nil {
		t.Fatal(err)
	}
	p.UpdatedAt = cutoff
	if _, err := db.RequeueStaleClaims(ctx, cutoff, time.Now(), 1000); err != nil {
		t.Fatal(err)
	}
	current, err := db.GetPayment(ctx, p.ID)
	if err != nil || current.State != payment.Processing {
		t.Fatalf("active claim = %+v, %v", current, err)
	}

	if _, err := db.Pool.Exec(ctx, "UPDATE payments SET next_run_at = $1 WHERE id = $2", earliestQueueTime(t, db), p.ID); err != nil {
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
	queueAt := earliestQueueTime(t, db)
	if _, err := db.Pool.Exec(ctx, "UPDATE payments SET next_run_at = $1 WHERE id = $2", queueAt, p.ID); err != nil {
		t.Fatal(err)
	}
	again, ok, err := db.ClaimPaymentFor(ctx, queueAt, time.Hour)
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

func TestExpiredReconciliationClaimCannotFinishNewClaim(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	id := newPayment(t, db)
	attempt, err := db.StartAttempt(ctx, id, "ch_balanced")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(1899, 1, 1, 0, 0, 0, 0, time.UTC)
	claimable, err := db.CompleteAttempt(ctx, Completion{
		PaymentID: id, AttemptNo: attempt.AttemptNo,
		AttemptTo: payment.AttemptUnknown, PaymentTo: payment.Reconciling,
		NextRunAt: at,
	})
	if err != nil || !claimable {
		t.Fatalf("move to reconciliation: %v, %v", claimable, err)
	}

	old, found, err := db.ClaimReconciliation(ctx, at, time.Minute)
	if err != nil || !found || old.Payment.ID != id {
		t.Fatalf("initial claim: %v, %v, %v", old.Payment.ID, found, err)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE payments SET next_run_at = $1 WHERE id = $2", at, id); err != nil {
		t.Fatal(err)
	}
	current, found, err := db.ClaimReconciliation(ctx, at, time.Minute)
	if err != nil || !found || current.Payment.ID != id {
		t.Fatalf("replacement claim: %v, %v, %v", current.Payment.ID, found, err)
	}

	done, err := db.FinishReconciliation(ctx, old, payment.AttemptDeclined, payment.Failed, time.Time{}, "expired claim")
	if err != nil || done {
		t.Fatalf("expired claim finish = %v, %v", done, err)
	}
	done, err = db.FinishReconciliation(ctx, current, payment.AttemptApproved, payment.Succeeded, time.Time{}, "current claim")
	if err != nil || !done {
		t.Fatalf("current claim finish = %v, %v", done, err)
	}
}
