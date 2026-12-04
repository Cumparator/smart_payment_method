package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// ChannelRecord is the persisted configuration of a payment channel.
// Config is kept as JSON so domain packages can decode only the fields they own.
type ChannelRecord struct {
	ID           string
	Name         string
	IsEnabled    bool
	AvgLatencyMS int
	Config       json.RawMessage
}

// ListChannels returns all configured channels in a stable order.
func (d *DB) ListChannels(ctx context.Context) ([]ChannelRecord, error) {
	rows, err := d.Pool.Query(ctx, `
		SELECT id, name, is_enabled, avg_latency_ms, config
		FROM channels
		ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	defer rows.Close()

	channels := make([]ChannelRecord, 0)
	for rows.Next() {
		var ch ChannelRecord
		if err := rows.Scan(&ch.ID, &ch.Name, &ch.IsEnabled, &ch.AvgLatencyMS, &ch.Config); err != nil {
			return nil, fmt.Errorf("scan channel: %w", err)
		}
		channels = append(channels, ch)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate channels: %w", err)
	}
	return channels, nil
}

// ChannelEvent is a channel state change stored in channel_events.
type ChannelEvent struct {
	ChannelID string
	From, To  string
	Reason    string
	At        time.Time
}

// RecordChannelEvent appends a channel state change to channel_events.
func (d *DB) RecordChannelEvent(ctx context.Context, e ChannelEvent) error {
	details, err := json.Marshal(map[string]string{"reason": e.Reason})
	if err != nil {
		return fmt.Errorf("channel event details: %w", err)
	}
	if _, err := d.Pool.Exec(ctx, `
		INSERT INTO channel_events (channel_id, from_state, to_state, details, at)
		VALUES ($1, $2, $3, $4, $5)`,
		e.ChannelID, e.From, e.To, details, e.At); err != nil {
		return fmt.Errorf("record channel event: %w", err)
	}
	return nil
}
