package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/channel"
	"github.com/Cumparator/smart_payment_method/internal/experiment"
	"github.com/Cumparator/smart_payment_method/internal/payment"
	"github.com/Cumparator/smart_payment_method/internal/strategy"
)

const experimentBucket = 5 * time.Minute

type experimentMetric struct {
	Strategy       string  `json:"strategy"`
	Label          string  `json:"label"`
	SuccessRate    float64 `json:"success_rate"`
	AverageFee     float64 `json:"avg_fee_cents"`
	AverageLatency float64 `json:"avg_latency_ms"`
	TimeoutRate    float64 `json:"timeout_rate"`
}

type experimentPoint struct {
	Time         string   `json:"time"`
	Cheapest     *float64 `json:"cheapest"`
	ExpectedCost *float64 `json:"expected_cost"`
}

type experimentResponse struct {
	Seeds   int                `json:"seeds"`
	Metrics []experimentMetric `json:"metrics"`
	Series  []experimentPoint  `json:"series"`
}

type successBucket struct {
	total     int
	succeeded int
}

func (h *Handler) RunExperiment(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Seeds int `json:"seeds"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil || req.Seeds < 1 || req.Seeds > 1000 {
		http.Error(w, "seeds must be an integer from 1 to 1000", http.StatusBadRequest)
		return
	}

	select {
	case h.experimentSlot <- struct{}{}:
		defer func() { <-h.experimentSlot }()
	default:
		http.Error(w, "another experiment is running", http.StatusTooManyRequests)
		return
	}

	scenario, err := experiment.Generate(experiment.Options{
		Seed: 1, Payments: 300, Duration: 30 * time.Minute, Kind: experiment.KindMixed,
	})
	if err != nil {
		http.Error(w, "could not generate experiment scenario", http.StatusInternalServerError)
		return
	}
	res := experimentResponse{
		Seeds:  req.Seeds,
		Series: make([]experimentPoint, experimentBucketCount(time.Duration(scenario.Header.Duration))),
	}
	for i := range res.Series {
		res.Series[i].Time = scenario.Header.Start.Add(time.Duration(i) * experimentBucket).Format("15:04")
	}

	for _, spec := range []struct {
		strat strategy.Strategy
		label string
	}{
		{strategy.Cheapest{}, "Самый дешёвый"},
		{strategy.DefaultExpectedCost, "Ожидаемая цена"},
	} {
		metric, buckets, err := summarizeExperiment(r.Context(), scenario, spec.strat, spec.label, req.Seeds)
		if err != nil {
			if r.Context().Err() == nil {
				http.Error(w, "could not run experiment", http.StatusInternalServerError)
			}
			return
		}
		res.Metrics = append(res.Metrics, metric)
		for i, b := range buckets {
			if b.total == 0 {
				continue
			}
			rate := 100 * float64(b.succeeded) / float64(b.total)
			if metric.Strategy == strategy.NameCheapest {
				res.Series[i].Cheapest = &rate
			} else {
				res.Series[i].ExpectedCost = &rate
			}
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(res)
}

func experimentBucketCount(duration time.Duration) int {
	return int((duration + experimentBucket - 1) / experimentBucket)
}

func summarizeExperiment(ctx context.Context, scenario experiment.Scenario, strat strategy.Strategy, label string, seeds int) (experimentMetric, []successBucket, error) {
	duration := time.Duration(scenario.Header.Duration)
	buckets := make([]successBucket, experimentBucketCount(duration))
	metrics := experimentMetric{Strategy: strat.Name(), Label: label}
	var payments, successes, attempts, timeouts int
	var totalFee, totalLatency float64

	for seed := 1; seed <= seeds; seed++ {
		if err := ctx.Err(); err != nil {
			return experimentMetric{}, nil, err
		}
		result, err := experiment.Run(ctx, scenario, strat, int64(seed))
		if err != nil {
			return experimentMetric{}, nil, err
		}
		for _, p := range result.Payments {
			b := &buckets[int(p.At/experimentBucket)]
			b.total++
			payments++
			totalLatency += float64(p.Duration) / float64(time.Millisecond)
			if p.Final == payment.Succeeded {
				b.succeeded++
				successes++
				totalFee += p.Fee
			}
			for _, attempt := range p.Attempts {
				attempts++
				if attempt.Outcome == channel.Unknown {
					timeouts++
				}
			}
		}
	}
	if payments > 0 {
		metrics.SuccessRate = 100 * float64(successes) / float64(payments)
		metrics.AverageLatency = totalLatency / float64(payments)
	}
	if successes > 0 {
		metrics.AverageFee = totalFee / float64(successes)
	}
	if attempts > 0 {
		metrics.TimeoutRate = 100 * float64(timeouts) / float64(attempts)
	}
	return metrics, buckets, nil
}
