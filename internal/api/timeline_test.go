package api

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/Cumparator/smart_payment_method/internal/store"
)

func TestGetPaymentTimeline(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	finished := t0.Add(2 * time.Second)
	h := New(fakeBackend{timeline: store.PaymentTimeline{
		Payment: payment.Payment{ID: "p1", Amount: 10000, Currency: "RUB", State: payment.Succeeded},
		Events: []store.PaymentEvent{
			{To: payment.Received, At: t0},
			{From: "RECEIVED", To: payment.Processing, At: t0.Add(time.Second)},
			{From: "PROCESSING", To: payment.Succeeded, Reason: "списано", At: finished},
		},
		Attempts: []payment.Attempt{{PaymentID: "p1", AttemptNo: 1, ChannelID: "ch_b",
			State: payment.AttemptApproved, StartedAt: t0.Add(time.Second), FinishedAt: &finished}},
		Decisions: []store.DecisionRecord{{
			AttemptNo: 1, Strategy: "cheapest", At: t0.Add(time.Second),
			Decision: json.RawMessage(`{"chosen":"ch_b","candidates":[{"channel_id":"ch_b","score":56,"fee":56}],"excluded":[{"channel_id":"ch_a","reason":"breaker_open"}]}`),
		}},
	}})
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/payments/p1/timeline", nil)
	req.SetPathValue("id", "p1")
	h.GetPaymentTimeline(recorder, req)
	if recorder.Code != 200 {
		t.Fatalf("status = %d, want 200: %s", recorder.Code, recorder.Body.String())
	}

	var resp struct {
		Payment  payment.Payment `json:"payment"`
		Attempts []struct {
			AttemptNo int    `json:"attempt_no"`
			ChannelID string `json:"channel_id"`
			State     string `json:"state"`
		} `json:"attempts"`
		Timeline []struct {
			Type        string `json:"type"`
			To          string `json:"to"`
			ChannelID   string `json:"channel_id"`
			Explanation string `json:"explanation"`
		} `json:"timeline"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Payment.ID != "p1" || len(resp.Attempts) != 1 || resp.Attempts[0].State != "APPROVED" {
		t.Fatalf("payment/attempts = %+v / %+v", resp.Payment, resp.Attempts)
	}
	var kinds []string
	for _, e := range resp.Timeline {
		kinds = append(kinds, e.Type+":"+e.To+e.ChannelID)
	}
	want := "state:RECEIVED state:PROCESSING decision:ch_b state:SUCCEEDED"
	if got := strings.Join(kinds, " "); got != want {
		t.Fatalf("timeline order = %q, want %q", got, want)
	}
	if exp := resp.Timeline[2].Explanation; !strings.Contains(exp, "Канал ch_a исключён") || !strings.Contains(exp, "Выбран ch_b") {
		t.Fatalf("explanation = %q", exp)
	}
}

func TestGetPaymentTimelineErrors(t *testing.T) {
	for err, code := range map[error]int{store.ErrPaymentNotFound: 404, errors.New("database offline"): 500} {
		recorder := httptest.NewRecorder()
		New(fakeBackend{err: err}).GetPaymentTimeline(recorder, httptest.NewRequest("GET", "/payments/x/timeline", nil))
		if recorder.Code != code {
			t.Fatalf("%v: status = %d, want %d", err, recorder.Code, code)
		}
	}
}
