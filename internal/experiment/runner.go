package experiment

import (
	"container/heap"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/channel"
	"github.com/Cumparator/smart_payment_method/internal/clock"
	"github.com/Cumparator/smart_payment_method/internal/health"
	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/Cumparator/smart_payment_method/internal/reconciler"
	"github.com/Cumparator/smart_payment_method/internal/simulator"
	"github.com/Cumparator/smart_payment_method/internal/strategy"
)

const ReconcileDelay = 30 * time.Second

type AttemptResult struct {
	No         int
	ChannelID  string
	At         time.Duration
	Outcome    channel.ChargeOutcome
	Latency    time.Duration
	Load       float64
	Conditions simulator.Conditions
}

type PaymentResult struct {
	ID       string
	Amount   int64
	At       time.Duration
	Final    payment.State
	Attempts []AttemptResult

	Reconciled           bool
	ReconciliationChecks int
	ChannelID            string
	Fee                  float64
	Duration             time.Duration // from arrival until final status, including all waiting
}

type Result struct {
	Strategy string
	Seed     int64
	Payments []PaymentResult
	Ledgers  map[string][]simulator.Entry
}

type simChannel struct {
	spec     ChannelSpec
	provider *simulator.Channel
	ledger   *simulator.MemLedger
}

type simulatedPayment struct {
	currency       string
	failedChannels map[string]bool
	result         PaymentResult
}

type run struct {
	strat                strategy.Strategy
	start                time.Time
	clk                  *clock.Virtual
	reg                  *health.Registry
	chans                []*simChannel
	byID                 map[string]*simChannel
	payments             []simulatedPayment
	events               eventQueue
	sequence             uint64
	waiting              []int
	scheduleCheckPending bool
	lastLatency          time.Duration
}

// Run processes arrivals, responses, retries and reconciliation in virtual
// time. Requests occupy channel slots until their response event.
func Run(ctx context.Context, sc Scenario, strat strategy.Strategy, seed int64) (Result, error) {
	if len(sc.Header.Channels) == 0 || sc.Header.Duration <= 0 {
		return Result{}, fmt.Errorf("run: сценарий требует каналы и положительную длительность")
	}
	r := &run{
		strat: strat, start: sc.Header.Start, clk: clock.NewVirtual(sc.Header.Start),
		reg: health.New(health.DefaultWindow), byID: make(map[string]*simChannel),
		payments: make([]simulatedPayment, len(sc.Payments)),
	}
	for _, spec := range sc.Header.Channels {
		if spec.Schedule == "" && spec.ID == ChNightOnly {
			spec.Schedule = "22:00-06:00"
		}
		if err := spec.Validate(); err != nil {
			return Result{}, err
		}
		if _, duplicate := r.byID[spec.ID]; duplicate {
			return Result{}, fmt.Errorf("run: повторяется ID канала %q", spec.ID)
		}
		cfg := spec.SimConfig(seed, r.start)
		// The channel evaluates and records its response at dispatch. Delay
		// only controls the time at which the strategy can observe the result.
		cfg.Sleep = func(ctx context.Context, delay time.Duration) error {
			r.lastLatency = delay
			return ctx.Err()
		}
		ledger := simulator.NewMemLedger()
		provider, err := simulator.New(cfg, ledger, r.clk)
		if err != nil {
			return Result{}, fmt.Errorf("run: канал %s: %w", spec.ID, err)
		}
		ch := &simChannel{spec: spec, provider: provider, ledger: ledger}
		r.chans = append(r.chans, ch)
		r.byID[spec.ID] = ch
		limit := spec.MaxInflight
		if limit == 0 {
			limit = simulator.DefaultMaxInflight
		}
		r.reg.Register(spec.ID, provider.Latency(), limit)
	}

	ids := make(map[string]bool, len(sc.Payments))
	var previous Dur
	for i, p := range sc.Payments {
		if ids[p.ID] || p.ID == "" || p.Amount <= 0 || p.Currency == "" || p.At < previous || p.At >= sc.Header.Duration {
			return Result{}, fmt.Errorf("run: некорректный, повторный или неупорядоченный платёж %q", p.ID)
		}
		ids[p.ID], previous = true, p.At
		r.payments[i] = simulatedPayment{currency: p.Currency, result: PaymentResult{
			ID: p.ID, Amount: p.Amount, At: time.Duration(p.At),
		}}
		r.enqueue(simEvent{at: time.Duration(p.At), kind: routeEvent, payment: i})
	}
	for len(r.events) > 0 {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		next := heap.Pop(&r.events).(simEvent)
		r.clk.Advance(r.start.Add(next.at).Sub(r.clk.Now()))
		switch next.kind {
		case responseEvent:
			r.handleResponse(next)
		case reconcileEvent:
			if err := r.reconcile(ctx, next); err != nil {
				return Result{}, err
			}
		case routeEvent:
			if err := r.route(ctx, next); err != nil {
				return Result{}, err
			}
		case scheduleEvent:
			r.scheduleCheckPending = false
			r.wakeWaiting(next.at)
		}
	}

	res := Result{Strategy: strat.Name(), Seed: seed, Payments: make([]PaymentResult, 0, len(r.payments)), Ledgers: make(map[string][]simulator.Entry)}
	for _, p := range r.payments {
		res.Payments = append(res.Payments, p.result)
	}
	for _, c := range r.chans {
		entries, err := c.ledger.Entries(ctx, c.spec.ID)
		if err != nil {
			return Result{}, err
		}
		res.Ledgers[c.spec.ID] = entries
	}
	return res, nil
}

