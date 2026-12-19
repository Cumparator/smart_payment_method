package store

import (
	"context"
	"errors"
	"testing"

	"github.com/Cumparator/smart_payment_method/internal/payment"
)

func TestGetPaymentTimeline(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	id := newPayment(t, db) // PROCESSING

	dec := &RoutingDecision{Strategy: "cheapest", Details: []byte(`{"chosen":"ch_balanced"}`)}
	a, err := db.StartAttemptWithDecision(ctx, id, "ch_balanced", dec)
	if err != nil {
		t.Fatal(err)
	}
	done, err := db.CompleteAttempt(ctx, Completion{
		PaymentID: id, AttemptNo: a.AttemptNo,
		AttemptTo: payment.AttemptApproved, PaymentTo: payment.Succeeded, Reason: "списано",
	})
	if err != nil || !done {
		t.Fatalf("complete attempt: done=%v err=%v", done, err)
	}

	tl, err := db.GetPaymentTimeline(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if tl.Payment.ID != id || tl.Payment.State != payment.Succeeded {
		t.Fatalf("payment = %s %s", tl.Payment.ID, tl.Payment.State)
	}
	if len(tl.Attempts) != 1 || tl.Attempts[0].ChannelID != "ch_balanced" || tl.Attempts[0].State != payment.AttemptApproved {
		t.Fatalf("attempts = %+v", tl.Attempts)
	}
	if len(tl.Decisions) != 1 || tl.Decisions[0].AttemptNo != 1 || tl.Decisions[0].Strategy != "cheapest" {
		t.Fatalf("decisions = %+v", tl.Decisions)
	}
	last := tl.Events[len(tl.Events)-1]
	if last.From != string(payment.Processing) || last.To != payment.Succeeded || last.Reason != "списано" {
		t.Fatalf("last event = %+v", last)
	}
	for i := 1; i < len(tl.Events); i++ {
		if tl.Events[i].At.Before(tl.Events[i-1].At) {
			t.Fatalf("events out of order: %+v", tl.Events)
		}
	}
}

func TestGetPaymentTimelineNotFound(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	for _, id := range []string{newUUID(t), "not-a-uuid"} {
		if _, err := db.GetPaymentTimeline(ctx, id); !errors.Is(err, ErrPaymentNotFound) {
			t.Fatalf("GetPaymentTimeline(%q) err = %v, want ErrPaymentNotFound", id, err)
		}
	}
}
