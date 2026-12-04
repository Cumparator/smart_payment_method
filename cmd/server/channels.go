package main

import (
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/channel"
	"github.com/Cumparator/smart_payment_method/internal/clock"
	"github.com/Cumparator/smart_payment_method/internal/health"
	"github.com/Cumparator/smart_payment_method/internal/reconciler"
	"github.com/Cumparator/smart_payment_method/internal/simulator"
	"github.com/Cumparator/smart_payment_method/internal/store"
)

type channelSettings struct {
	Tariff            channel.Tariff `json:"tariff"`
	SuccessRate       *float64       `json:"success_rate"`
	ErrorRate         float64        `json:"error_rate"`
	DeclineRate       *float64       `json:"decline_rate"`
	TimeoutRate       *float64       `json:"timeout_rate"`
	TimeoutChargeRate *float64       `json:"timeout_charge_rate"`
	MaxInflight       *int           `json:"max_inflight"`
}

func runtimeChannels(rows []store.ChannelRecord, ledger simulator.Ledger, clk clock.Clock, registry *health.Registry) ([]channel.PaymentChannel, []reconciler.Channel, error) {
	charging := make([]channel.PaymentChannel, 0, len(rows))
	checking := make([]reconciler.Channel, 0, len(rows))
	for _, row := range rows {
		var settings channelSettings
		if len(row.Config) != 0 {
			if err := json.Unmarshal(row.Config, &settings); err != nil {
				return nil, nil, fmt.Errorf("channel %s config: %w", row.ID, err)
			}
		}
		cfg := simulator.Config{ID: row.ID, Tariff: settings.Tariff, Seed: 1, ErrorRate: settings.ErrorRate,
			Latency: time.Duration(row.AvgLatencyMS) * time.Millisecond, TimeoutChargeRate: 0.5}
		cfg.Jitter = cfg.Latency * 3 / 10
		if settings.SuccessRate != nil {
			if *settings.SuccessRate < 0 || *settings.SuccessRate+settings.ErrorRate > 1+1e-9 {
				return nil, nil, fmt.Errorf("channel %s: invalid success_rate", row.ID)
			}
			rest := math.Round((1-*settings.SuccessRate-settings.ErrorRate)/2*1e9) / 1e9
			cfg.DeclineRate, cfg.TimeoutRate = rest, rest
		}
		if settings.DeclineRate != nil {
			cfg.DeclineRate = *settings.DeclineRate
		}
		if settings.TimeoutRate != nil {
			cfg.TimeoutRate = *settings.TimeoutRate
		}
		if settings.TimeoutChargeRate != nil {
			cfg.TimeoutChargeRate = *settings.TimeoutChargeRate
		}
		maxInflight := simulator.DefaultMaxInflight
		if settings.MaxInflight != nil {
			maxInflight = *settings.MaxInflight
		}
		if maxInflight < 0 {
			return nil, nil, fmt.Errorf("channel %s: negative max_inflight", row.ID)
		}
		ch, err := simulator.New(cfg, ledger, clk)
		if err != nil {
			return nil, nil, err
		}

		registry.Register(row.ID, ch.Latency(), maxInflight)
		charging = append(charging, ch)
		checking = append(checking, ch)
	}
	return charging, checking, nil
}