func (r *run) route(ctx context.Context, e simEvent) error {
	p := &r.payments[e.payment]
	if len(p.result.Attempts) >= payment.MaxAttempts {
		p.finish(e.at, nil)
		return nil
	}
	var candidates []strategy.Candidate
	busy := false
	for _, ch := range r.chans {
		id := ch.spec.ID
		if p.failedChannels[id] {
			continue
		}
		open, err := channel.WithinSchedule(ch.spec.Schedule, r.clk.Now())
		if err != nil {
			return err
		}
		if !open {
			continue
		}
		if r.reg.Unavailable(id) == health.Overloaded {
			busy = true
			continue
		}
		candidates = append(candidates, r.reg.Candidate(id, ch.spec.Tariff()))
	}
	if len(candidates) == 0 {
		if busy {
			r.waiting = append(r.waiting, e.payment)
			if !r.scheduleCheckPending {
				nextMinute := r.clk.Now().Truncate(time.Minute).Add(time.Minute)
				r.enqueue(simEvent{at: nextMinute.Sub(r.start), kind: scheduleEvent})
				r.scheduleCheckPending = true
			}
		} else {
			p.finish(e.at, nil)
		}
		return nil
	}

	choice := strategy.Rank(r.strat, p.result.Amount, candidates)[0]
	ch := r.byID[choice.ChannelID]
	slot, why := r.reg.TryBegin(choice.ChannelID)
	if why != "" {
		return fmt.Errorf("run: канал %s: %s", choice.ChannelID, why)
	}

	no := len(p.result.Attempts) + 1
	key := payment.Attempt{PaymentID: p.result.ID, AttemptNo: no}.ChannelKey()
	conditions := ch.provider.ConditionsAt(r.clk.Now())
	r.lastLatency = 0
	charge, err := ch.provider.Charge(ctx, key, p.result.Amount, p.currency)
	if err != nil {
		slot.Cancel()
		return fmt.Errorf("run: платёж %s: %w", p.result.ID, err)
	}
	p.result.Attempts = append(p.result.Attempts, AttemptResult{
		No: no, ChannelID: choice.ChannelID, At: e.at, Outcome: charge.Outcome,
		Latency: r.lastLatency, Load: choice.Load, Conditions: conditions,
	})
	r.enqueue(simEvent{at: e.at + r.lastLatency, kind: responseEvent, payment: e.payment, slot: slot})
	return nil
}

