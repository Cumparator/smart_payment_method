package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/channel"
	"github.com/Cumparator/smart_payment_method/internal/clock"
	"github.com/Cumparator/smart_payment_method/internal/health"
	"github.com/Cumparator/smart_payment_method/internal/simulator"
	"github.com/Cumparator/smart_payment_method/internal/store"
)

type simulatorChannelConfig struct {
	SuccessRate *float64       `json:"success_rate"`
	ErrorRate   float64        `json:"error_rate"`
	Tariff      channel.Tariff `json:"tariff"`
	Schedule    string         `json:"schedule"`
	RPSLimit    float64        `json:"rps_limit"`
}

func (c simulatorChannelConfig) remainingRate() (float64, bool) {
	successRate := 1.0
	if c.SuccessRate != nil {
		successRate = *c.SuccessRate
	}
	remainder := 1 - (successRate + c.ErrorRate)
	// Allow rounding at the boundary where the two rates add up to one.
	const roundingTolerance = 1e-15
	valid := successRate >= 0 && successRate <= 1 &&
		c.ErrorRate >= 0 && c.ErrorRate <= 1 && remainder >= -roundingTolerance
	return max(0, remainder), valid
}

// buildSimulatorChannels создаёт имитаторы каналов из таблицы channels и, если
// передан реестр, регистрирует в нём каждый канал с лимитом одновременных запросов.
func buildSimulatorChannels(ctx context.Context, db *store.DB, registry *health.Registry) ([]channel.PaymentChannel, map[string]*simulator.Channel, error) {
	rows, err := db.ListChannels(ctx)
	if err != nil {
		return nil, nil, err
	}
	clk := clock.Real{}
	ledger := store.NewLedger(db)
	channels := make([]channel.PaymentChannel, 0, len(rows))
	simMap := make(map[string]*simulator.Channel, len(rows))
	for _, row := range rows {
		var settings simulatorChannelConfig
		if err := json.Unmarshal(row.Config, &settings); err != nil {
			return nil, nil, fmt.Errorf("decode channel %s config: %w", row.ID, err)
		}
		remainder, valid := settings.remainingRate()
		if !valid {
			return nil, nil, fmt.Errorf("channel %s has invalid success/error rates", row.ID)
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
			Schedule:          settings.Schedule,
		}
		ch, err := simulator.New(cfg, ledger, clk)
		if err != nil {
			return nil, nil, fmt.Errorf("create channel %s: %w", row.ID, err)
		}
		if settings.RPSLimit < 0 {
			return nil, nil, fmt.Errorf("channel %s has negative rps_limit", row.ID)
		}
		if registry != nil {
			registry.Register(row.ID, ch.Latency(), maxInflight(settings.RPSLimit, ch.Latency()))
		}
		channels = append(channels, ch)
		simMap[row.ID] = ch
	}
	return channels, simMap, nil
}

// maxInflight переводит лимит запросов в секунду в лимит одновременных запросов
// по закону Литтла: в полёте в среднем rps × время ответа. Та же оценка ёмкости
// используется для загрузки в GET /channels. 0 — лимита нет.
func maxInflight(rps float64, latency time.Duration) int {
	if rps <= 0 {
		return 0
	}
	return max(1, int(math.Ceil(rps*latency.Seconds())))
}
