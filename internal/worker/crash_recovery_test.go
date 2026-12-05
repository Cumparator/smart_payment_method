package worker

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/channel"
	"github.com/Cumparator/smart_payment_method/internal/clock"
	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/Cumparator/smart_payment_method/internal/reconciler"
	"github.com/Cumparator/smart_payment_method/internal/simulator"
	"github.com/Cumparator/smart_payment_method/internal/store"
)

const crashPaymentAmount int64 = 125_700

// TestCrashAfterChargeHelper is run in a separate test process. It leaves the
// database attempt STARTED after the simulated channel has charged, then waits
// so the parent can kill the process at the critical crash boundary.
func TestCrashAfterChargeHelper(t *testing.T) {
	if os.Getenv("SPM_CRASH_HELPER") != "1" {
		return
	}
	ctx := context.Background()
	db, err := store.New(ctx, os.Getenv("SPM_DATABASE_URL"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	channelID := os.Getenv("SPM_CRASH_CHANNEL_ID")
	paymentID := os.Getenv("SPM_CRASH_PAYMENT_ID")
	ch, err := simulator.New(simulator.Config{ID: channelID, Seed: 17}, store.NewLedger(db), clock.Real{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	result, err := ch.Charge(ctx, paymentID+":1", crashPaymentAmount, "RUB")
	if err != nil || result.Outcome != channel.Approved {
		fmt.Fprintf(os.Stderr, "charge result=%+v err=%v\n", result, err)
		os.Exit(2)
	}
	fmt.Fprintln(os.Stdout, "CHARGED")
	select {}
}

func TestCrashAfterChannelChargeDoesNotChargeTwice(t *testing.T) {
	dsn := os.Getenv("SPM_DATABASE_URL")
	if dsn == "" {
		t.Skip("SPM_DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := store.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	paymentID := crashTestUUID(t)
	channelID := "crash-" + paymentID
	_, _, err = db.CreatePayment(ctx, payment.Payment{
		ID: paymentID, IdempotencyKey: "crash-" + paymentID, Amount: crashPaymentAmount,
		Currency: "RUB", State: payment.Processing, NextRunAt: time.Now().Add(-time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.StartAttempt(ctx, paymentID, channelID); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashAfterChargeHelper$")
	cmd.Env = append(os.Environ(),
		"SPM_CRASH_HELPER=1",
		"SPM_CRASH_CHANNEL_ID="+channelID,
		"SPM_CRASH_PAYMENT_ID="+paymentID,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	processAlive := true
	t.Cleanup(func() {
		if processAlive {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})

	charged := make(chan bool, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if strings.TrimSpace(scanner.Text()) == "CHARGED" {
				charged <- true
				return
			}
		}
		charged <- false
	}()
	select {
	case ok := <-charged:
		if !ok {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			processAlive = false
			t.Fatalf("helper exited before charging: %s", stderr.String())
		}
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		processAlive = false
		t.Fatalf("helper did not charge in time: %s", stderr.String())
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("kill helper: %v", err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("helper exited normally; expected it to be killed after charge")
	}
	processAlive = false

	crashedPayment, err := db.GetPayment(ctx, paymentID)
	if err != nil || crashedPayment.State != payment.Processing {
		t.Fatalf("after crash payment state = %s err=%v, want PROCESSING", crashedPayment.State, err)
	}
	crashedAttempts, err := db.ListAttempts(ctx, paymentID)
	if err != nil || len(crashedAttempts) != 1 || crashedAttempts[0].State != payment.AttemptStarted {
		t.Fatalf("after crash attempts = %+v err=%v, want one STARTED", crashedAttempts, err)
	}

	staleSince := time.Date(-4000, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := db.Pool.Exec(ctx, "UPDATE attempts SET started_at = $1 WHERE payment_id = $2", staleSince, paymentID); err != nil {
		t.Fatal(err)
	}
	if moved, err := db.MoveStaleAttemptsToReconciliation(ctx, time.Now(), staleSince, 1); err != nil || moved != 1 {
		t.Fatalf("janitor moved %d attempts, err=%v; want 1", moved, err)
	}
	ch, err := simulator.New(simulator.Config{ID: channelID, Seed: 17}, store.NewLedger(db), clock.Real{})
	if err != nil {
		t.Fatal(err)
	}
	r := reconciler.NewReconciler(db, []channel.PaymentChannel{ch}, clock.Real{}, reconciler.ReconcilerConfig{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	did, err := r.ProcessOne(ctx)
	if err != nil || !did {
		t.Fatalf("reconcile after restart = %v, %v; want true, nil", did, err)
	}

	finalPayment, err := db.GetPayment(ctx, paymentID)
	if err != nil || finalPayment.State != payment.Succeeded {
		t.Fatalf("after reconciliation payment state = %s err=%v, want SUCCEEDED", finalPayment.State, err)
	}
	finalAttempts, err := db.ListAttempts(ctx, paymentID)
	if err != nil || len(finalAttempts) != 1 || finalAttempts[0].State != payment.AttemptApproved {
		t.Fatalf("after reconciliation attempts = %+v err=%v, want one APPROVED", finalAttempts, err)
	}
	entries, err := store.NewLedger(db).Entries(ctx, channelID)
	if err != nil {
		t.Fatal(err)
	}
	chargedCount := 0
	var chargedTotal int64
	for _, entry := range entries {
		if entry.Status == simulator.Charged {
			chargedCount++
			chargedTotal += entry.Amount
		}
	}
	if chargedCount != 1 || chargedTotal != crashPaymentAmount {
		t.Fatalf("after restart ledger has %d charges totaling %d, want one charge of %d", chargedCount, chargedTotal, crashPaymentAmount)
	}
}

func crashTestUUID(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
