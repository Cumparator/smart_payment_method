package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/Cumparator/smart_payment_method/migrations"
	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestServerProcess(t *testing.T) {
	if os.Getenv("SPM_TEST_SERVER_PROCESS") != "1" {
		return
	}
	main()
}

func TestPaymentSurvivesProcessRestart(t *testing.T) {
	db, dsn := isolatedServerDB(t)
	ctx := context.Background()
	client := &http.Client{Timeout: time.Second}
	configureChannel := func(latency int, config string) {
		t.Helper()
		_, err := db.ExecContext(ctx, `
            UPDATE channels SET is_enabled = (id = 'ch_balanced'),
                avg_latency_ms = $1, config = $2::jsonb`, latency, config)
		if err != nil {
			t.Fatal(err)
		}
	}
	configureChannel(0, `{"success_rate":1}`)
	endpoint, stop := launchServer(t, dsn)
	normal := submitPayment(t, client, endpoint)
	waitForSuccess(t, client, endpoint, normal.ID)
	stop()

	configureChannel(0, `{"timeout_rate":1,"timeout_charge_rate":1}`)
	endpoint, stop = launchServer(t, dsn)
	timeout := submitPayment(t, client, endpoint)
	waitForSuccess(t, client, endpoint, timeout.ID)
	stop()
	assertReconciledOnce(t, db, timeout.ID)

	// The provider records the debit immediately and delays its response.
	// Kill the server while the attempt is still STARTED, before it can persist
	// a response or report a timeout to the reconciler.
	configureChannel(10_000, `{"success_rate":1}`)
	endpoint, stop = launchServer(t, dsn)
	interrupted := submitPayment(t, client, endpoint)
	waitFor(t, 1500*time.Millisecond, "persisted debit with an in-flight attempt", func() bool {
		var found bool
		err := db.QueryRowContext(ctx, `
            SELECT EXISTS (
                SELECT 1 FROM attempts a JOIN channel_ledger l ON l.channel_key = a.channel_key
                WHERE a.payment_id = $1 AND a.state = 'STARTED' AND l.status = 'CHARGED'
            )`, interrupted.ID).Scan(&found)
		return err == nil && found
	})
	stop()

	endpoint, _ = launchServer(t, dsn)
	waitForSuccess(t, client, endpoint, interrupted.ID)
	assertReconciledOnce(t, db, interrupted.ID)
}

func assertReconciledOnce(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	var debits, reconciled, attempts int
	err := db.QueryRow(`
        SELECT (SELECT count(*) FROM channel_ledger WHERE channel_key LIKE $1::text || ':%' AND status = 'CHARGED'),
               (SELECT count(*) FROM payment_events WHERE payment_id = $1::uuid
                   AND from_state = 'RECONCILING' AND to_state = 'SUCCEEDED'),
               (SELECT count(*) FROM attempts WHERE payment_id = $1::uuid)`, id).Scan(&debits, &reconciled, &attempts)
	if err != nil || debits != 1 || reconciled != 1 || attempts != 1 {
		t.Fatalf("debits=%d reconciliation=%d attempts=%d err=%v; want 1/1/1/nil", debits, reconciled, attempts, err)
	}
}

func isolatedServerDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	dsn := os.Getenv("SPM_DATABASE_URL")
	if dsn == "" {
		t.Skip("SPM_DATABASE_URL not set")
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	name := "spm_server_" + strings.ToLower(rand.Text())
	schema := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Error(err)
		}
	})
	uri, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := uri.Query()
	q.Set("search_path", name)
	uri.RawQuery = q.Encode()
	db, err := sql.Open("pgx", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	migrationDB, err := sql.Open("pgx", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	defer migrationDB.Close()
	provider, err := migrations.NewProvider(migrationDB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(context.Background()); err != nil {
		t.Fatal(err)
	}
	return db, uri.String()
}

func launchServer(t *testing.T, dsn string) (string, func()) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestServerProcess$")
	cmd.Env = append(os.Environ(),
		"SPM_TEST_SERVER_PROCESS=1", "SPM_DATABASE_URL="+dsn, "SPM_ADDR=127.0.0.1:0",
		"SPM_WORKERS=1", "SPM_CHARGE_TIMEOUT=2s", "SPM_WORKER_PERSIST_TIMEOUT=750ms",
		"SPM_RECONCILER_POLL_INTERVAL=30ms", "SPM_RECONCILE_DELAY=30ms", "SPM_STALE_ATTEMPT_AGE=50ms",
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cmd.Process.Kill()
		cmd.Wait()
	}
	t.Cleanup(stop)

	ready := make(chan string, 1)
	go func() {
		defer close(ready)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if _, addr, ok := strings.Cut(scanner.Text(), "msg=listening addr="); ok {
				ready <- "http://" + strings.TrimSpace(addr)
			}
		}
	}()
	select {
	case addr := <-ready:
		if addr != "" {
			return addr, stop
		}
		t.Fatal("server stopped before listening")
	case <-time.After(5 * time.Second):
		t.Fatal("server did not start listening")
	}
	return "", stop
}

func submitPayment(t *testing.T, client *http.Client, endpoint string) payment.Payment {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, endpoint+"/payments", strings.NewReader(`{"amount":12345,"currency":"RUB"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", rand.Text())
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var p payment.Payment
	if err := json.NewDecoder(res.Body).Decode(&p); err != nil || p.ID == "" || res.StatusCode != http.StatusOK {
		t.Fatalf("POST /payments: status=%d payment=%+v err=%v", res.StatusCode, p, err)
	}
	return p
}

func waitForSuccess(t *testing.T, client *http.Client, endpoint, id string) {
	t.Helper()
	waitFor(t, 12*time.Second, "payment "+id+" to reach SUCCEEDED", func() bool {
		res, err := client.Get(endpoint + "/payments/" + id)
		if err != nil {
			return false
		}
		defer res.Body.Close()
		var p payment.Payment
		if err := json.NewDecoder(res.Body).Decode(&p); err != nil {
			return false
		}
		if p.State.IsFinal() && p.State != payment.Succeeded {
			t.Fatalf("payment %s ended in %s", id, p.State)
		}
		return p.State == payment.Succeeded
	})
}

func waitFor(t *testing.T, timeout time.Duration, condition string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ready() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", condition)
}