func (r *run) handleResponse(e simEvent) {
	p := &r.payments[e.payment]
	a := p.result.Attempts[len(p.result.Attempts)-1]
	e.slot.Done(a.Outcome, a.Latency)
	r.wakeWaiting(e.at)
	switch a.Outcome {
	case channel.Approved:
		p.finish(e.at, r.byID[a.ChannelID])
	case channel.ChannelError:
		if p.failedChannels == nil {
			p.failedChannels = make(map[string]bool)
		}
		p.failedChannels[a.ChannelID] = true
		delay := time.Second << (a.No - 1)
		r.enqueue(simEvent{at: e.at + delay, kind: routeEvent, payment: e.payment})
	case channel.Unknown:
		p.result.Reconciled = true
		r.enqueue(simEvent{at: e.at + ReconcileDelay, kind: reconcileEvent, payment: e.payment})
	default:
		p.finish(e.at, nil)
	}
}

func (r *run) reconcile(ctx context.Context, e simEvent) error {
	p := &r.payments[e.payment]
	a := p.result.Attempts[len(p.result.Attempts)-1]
	ch := r.byID[a.ChannelID]
	key := payment.Attempt{PaymentID: p.result.ID, AttemptNo: a.No}.ChannelKey()
	p.result.ReconciliationChecks++
	status, err := reconciler.Resolve(ctx, ch.provider, key)
	if err != nil {
		return fmt.Errorf("run: сверка %s: %w", p.result.ID, err)
	}
	switch status {
	case channel.StatusApproved:
		p.finish(e.at, ch)
	case channel.StatusCancelled:
		r.enqueue(simEvent{at: e.at, kind: routeEvent, payment: e.payment})
	default:
		p.finish(e.at, nil)
	}
	return nil
}

func (p *simulatedPayment) finish(at time.Duration, ch *simChannel) {
	p.result.Duration = at - p.result.At
	p.result.Final = payment.Failed
	if ch != nil {
		p.result.Final = payment.Succeeded
		p.result.ChannelID = ch.spec.ID
		p.result.Fee = ch.spec.Tariff().Fee(p.result.Amount)
	}
}

func (r *run) wakeWaiting(at time.Duration) {
	for _, i := range r.waiting {
		r.enqueue(simEvent{at: at, kind: routeEvent, payment: i})
	}
	r.waiting = r.waiting[:0]
}

func (r *run) enqueue(e simEvent) {
	e.sequence = r.sequence
	r.sequence++
	heap.Push(&r.events, e)
}

type eventKind uint8

const (
	responseEvent eventKind = iota
	reconcileEvent
	scheduleEvent
	routeEvent
)

type simEvent struct {
	at       time.Duration
	kind     eventKind
	payment  int
	sequence uint64
	slot     *health.Slot
}
type eventQueue []simEvent

func (q eventQueue) Len() int { return len(q) }
func (q eventQueue) Less(i, j int) bool {
	if q[i].at != q[j].at {
		return q[i].at < q[j].at
	}
	if q[i].kind != q[j].kind {
		return q[i].kind < q[j].kind
	}
	return q[i].sequence < q[j].sequence
}
func (q eventQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *eventQueue) Push(e any)   { *q = append(*q, e.(simEvent)) }
func (q *eventQueue) Pop() any {
	last := len(*q) - 1
	e := (*q)[last]
	(*q)[last] = simEvent{}
	*q = (*q)[:last]
	return e
}

func (r Result) chargedByPayment() map[string]int {
	out := make(map[string]int)
	for _, entries := range r.Ledgers {
		for _, e := range entries {
			if e.Status == simulator.Charged {
				if i := strings.LastIndexByte(e.Key, ':'); i >= 0 {
					out[e.Key[:i]]++
				}
			}
		}
	}
	return out
}
