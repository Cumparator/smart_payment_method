package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/explain"
	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/Cumparator/smart_payment_method/internal/store"
)

type timelineAttempt struct {
	AttemptNo  int                  `json:"attempt_no"`
	ChannelID  string               `json:"channel_id"`
	State      payment.AttemptState `json:"state"`
	StartedAt  time.Time            `json:"started_at"`
	FinishedAt *time.Time           `json:"finished_at,omitempty"`
}

// timelineEntry — одна запись истории: смена статуса (type "state") или
// решение маршрутизатора перед попыткой (type "decision").
type timelineEntry struct {
	At   time.Time `json:"at"`
	Type string    `json:"type"`

	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
	Reason string `json:"reason,omitempty"`

	AttemptNo   int             `json:"attempt_no,omitempty"`
	Strategy    string          `json:"strategy,omitempty"`
	ChannelID   string          `json:"channel_id,omitempty"`
	Explanation string          `json:"explanation,omitempty"`
	Decision    json.RawMessage `json:"decision,omitempty"`
}

type timelineResponse struct {
	Payment  payment.Payment   `json:"payment"`
	Attempts []timelineAttempt `json:"attempts"`
	Timeline []timelineEntry   `json:"timeline"`
}

// GetPaymentTimeline returns the payment, its attempts, and one chronological
// list of state changes and routing decisions with a readable explanation.
func (h *Handler) GetPaymentTimeline(w http.ResponseWriter, r *http.Request) {
	tl, err := h.Store.GetPaymentTimeline(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrPaymentNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "could not load payment timeline", http.StatusInternalServerError)
		return
	}

	resp := timelineResponse{
		Payment:  tl.Payment,
		Attempts: make([]timelineAttempt, 0, len(tl.Attempts)),
		Timeline: make([]timelineEntry, 0, len(tl.Events)+len(tl.Decisions)),
	}
	for _, a := range tl.Attempts {
		resp.Attempts = append(resp.Attempts, timelineAttempt{
			AttemptNo: a.AttemptNo, ChannelID: a.ChannelID, State: a.State,
			StartedAt: a.StartedAt, FinishedAt: a.FinishedAt,
		})
	}
	for _, e := range tl.Events {
		resp.Timeline = append(resp.Timeline, timelineEntry{
			At: e.At, Type: "state", From: e.From, To: string(e.To), Reason: e.Reason,
		})
	}
	for _, d := range tl.Decisions {
		var chosen struct {
			Chosen string `json:"chosen"`
		}
		_ = json.Unmarshal(d.Decision, &chosen)
		resp.Timeline = append(resp.Timeline, timelineEntry{
			At: d.At, Type: "decision", AttemptNo: d.AttemptNo, Strategy: d.Strategy, ChannelID: chosen.Chosen,
			Explanation: explain.Phrase(d.Strategy, d.Decision), Decision: d.Decision,
		})
	}
	// При равном времени смена статуса идёт раньше решения: решение принимается,
	// когда платёж уже взят в работу.
	sort.SliceStable(resp.Timeline, func(i, j int) bool { return resp.Timeline[i].At.Before(resp.Timeline[j].At) })

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		http.Error(w, "could not encode payment timeline", http.StatusInternalServerError)
	}
}
