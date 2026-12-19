package api

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/Cumparator/smart_payment_method/internal/store"
)

func (f fakeBackend) ListPayments(context.Context, bool) ([]payment.Payment, error) {
	return []payment.Payment{}, f.err
}

type fakeBackend struct {
	channels []store.ChannelOverview
	timeline store.PaymentTimeline
	err      error
}

func (f fakeBackend) CreatePayment(context.Context, payment.Payment) (payment.Payment, bool, error) {
	return payment.Payment{}, false, nil
}

func (f fakeBackend) GetPayment(context.Context, string) (payment.Payment, error) {
	return payment.Payment{}, nil
}

func (f fakeBackend) ListChannelOverview(context.Context) ([]store.ChannelOverview, error) {
	return f.channels, f.err
}

func (f fakeBackend) GetPaymentTimeline(context.Context, string) (store.PaymentTimeline, error) {
	return f.timeline, f.err
}

func TestListChannels(t *testing.T) {
	h := New(fakeBackend{channels: []store.ChannelOverview{{
		ID: "ch-a", Name: "Банк A", Status: "OPEN", Enabled: true,
		Load: 0.5, LatencyMS: 250,
		Stats: store.ChannelStats{Attempts: 4, Approved: 2, Declined: 1, ChannelError: 1, InFlight: 1},
	}}})
	recorder := httptest.NewRecorder()
	h.ListChannels(recorder, httptest.NewRequest("GET", "/channels", nil))

	if recorder.Code != 200 {
		t.Fatalf("status = %d, want 200: %s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", got)
	}
	for _, part := range []string{`"id":"ch-a"`, `"status":"OPEN"`, `"load":0.5`, `"latency_ms":250`, `"approved":2`, `"in_flight":1`} {
		if !strings.Contains(recorder.Body.String(), part) {
			t.Fatalf("response %s missing %s", recorder.Body.String(), part)
		}
	}
}

func TestListChannelsStoreError(t *testing.T) {
	h := New(fakeBackend{err: errors.New("database offline")})
	recorder := httptest.NewRecorder()
	h.ListChannels(recorder, httptest.NewRequest("GET", "/channels", nil))
	if recorder.Code != 500 {
		t.Fatalf("status = %d, want 500", recorder.Code)
	}
}
