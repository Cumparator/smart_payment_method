package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/Cumparator/smart_payment_method/internal/simulator"
	"github.com/Cumparator/smart_payment_method/internal/store"
)

type Backend interface {
	CreatePayment(context.Context, payment.Payment) (payment.Payment, bool, error)
	GetPayment(context.Context, string) (payment.Payment, error)
	ListChannelOverview(context.Context) ([]store.ChannelOverview, error)
	GetPaymentTimeline(context.Context, string) (store.PaymentTimeline, error)
}

type Handler struct {
	Store    Backend
	SimChans map[string]*simulator.Channel
}

func New(s Backend) *Handler { return &Handler{Store: s} }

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

// ListChannels returns each channel's state, estimated load, latency, and
// persisted attempt statistics.
func (h *Handler) ListChannels(w http.ResponseWriter, r *http.Request) {
	channels, err := h.Store.ListChannelOverview(r.Context())
	if err != nil {
		http.Error(w, "could not load channels", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(channels); err != nil {
		http.Error(w, "could not encode channels", http.StatusInternalServerError)
	}
}

type crashReq struct {
	Down bool `json:"down"`
}

func (h *Handler) SetChannelCrash(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ch, ok := h.SimChans[id]
	if !ok {
		http.Error(w, "channel not found", http.StatusNotFound)
		return
	}
	var req crashReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	ch.SetDown(req.Down)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"id":   id,
		"down": ch.IsDown(),
	})
}

// helpers
func newID() string { return generateUUID() }
