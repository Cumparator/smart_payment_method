package reconciler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/clock"
)

type janitorStore struct {
	calls       int
	staleBefore time.Time
	nextRunAt   time.Time
	limit       int
	moved       int
	err         error
	onCall      func()
}

func (s *janitorStore) MoveStaleAttemptsToReconciliation(_ context.Context, staleBefore, nextRunAt time.Time, limit int) (int, error) {
	s.calls++
	s.staleBefore = staleBefore
	s.nextRunAt = nextRunAt
	s.limit = limit
	if s.onCall != nil {
		s.onCall()
	}
	return s.moved, s.err
}

func (s *janitorStore) RequeueStaleClaims(ctx context.Context, _, _ time.Time, _ int) (int, error) {
	return 0, ctx.Err()
}

func TestJanitorScanOnceUsesAgeAndBatchLimit(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	st := &janitorStore{moved: 2}
	j := NewJanitor(st, clock.NewVirtual(now), JanitorConfig{
		PollInterval: time.Minute,
		StaleAfter:   45 * time.Second,
		BatchSize:    7,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	moved, err := j.ScanOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if moved != 2 || st.calls != 1 {
		t.Fatalf("moved=%d calls=%d, want 2/1", moved, st.calls)
	}
	if want := now.Add(-45 * time.Second); !st.staleBefore.Equal(want) {
		t.Errorf("staleBefore=%v, want %v", st.staleBefore, want)
	}
	if !st.nextRunAt.Equal(now) || st.limit != 7 {
		t.Errorf("nextRunAt=%v limit=%d, want %v/7", st.nextRunAt, st.limit, now)
	}
}

func TestJanitorRunScansImmediately(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	st := &janitorStore{onCall: cancel}
	j := NewJanitor(st, clock.Real{}, JanitorConfig{PollInterval: time.Hour}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	j.Run(ctx)
	if st.calls != 1 {
		t.Fatalf("calls=%d, want immediate scan", st.calls)
	}
}

func TestJanitorUsesDefaults(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	st := &janitorStore{}
	j := NewJanitor(st, clock.NewVirtual(now), JanitorConfig{}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	if _, err := j.ScanOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if want := now.Add(-time.Minute); !st.staleBefore.Equal(want) {
		t.Errorf("default staleBefore=%v, want %v", st.staleBefore, want)
	}
	if st.limit != 100 {
		t.Errorf("default batch size=%d, want 100", st.limit)
	}
}

func TestJanitorScanOnceReturnsStoreError(t *testing.T) {
	wantErr := errors.New("database unavailable")
	j := NewJanitor(&janitorStore{err: wantErr}, clock.Real{}, JanitorConfig{}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	if _, err := j.ScanOnce(context.Background()); !errors.Is(err, wantErr) {
		t.Fatalf("err=%v, want wrapped store error", err)
	}
}
