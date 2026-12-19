package experiment

import (
	"math"
	"sort"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/channel"
	"github.com/Cumparator/smart_payment_method/internal/payment"
)

// Metrics — показатели одного прогона. Деньги — в копейках, время — в секундах.
type Metrics struct {
	Payments    int
	SuccessRate float64 // доля платежей, закрытых как SUCCEEDED

	FeeTotal float64 // комиссия по успешным платежам
	FeeShare float64 // комиссия / сумма успешных платежей

	LatencyMean float64 // длительность платежа от первой попытки до финала, включая сверку
	LatencyP95  float64

	AttemptsMean   float64 // попыток на платёж
	ReconcileShare float64 // доля платежей, хотя бы раз отправленных на сверку

	// Перегрузки: попытки, отправленные в канал сверх его лимита RPS
	// (ChannelSpec.RPSLimit) в пределах одной секунды сценария.
	Overloads int

	// Время восстановления: от конца аварии канала до первой успешной попытки
	// через него. Стратегия, которая канал больше не выбирает, — в Unrecovered.
	Outages      int
	RecoveryMean float64
	Unrecovered  int

	// Корректность учёта: при верной работе обе величины равны нулю.
	DoubleCharges       int // платежей, с которых списано больше одного раза
	ChargedNotSucceeded int // платежей, с которых списано, но они не прошли
}

// Compute считает метрики прогона по сценарию, из которого он получен.
func Compute(sc Scenario, r Result) Metrics {
	m := Metrics{Payments: len(r.Payments)}
	if m.Payments == 0 {
		return m
	}

	charged := r.chargedByPayment()
	var succeeded int
	var succeededAmount int64
	var attempts, reconciled int
	latencies := make([]float64, 0, m.Payments)
	for _, p := range r.Payments {
		if p.Final == payment.Succeeded {
			succeeded++
			succeededAmount += p.Amount
			m.FeeTotal += p.Fee
		}
		attempts += len(p.Attempts)
		if p.Reconciled {
			reconciled++
		}
		latencies = append(latencies, p.Duration.Seconds())

		switch n := charged[p.ID]; {
		case n > 1:
			m.DoubleCharges++
		case n == 1 && p.Final != payment.Succeeded:
			m.ChargedNotSucceeded++
		}
	}

	n := float64(m.Payments)
	m.SuccessRate = float64(succeeded) / n
	if succeededAmount > 0 {
		m.FeeShare = m.FeeTotal / float64(succeededAmount)
	}
	m.AttemptsMean = float64(attempts) / n
	m.ReconcileShare = float64(reconciled) / n
	m.LatencyMean, m.LatencyP95 = meanAndP95(latencies)

	m.Overloads = overloads(sc, r)
	m.Outages, m.RecoveryMean, m.Unrecovered = recovery(sc, r)
	return m
}

func meanAndP95(xs []float64) (mean, p95 float64) {
	var sum float64
	for _, x := range xs {
		sum += x
	}
	sort.Float64s(xs)
	return sum / float64(len(xs)), xs[int(math.Ceil(0.95*float64(len(xs))))-1]
}

// overloads считает попытки сверх лимита RPS канала: в каждую секунду сценария
// канал принимает не больше RPSLimit попыток, остальные — перегрузка.
// Каналы без лимита не учитываются.
func overloads(sc Scenario, r Result) int {
	limits := make(map[string]float64, len(sc.Header.Channels))
	for _, c := range sc.Header.Channels {
		if c.RPSLimit > 0 {
			limits[c.ID] = c.RPSLimit
		}
	}
	if len(limits) == 0 {
		return 0
	}
	type bucket struct {
		channelID string
		second    time.Duration
	}
	perSecond := make(map[bucket]int)
	for _, p := range r.Payments {
		for _, a := range p.Attempts {
			if _, ok := limits[a.ChannelID]; ok {
				perSecond[bucket{a.ChannelID, a.At.Truncate(time.Second)}]++
			}
		}
	}
	var total int
	for b, n := range perSecond {
		if over := n - int(math.Floor(limits[b.channelID])); over > 0 {
			total += over
		}
	}
	return total
}

// recovery считает аварии, закончившиеся до конца сценария, и среднее время
// возврата трафика на восстановленный канал.
func recovery(sc Scenario, r Result) (outages int, mean float64, unrecovered int) {
	var total float64
	var recovered int
	for _, spec := range sc.Header.Channels {
		for _, o := range spec.Outages {
			if time.Duration(o.To) >= time.Duration(sc.Header.Duration) {
				continue
			}
			outages++
			if at, ok := firstApprovedAfter(r, spec.ID, time.Duration(o.To)); ok {
				total += (at - time.Duration(o.To)).Seconds()
				recovered++
			} else {
				unrecovered++
			}
		}
	}
	if recovered > 0 {
		mean = total / float64(recovered)
	}
	return outages, mean, unrecovered
}

func firstApprovedAfter(r Result, channelID string, t time.Duration) (time.Duration, bool) {
	var best time.Duration
	found := false
	for _, p := range r.Payments {
		for _, a := range p.Attempts {
			if a.ChannelID == channelID && a.Outcome == channel.Approved && a.At >= t && (!found || a.At < best) {
				best, found = a.At, true
			}
		}
	}
	return best, found
}
