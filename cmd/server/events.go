package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/health"
	"github.com/Cumparator/smart_payment_method/internal/store"
)

// channelEventStore — то, что журналу нужно от хранилища. Реализует *store.DB.
type channelEventStore interface {
	RecordChannelEvent(context.Context, store.ChannelEvent) error
}

// eventLog пишет смены состояния предохранителей в channel_events в фоне:
// колбэк вызывается на пути обработки платежа, и запись в БД не должна его тормозить.
type eventLog struct {
	db   channelEventStore
	log  *slog.Logger
	ch   chan health.Transition
	done chan struct{}
}

func newEventLog(db channelEventStore, log *slog.Logger) *eventLog {
	return &eventLog{db: db, log: log, ch: make(chan health.Transition, 256), done: make(chan struct{})}
}

// Add ставит смену состояния в очередь на запись; если очередь полна, событие
// теряется с предупреждением в логе.
func (l *eventLog) Add(t health.Transition) {
	l.log.Info("состояние канала", "channel", t.ChannelID, "from", t.From, "to", t.To, "reason", t.Reason)
	select {
	case l.ch <- t:
	default:
		l.log.Warn("событие канала не записано: очередь полна", "channel", t.ChannelID, "to", t.To)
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
			l.log.Error("событие канала", "channel", t.ChannelID, "err", err)
		}
	}
}

// Close вызывать после остановки воркеров: Add после Close паникует.
func (l *eventLog) Close() {
	close(l.ch)
	<-l.done
}
