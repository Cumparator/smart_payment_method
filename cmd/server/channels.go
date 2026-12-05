package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/channel"
	"github.com/Cumparator/smart_payment_method/internal/clock"
	"github.com/Cumparator/smart_payment_method/internal/simulator"
	"github.com/Cumparator/smart_payment_method/internal/store"
)

type simulatorChannelConfig struct {
	SuccessRate *float64       `json:"success_rate"`
	ErrorRate   float64        `json:"error_rate"`
	Tariff      channel.Tariff `json:"tariff"`
}

func buildSimulatorChannels(ctx context.Context, db *store.DB) ([]channel.PaymentChannel, error) {
	rows, err := db.ListChannels(ctx)
	if err != nil {
		return nil, err
	}
	clk := clock.Real{}
	ledger := store.NewLedger(db)
	channels := make([]channel.PaymentChannel, 0, len(rows))
	for _, row := range rows {
		var settings simulatorChannelConfig
		if err := json.Unmarshal(row.Config, &settings); err != nil {
			return nil, fmt.Errorf("decode channel %s config: %w", row.ID, err)
		}
		successRate := 1.0
		if settings.SuccessRate != nil {
			successRate = *settings.SuccessRate
		}
		remainder := 1 - successRate - settings.ErrorRate
		if successRate < 0 || successRate > 1 || settings.ErrorRate < 0 || settings.ErrorRate > 1 || remainder < 0 {
			return nil, fmt.Errorf("channel %s has invalid success/error rates", row.ID)
		}
		cfg := simulator.Config{
			ID:                row.ID,
			Tariff:            settings.Tariff,
			Seed:              1,
			DeclineRate:       remainder / 2,
			ErrorRate:         settings.ErrorRate,
			TimeoutRate:       remainder / 2,
			TimeoutChargeRate: 0.5,
			Latency:           time.Duration(row.AvgLatencyMS) * time.Millisecond,
		}
		ch, err := simulator.New(cfg, ledger, clk)
		if err != nil {
			return nil, fmt.Errorf("create channel %s: %w", row.ID, err)
		}
		channels = append(channels, ch)
	}
	return channels, nil
}
