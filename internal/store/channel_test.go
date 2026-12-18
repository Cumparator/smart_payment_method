package store

import (
	"context"
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/payment"
)

func TestListChannelOverview(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	channelID := "test-" + newUUID(t)
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO channels (id, name, is_enabled, avg_latency_ms, config)
		VALUES ($1, 'Test channel', TRUE, 500, '{"rps_limit":2}')`, channelID); err != nil {
		t.Fatal(err)
	}
	paymentID := newPayment(t, db)
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `DELETE FROM channel_events WHERE channel_id = $1`, channelID)
		_, _ = db.Pool.Exec(context.Background(), `DELETE FROM attempts WHERE channel_id = $1`, channelID)
		_, _ = db.Pool.Exec(context.Background(), `DELETE FROM payments WHERE id = $1`, paymentID)
		_, _ = db.Pool.Exec(context.Background(), `DELETE FROM channels WHERE id = $1`, channelID)
	})
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO channel_events (channel_id, from_state, to_state, details)
		VALUES ($1, 'CLOSED', 'OPEN', '{}')`, channelID); err != nil {
		t.Fatal(err)
	}
	first, err := db.StartAttempt(ctx, paymentID, channelID)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := db.SetAttemptState(ctx, paymentID, first.AttemptNo, payment.AttemptStarted, payment.AttemptApproved); err != nil || !ok {
		t.Fatalf("approve first attempt: ok=%v err=%v", ok, err)
	}
	second, err := db.StartAttempt(ctx, paymentID, channelID)
	if err != nil {
		t.Fatal(err)
	}

	overview := func() ChannelOverview {
		t.Helper()
		channels, err := db.ListChannelOverview(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, ch := range channels {
			if ch.ID == channelID {
				return ch
			}
		}
		t.Fatalf("channel %q not present in overview", channelID)
		return ChannelOverview{}
	}
	ch := overview()
	if ch.Status != "OPEN" || !ch.Enabled || ch.LatencyMS != 500 ||
		ch.Stats.Attempts != 2 || ch.Stats.Approved != 1 || ch.Stats.Started != 1 ||
		ch.Stats.InFlight != 1 || math.Abs(ch.Load-1) > 1e-9 {
		t.Fatalf("channel overview = %+v", ch)
	}

	if ok, err := db.SetAttemptState(ctx, paymentID, second.AttemptNo, payment.AttemptStarted, payment.AttemptUnknown); err != nil || !ok {
		t.Fatalf("mark attempt unknown: ok=%v err=%v", ok, err)
	}
	if ok, err := db.TransitionStatus(ctx, paymentID, payment.Processing, payment.Reconciling, "test"); err != nil || !ok {
		t.Fatalf("move to reconciliation: ok=%v err=%v", ok, err)
	}
	if ch = overview(); ch.Stats.Unknown != 1 || ch.Stats.InFlight != 1 {
		t.Fatalf("reconciling payment: channel overview = %+v", ch)
	}

	if ok, err := db.TransitionStatus(ctx, paymentID, payment.Reconciling, payment.ManualReview, "test"); err != nil || !ok {
		t.Fatalf("move to manual review: ok=%v err=%v", ok, err)
	}
	if ch = overview(); ch.Stats.Unknown != 1 || ch.Stats.InFlight != 0 || ch.Load != 0 {
		t.Fatalf("payment under manual review: channel overview = %+v", ch)
	}
}

func TestRecordChannelEvent(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	channelID := "event-test-" + newUUID(t)
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `DELETE FROM channel_events WHERE channel_id = $1`, channelID)
	})
	at := time.Now().UTC().Truncate(time.Microsecond)

	if err := db.RecordChannelEvent(ctx, ChannelEvent{ChannelID: channelID, From: "CLOSED", To: "OPEN", Reason: "5 ошибок подряд", At: at}); err != nil {
		t.Fatal(err)
	}
	var from, to string
	var details []byte
	var got time.Time
	if err := db.Pool.QueryRow(ctx,
		`SELECT from_state, to_state, details, at FROM channel_events WHERE channel_id = $1`, channelID,
	).Scan(&from, &to, &details, &got); err != nil {
		t.Fatal(err)
	}
	var d map[string]string
	if err := json.Unmarshal(details, &d); err != nil {
		t.Fatal(err)
	}
	if from != "CLOSED" || to != "OPEN" || d["reason"] != "5 ошибок подряд" || !got.Equal(at) {
		t.Fatalf("got %s→%s %v at %v", from, to, d, got)
	}
}
