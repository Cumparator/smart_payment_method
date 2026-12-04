package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/channel"
	"github.com/Cumparator/smart_payment_method/internal/clock"
	"github.com/Cumparator/smart_payment_method/internal/experiment"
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
	RPSLimit          int            `json:"rps_limit"`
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
		latency := time.Duration(row.AvgLatencyMS) * time.Millisecond
		spec := experiment.ChannelSpec{
			ID: row.ID, Fixed: settings.Tariff.Fixed, Percent: settings.Tariff.Percent,
			Latency: experiment.Dur(latency), Jitter: experiment.Dur(latency * 3 / 10),
			ErrorRate: settings.ErrorRate, TimeoutChargeRate: 0.5,
		}
		if settings.SuccessRate != nil {
			if *settings.SuccessRate < 0 || *settings.SuccessRate+settings.ErrorRate > 1+1e-9 {
				return nil, nil, fmt.Errorf("channel %s: invalid success_rate", row.ID)
			}
			spec = experiment.SpecFromRates(row.ID, settings.Tariff.Fixed, settings.Tariff.Percent, latency, *settings.SuccessRate, settings.ErrorRate)
		}
		if settings.DeclineRate != nil {
			spec.DeclineRate = *settings.DeclineRate
		}
		if settings.TimeoutRate != nil {
			spec.TimeoutRate = *settings.TimeoutRate
		}
		if settings.TimeoutChargeRate != nil {
			spec.TimeoutChargeRate = *settings.TimeoutChargeRate
		}
		ch, err := simulator.New(spec.SimConfig(1, clk.Now()), ledger, clk)
		if err != nil {
			return nil, nil, err
		}

		maxInflight := simulator.DefaultMaxInflight
		switch {
		case settings.MaxInflight != nil:
			maxInflight = *settings.MaxInflight
		case settings.RPSLimit > 0:
			maxInflight = inflightFromRPS(settings.RPSLimit, ch.Latency())
		}
		if maxInflight < 0 {
			return nil, nil, fmt.Errorf("channel %s: negative max_inflight", row.ID)
		}

		registry.Register(row.ID, ch.Latency(), maxInflight)
		charging = append(charging, ch)
		checking = append(checking, ch)
	}
	return charging, checking, nil
}

// inflightFromRPS переводит лимит запросов в секунду (rps_limit) в лимит
// одновременных запросов по закону Литтла: в полёте в среднем rps × время ответа.
func inflightFromRPS(rps int, latency time.Duration) int {
	return max(1, int(math.Ceil(float64(rps)*latency.Seconds())))
}

// eventLog пишет смены состояния предохранителей в channel_events в фоне:
// колбэк вызывается на пути обработки платежа, и запись в БД не должна его тормозить.
type eventLog struct {
	db   *store.DB
	log  *slog.Logger
	ch   chan health.Transition
	done chan struct{}
}

func newEventLog(db *store.DB, log *slog.Logger) *eventLog {
	return &eventLog{db: db, log: log, ch: make(chan health.Transition, 256), done: make(chan struct{})}
}

// Add ставит смену состояния в очередь на запись; если очередь полна, событие
// теряется с предупреждением в логе.
func (l *eventLog) Add(t health.Transition) {
	l.log.Info("channel state", "channel", t.ChannelID, "from", t.From, "to", t.To, "reason", t.Reason)
	select {
	case l.ch <- t:
	default:
		l.log.Warn("channel event dropped", "channel", t.ChannelID, "to", t.To)
	}
}

// Run пишет события до вызова Close, затем дописывает оставшиеся в очереди.
func (l *eventLog) Run() {
	defer close(l.done)
	for t := range l.ch {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := l.db.RecordChannelEvent(ctx, store.ChannelEvent{
			ChannelID: t.ChannelID, From: string(t.From), To: string(t.To), Reason: t.Reason, At: t.At,
		})
		cancel()
		if err != nil {
			l.log.Error("channel event", "channel", t.ChannelID, "err", err)
		}
	}
}

// Close вызывать после остановки воркеров: Add после Close паникует.
func (l *eventLog) Close() {
	close(l.ch)
	<-l.done
}
