package experiment

import (
	"math"
	"testing"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/channel"
	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/Cumparator/smart_payment_method/internal/simulator"
	"github.com/Cumparator/smart_payment_method/internal/strategy"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestComputeBasic(t *testing.T) {
	sc := Scenario{Header: Header{Duration: Dur(time.Hour)}}
	r := Result{
		Payments: []PaymentResult{
			{ID: "p1", Amount: 100_000, Final: payment.Succeeded, Fee: 1_000, Duration: 2 * time.Second,
				Attempts: []AttemptResult{{No: 1}}},
			{ID: "p2", Amount: 300_000, Final: payment.Succeeded, Fee: 2_000, Duration: 4 * time.Second,
				Attempts: []AttemptResult{{No: 1}, {No: 2}}},
			{ID: "p3", Amount: 50_000, Final: payment.Failed, Duration: 40 * time.Second, Reconciled: true,
				Attempts: []AttemptResult{{No: 1}, {No: 2}, {No: 3}}},
			{ID: "p4", Amount: 50_000, Final: payment.Failed, Duration: time.Second,
				Attempts: []AttemptResult{{No: 1}}},
		},
		Ledgers: map[string][]simulator.Entry{
			"A": {
				{Key: "p1:1", Status: simulator.Charged},
				{Key: "p2:2", Status: simulator.Charged},
				{Key: "p2:1", Status: simulator.Cancelled}, // отменённый ключ не считается
			},
		},
	}
	m := Compute(sc, r)

	if m.Payments != 4 || !near(m.SuccessRate, 0.5) {
		t.Fatalf("платежи %d, доля успеха %v", m.Payments, m.SuccessRate)
	}
	if !near(m.FeeTotal, 3_000) || !near(m.FeeShare, 3_000.0/400_000) {
		t.Fatalf("комиссия %v (%v)", m.FeeTotal, m.FeeShare)
	}
	if !near(m.AttemptsMean, 7.0/4) || !near(m.ReconcileShare, 0.25) {
		t.Fatalf("попыток %v, сверка %v", m.AttemptsMean, m.ReconcileShare)
	}
	if !near(m.LatencyMean, 47.0/4) || !near(m.LatencyP95, 40) {
		t.Fatalf("задержка среднее %v, p95 %v", m.LatencyMean, m.LatencyP95)
	}
	if m.DoubleCharges != 0 || m.ChargedNotSucceeded != 0 {
		t.Fatalf("ложные нарушения учёта: %+v", m)
	}
}

func TestComputeDetectsBrokenLedger(t *testing.T) {
	r := Result{
		Payments: []PaymentResult{
			{ID: "p1", Final: payment.Succeeded, Duration: time.Second},
			{ID: "p2", Final: payment.Failed, Duration: time.Second},
		},
		Ledgers: map[string][]simulator.Entry{
			"A": {{Key: "p1:1", Status: simulator.Charged}, {Key: "p2:1", Status: simulator.Charged}},
			"B": {{Key: "p1:2", Status: simulator.Charged}},
		},
	}
	m := Compute(Scenario{}, r)
	if m.DoubleCharges != 1 {
		t.Fatalf("двойных списаний %d, ожидалось 1 (p1: A и B)", m.DoubleCharges)
	}
	if m.ChargedNotSucceeded != 1 {
		t.Fatalf("списано без успеха %d, ожидалось 1 (p2)", m.ChargedNotSucceeded)
	}
}

func TestComputeRecovery(t *testing.T) {
	sc := Scenario{Header: Header{Duration: Dur(10 * time.Hour), Channels: []ChannelSpec{
		{ID: "A", Outages: []OutageSpec{{From: Dur(time.Hour), To: Dur(2 * time.Hour)}}},
		{ID: "B", Outages: []OutageSpec{
			{From: Dur(3 * time.Hour), To: Dur(4 * time.Hour)},
			{From: Dur(9 * time.Hour), To: Dur(11 * time.Hour)}, // кончается после сценария — не считается
		}},
	}}}
	at := func(c string, d time.Duration, o channel.ChargeOutcome) PaymentResult {
		return PaymentResult{Duration: time.Second, Attempts: []AttemptResult{{ChannelID: c, At: d, Outcome: o}}}
	}
	r := Result{Payments: []PaymentResult{
		at("A", 2*time.Hour+time.Minute, channel.ChannelError), // не успех — не возврат
		at("A", 2*time.Hour+10*time.Minute, channel.Approved),  // возврат через 600 с
		at("A", 3*time.Hour, channel.Approved),
		at("B", 4*time.Hour-time.Second, channel.Approved), // до конца аварии — не возврат
	}}
	m := Compute(sc, r)

	if m.Outages != 2 || m.Unrecovered != 1 {
		t.Fatalf("аварий %d, не вернулись %d", m.Outages, m.Unrecovered)
	}
	if !near(m.RecoveryMean, 600) {
		t.Fatalf("среднее время возврата %v, ожидалось 600", m.RecoveryMean)
	}
}

func TestComputeEmpty(t *testing.T) {
	if m := Compute(Scenario{}, Result{}); m.Payments != 0 || m.SuccessRate != 0 {
		t.Fatalf("%+v", m)
	}
}

// На сценарии с авариями у корректного потока не бывает ни двойных списаний,
// ни списаний без успеха — для любой стратегии.
func TestComputeOnRealRun(t *testing.T) {
	sc, err := Generate(Options{Seed: 8, Payments: 4000, Duration: 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range strategy.Names() {
		strat, _ := strategy.ByName(name)
		m := Compute(sc, mustRun(t, sc, strat, 2))
		if m.DoubleCharges != 0 || m.ChargedNotSucceeded != 0 {
			t.Fatalf("%s: нарушен учёт: %+v", name, m)
		}
		if m.SuccessRate < 0.5 || m.SuccessRate > 1 || m.AttemptsMean < 1 || m.AttemptsMean > payment.MaxAttempts {
			t.Fatalf("%s: неправдоподобные метрики: %+v", name, m)
		}
		if m.Outages != 1 {
			t.Fatalf("%s: в mixed ожидалась 1 авария, получили %d", name, m.Outages)
		}
	}
}

func TestComputeOverloads(t *testing.T) {
	sc := Scenario{Header: Header{Duration: Dur(time.Hour), Channels: []ChannelSpec{
		{ID: "A", RPSLimit: 2},
		{ID: "B"}, // без лимита — не считается
	}}}
	at := func(c string, d time.Duration) PaymentResult {
		return PaymentResult{Duration: time.Second, Attempts: []AttemptResult{{ChannelID: c, At: d}}}
	}
	r := Result{Payments: []PaymentResult{
		at("A", 10*time.Second),
		at("A", 10*time.Second+300*time.Millisecond),
		at("A", 10*time.Second+600*time.Millisecond), // третья за секунду при лимите 2
		at("A", 10*time.Second+900*time.Millisecond), // четвёртая
		at("A", 11*time.Second),                      // новая секунда
		at("B", 10*time.Second), at("B", 10*time.Second), at("B", 10*time.Second),
	}}
	if got := Compute(sc, r).Overloads; got != 2 {
		t.Fatalf("перегрузок %d, ожидалось 2", got)
	}
}
