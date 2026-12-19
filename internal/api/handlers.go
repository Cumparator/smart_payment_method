package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/Cumparator/smart_payment_method/internal/simulator"
	"github.com/Cumparator/smart_payment_method/internal/store"
)

type Backend interface {
	CreatePayment(context.Context, payment.Payment) (payment.Payment, bool, error)
	GetPayment(context.Context, string) (payment.Payment, error)
	ListPayments(context.Context, bool) ([]payment.Payment, error)
	ListChannelOverview(context.Context) ([]store.ChannelOverview, error)
	GetPaymentTimeline(context.Context, string) (store.PaymentTimeline, error)
}

type Handler struct {
	Store          Backend
	SimChans       map[string]*simulator.Channel
	experimentSlot chan struct{}
}

func New(s Backend) *Handler {
	return &Handler{Store: s, experimentSlot: make(chan struct{}, 1)}
}

func (h *Handler) SetSimulators(chans map[string]*simulator.Channel) {
	h.SimChans = chans
}

type createReq struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

func (h *Handler) CreatePayment(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("Idempotency-Key")
	if key == "" {
		http.Error(w, "Idempotency-Key required", http.StatusBadRequest)
		return
	}
	var req createReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	p := payment.Payment{
		ID:             newID(),
		IdempotencyKey: key,
		Amount:         req.Amount,
		Currency:       req.Currency,
		State:          payment.Received,
		NextRunAt:      timeNow(),
	}
	created, exists, err := h.Store.CreatePayment(r.Context(), p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if exists && created.Amount != req.Amount {
		http.Error(w, "idempotency key reused with different amount", http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(created)
}

func (h *Handler) GetPayment(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, err := h.Store.GetPayment(r.Context(), id)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(p)
}

func (h *Handler) ListPayments(w http.ResponseWriter, r *http.Request) {
	payments, err := h.Store.ListPayments(r.Context(), r.URL.Query().Get("reconciliation") == "true")
	if err != nil {
		http.Error(w, "could not load payments", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(payments)
}

// ListChannels returns each channel's state, estimated load, latency, and
// persisted attempt statistics.
func (h *Handler) ListChannels(w http.ResponseWriter, r *http.Request) {
	channels, err := h.Store.ListChannelOverview(r.Context())
	if err != nil {
		http.Error(w, "could not load channels", http.StatusInternalServerError)
		return
	}
	type channelResponse struct {
		store.ChannelOverview
		Down       bool `json:"down"`
		InSchedule bool `json:"in_schedule"`
	}

	now := time.Now()
	response := make([]channelResponse, 0, len(channels))
	for _, item := range channels {
		entry := channelResponse{ChannelOverview: item, InSchedule: true}
		if ch := h.SimChans[item.ID]; ch != nil {
			entry.Down = ch.IsDown()
			entry.InSchedule = ch.InSchedule(now)
		}
		response = append(response, entry)
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		http.Error(w, "could not encode channels", http.StatusInternalServerError)
	}
}

type crashReq struct {
	Down *bool `json:"down"`
}

func (h *Handler) SetChannelCrash(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ch, ok := h.SimChans[id]
	if !ok {
		http.Error(w, "channel not found", http.StatusNotFound)
		return
	}
	var req crashReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Down == nil {
		http.Error(w, "expected down boolean", http.StatusBadRequest)
		return
	}
	ch.SetDown(*req.Down)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"id":   id,
		"down": ch.IsDown(),
	})
}

// helpers
func newID() string { return generateUUID() }
