package store

import (
	"context"
	"math"
	"testing"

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
	if _, err := db.StartAttempt(ctx, paymentID, channelID); err != nil {
		t.Fatal(err)
	}

	channels, err := db.ListChannelOverview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range channels {
		if ch.ID != channelID {
			continue
		}
		if ch.Status != "OPEN" || !ch.Enabled || ch.LatencyMS != 500 ||
			ch.Stats.Attempts != 2 || ch.Stats.Approved != 1 || ch.Stats.Started != 1 ||
			ch.Stats.InFlight != 1 || math.Abs(ch.Load-1) > 1e-9 {
			t.Fatalf("channel overview = %+v", ch)
		}
		return
	}
	t.Fatalf("channel %q not present in overview", channelID)
}
