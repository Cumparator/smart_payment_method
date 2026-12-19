package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/config"
	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/Cumparator/smart_payment_method/internal/strategy"
)

// TestRunProcessesPayments поднимает сервер на настоящем Postgres: платёж,
// принятый через POST /payments, должен уйти воркеру и в канал, а после отмены
// контекста run должен вернуться без ошибки.
func TestRunProcessesPayments(t *testing.T) {
	dsn := os.Getenv("SPM_DATABASE_URL")
	if dsn == "" {
		t.Skip("SPM_DATABASE_URL not set")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		Database:            dsn,
		ReconcilerInterval:  100 * time.Millisecond,
		StaleAttemptAfter:   time.Minute,
		ReconcilerBatchSize: 10,
		Workers:             2,
		Strategy:            strategy.NameExpectedCost,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, listener, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
	t.Cleanup(cancel)

	base := "http://" + listener.Addr().String()
	waitReady(t, base, done)

	req, err := http.NewRequest(http.MethodPost, base+"/payments", bytes.NewBufferString(`{"amount":10000,"currency":"RUB"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Idempotency-Key", "server-test-"+time.Now().Format(time.RFC3339Nano))
	var created payment.Payment
	getJSON(t, req, &created)
	if created.State != payment.Received {
		t.Fatalf("created state = %s, want RECEIVED", created.State)
	}

	// Платёж дошёл до канала, если он ушёл из очереди дальше PROCESSING:
	// в финальное состояние или на сверку после таймаута канала.
	deadline := time.Now().Add(15 * time.Second)
	for {
		req, _ := http.NewRequest(http.MethodGet, base+"/payments/"+created.ID, nil)
		var p payment.Payment
		getJSON(t, req, &p)
		if p.State != payment.Received && p.State != payment.Processing {
			if p.AttemptsCount == 0 {
				t.Fatalf("payment %s reached %s without attempts", p.ID, p.State)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("payment %s is still %s: worker did not process it", p.ID, p.State)
		}
		time.Sleep(100 * time.Millisecond)
	}

	req, _ = http.NewRequest(http.MethodGet, base+"/payments/"+created.ID+"/timeline", nil)
	var tl struct {
		Timeline []struct {
			Type        string `json:"type"`
			Strategy    string `json:"strategy"`
			Explanation string `json:"explanation"`
		} `json:"timeline"`
	}
	getJSON(t, req, &tl)
	decided := false
	for _, e := range tl.Timeline {
		decided = decided || e.Type == "decision" && e.Strategy == strategy.NameExpectedCost && e.Explanation != ""
	}
	if !decided {
		t.Fatalf("timeline has no explained routing decision: %+v", tl.Timeline)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned %v after shutdown", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("run did not stop after context cancellation")
	}
}

func waitReady(t *testing.T, base string, done <-chan error) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		select {
		case err := <-done:
			t.Fatalf("run stopped before serving: %v", err)
		default:
		}
		resp, err := http.Get(base + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not become ready: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func getJSON(t *testing.T, req *http.Request, out any) {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("%s %s: %d %s", req.Method, req.URL.Path, resp.StatusCode, body)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		t.Fatal(err)
	}
}
