package experiment

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/Cumparator/smart_payment_method/internal/strategy"
)

type Metrics struct {
	Strategy             string  `json:"strategy"`
	Payments             int     `json:"payments"`
	Succeeded            int     `json:"succeeded"`
	Failed               int     `json:"failed"`
	SuccessRate          float64 `json:"success_rate"`
	Attempts             int     `json:"attempts"`
	TotalFeeKopecks      float64 `json:"total_fee_kopecks"`
	FeePerSuccessKopecks float64 `json:"fee_per_success_kopecks"`
	P95Milliseconds      float64 `json:"p95_ms"`
	ReconciledPayments   int     `json:"reconciled_payments"`
	ReconciliationChecks int     `json:"reconciliation_checks"`
}

type PairMetrics struct {
	Seed      int64      `json:"seed"`
	Metrics   [2]Metrics `json:"metrics"`
	Agreement Agreement  `json:"agreement"`
}

type Report struct {
	ScenarioStart    time.Time     `json:"scenario_start"`
	ScenarioDuration Dur           `json:"scenario_duration"`
	ScenarioPayments int           `json:"scenario_payments"`
	ScenarioSeed     int64         `json:"scenario_seed"`
	Runs             []PairMetrics `json:"runs"`
	Summary          [2]Metrics    `json:"summary"`
}

type aggregate struct {
	metrics   Metrics
	durations []time.Duration
}

func (a *aggregate) add(r Result) {
	for _, p := range r.Payments {
		a.metrics.Payments++
		if p.Final == payment.Succeeded {
			a.metrics.Succeeded++
			a.metrics.TotalFeeKopecks += p.Fee
		} else {
			a.metrics.Failed++
		}
		a.metrics.Attempts += len(p.Attempts)
		if p.Reconciled {
			a.metrics.ReconciledPayments++
		}
		a.metrics.ReconciliationChecks += p.ReconciliationChecks
		a.durations = append(a.durations, p.Duration)
	}
}

func (a *aggregate) result(name string) Metrics {
	m := a.metrics
	m.Strategy = name
	if m.Payments > 0 {
		m.SuccessRate = float64(m.Succeeded) / float64(m.Payments)
		slices.Sort(a.durations)
		// Nearest-rank percentile across all completed payments, including failures.
		rank := len(a.durations) - len(a.durations)/20
		m.P95Milliseconds = float64(a.durations[rank-1]) / float64(time.Millisecond)
	}
	if m.Succeeded > 0 {
		m.FeePerSuccessKopecks = m.TotalFeeKopecks / float64(m.Succeeded)
	}
	return m
}

// Compare runs both strategies on the same input and consecutive, paired seeds.
func Compare(ctx context.Context, sc Scenario, left, right strategy.Strategy, firstSeed int64, count int) (Report, error) {
	if count <= 0 || firstSeed > math.MaxInt64-int64(count-1) {
		return Report{}, fmt.Errorf("compare: некорректный диапазон seed")
	}
	report := Report{
		ScenarioStart: sc.Header.Start, ScenarioDuration: sc.Header.Duration,
		ScenarioPayments: len(sc.Payments), ScenarioSeed: sc.Header.Seed,
		Runs: make([]PairMetrics, 0, count),
	}
	strategies := [2]strategy.Strategy{left, right}
	var totals [2]aggregate
	for i := range count {
		entry := PairMetrics{Seed: firstSeed + int64(i)}
		var results [2]Result
		for j, s := range strategies {
			result, err := Run(ctx, sc, s, entry.Seed)
			if err != nil {
				return Report{}, fmt.Errorf("seed %d, %s: %w", entry.Seed, s.Name(), err)
			}
			charged := result.chargedByPayment()
			for _, p := range result.Payments {
				want := 0
				if p.Final == payment.Succeeded {
					want = 1
				}
				if charged[p.ID] != want {
					return Report{}, fmt.Errorf("seed %d, %s: платёж %s завершён как %s со списаниями %d", entry.Seed, s.Name(), p.ID, p.Final, charged[p.ID])
				}
			}
			results[j] = result
			totals[j].add(result)
			var one aggregate
			one.add(result)
			entry.Metrics[j] = one.result(s.Name())
		}
		entry.Agreement = CompareAnswers(results[0], results[1])
		if entry.Agreement.Different > 0 {
			return Report{}, fmt.Errorf("seed %d: %d разных ответов при равных условиях", entry.Seed, entry.Agreement.Different)
		}
		report.Runs = append(report.Runs, entry)
	}
	for i, s := range strategies {
		report.Summary[i] = totals[i].result(s.Name())
	}
	return report, nil
}
