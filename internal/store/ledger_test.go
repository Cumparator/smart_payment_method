package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/channel"
	"github.com/Cumparator/smart_payment_method/internal/clock"
	"github.com/Cumparator/smart_payment_method/internal/simulator"
)

func TestLedgerChargeOnce(t *testing.T) {
	dsn := os.Getenv("SPM_DATABASE_URL")
	if dsn == "" {
		t.Skip("SPM_DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	l := NewLedger(db)
	key := "ledger-test:" + time.Now().Format(time.RFC3339Nano)

	first, err := l.Charge(ctx, simulator.Entry{ChannelID: "test", Key: key, Amount: 100, At: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	second, err := l.Charge(ctx, simulator.Entry{ChannelID: "test", Key: key, Amount: 500, At: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if second.Amount != first.Amount {
		t.Fatalf("amount changed: %d -> %d", first.Amount, second.Amount)
	}
	e, err := l.Cancel(ctx, "test", key, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if e.Status != simulator.Cancelled {
		t.Fatalf("status %s", e.Status)
	}
}

func TestChannelDecisionsSurviveSimulatorRestart(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	ledger := NewLedger(db)
	clk := clock.Real{}
	key := newUUID(t)
	cfg := simulator.Config{ID: "reconciliation-test", DeclineRate: 1}
	first, err := simulator.New(cfg, ledger, clk)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := first.Charge(ctx, key, 100, "RUB"); err != nil || got.Outcome != channel.Declined {
		t.Fatalf("first response: %+v, %v", got, err)
	}

	cfg.DeclineRate = 0 // a later process could have different settings
	restarted, err := simulator.New(cfg, NewLedger(db), clk)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := restarted.Status(ctx, key); err != nil || got.Outcome != channel.StatusDeclined {
		t.Fatalf("persisted status: %+v, %v", got, err)
	}
	if got, err := restarted.Charge(ctx, key, 100, "RUB"); err != nil || got.Outcome != channel.Declined {
		t.Fatalf("repeat with the same key: %+v, %v", got, err)
	}

	voidKey := newUUID(t)
	if got, err := first.CancelPending(ctx, voidKey); err != nil || got.Outcome != channel.StatusCancelled {
		t.Fatalf("close unused key: %+v, %v", got, err)
	}
	if got, err := restarted.Charge(ctx, voidKey, 100, "RUB"); err != nil || got.Outcome != channel.Declined {
		t.Fatalf("late charge: %+v, %v", got, err)
	}

	chargedKey := newUUID(t)
	if got, err := restarted.Charge(ctx, chargedKey, 100, "RUB"); err != nil || got.Outcome != channel.Approved {
		t.Fatalf("charge: %+v, %v", got, err)
	}
	if got, err := first.CancelPending(ctx, chargedKey); err != nil || got.Outcome != channel.StatusApproved {
		t.Fatalf("closing a charged key must preserve its debit: %+v, %v", got, err)
	}
}
