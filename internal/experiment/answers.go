package experiment

import (
	"github.com/Cumparator/smart_payment_method/internal/payment"
)

// Agreement — итог сравнения ответов каналов в двух прогонах одного сценария.
type Agreement struct {
	Common              int `json:"same_conditions"`
	Different           int `json:"different_answers"`
	DifferentConditions int `json:"different_conditions"`
}

// CompareAnswers checks shared channel/attempt keys under the same channel
// conditions. Different dispatch times can legitimately see different drift.
func CompareAnswers(a, b Result) Agreement {
	type question struct{ channelID, key string }
	key := func(p PaymentResult, at AttemptResult) question {
		return question{at.ChannelID, payment.Attempt{PaymentID: p.ID, AttemptNo: at.No}.ChannelKey()}
	}

	answers := make(map[question]AttemptResult)
	for _, p := range a.Payments {
		for _, at := range p.Attempts {
			answers[key(p, at)] = at
		}
	}

	var ag Agreement
	for _, p := range b.Payments {
		for _, at := range p.Attempts {
			if out, ok := answers[key(p, at)]; ok {
				if out.Conditions != at.Conditions {
					ag.DifferentConditions++
					continue
				}
				ag.Common++
				if out.Outcome != at.Outcome {
					ag.Different++
				}
			}
		}
	}
	return ag
}
