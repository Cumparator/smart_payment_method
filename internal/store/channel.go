package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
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

// ChannelStats summarizes the recorded attempts for a channel.
type ChannelStats struct {
	Attempts     int64 `json:"attempts"`
	Approved     int64 `json:"approved"`
	Declined     int64 `json:"declined"`
	ChannelError int64 `json:"channel_errors"`
	Started      int64 `json:"started"`
	Unknown      int64 `json:"unknown"`
	Cancelled    int64 `json:"cancelled"`
	InFlight     int64 `json:"in_flight"`
}

// ChannelOverview is the channel configuration and its persisted runtime view.
// Load is a ratio in [0,1], estimated as in-flight attempts divided by the
// channel's expected concurrency (RPS limit multiplied by average latency).
type ChannelOverview struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Status    string       `json:"status"`
	Enabled   bool         `json:"enabled"`
	Load      float64      `json:"load"`
	LatencyMS int          `json:"latency_ms"`
	Stats     ChannelStats `json:"stats"`
}

type channelLoadConfig struct {
	RPSLimit float64 `json:"rps_limit"`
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

// ListChannelOverview returns channel state, persisted attempt statistics, and
// an estimated load in stable channel ID order.
func (d *DB) ListChannelOverview(ctx context.Context) ([]ChannelOverview, error) {
	rows, err := d.Pool.Query(ctx, `
		SELECT c.id, c.name, c.is_enabled, c.avg_latency_ms, c.config,
		       COALESCE((
		           SELECT ce.to_state FROM channel_events ce
		           WHERE ce.channel_id = c.id
		           ORDER BY ce.at DESC, ce.id DESC LIMIT 1
		       ), 'CLOSED') AS status,
		       COUNT(a.id) AS attempts,
		       COUNT(a.id) FILTER (WHERE a.state = 'APPROVED') AS approved,
		       COUNT(a.id) FILTER (WHERE a.state = 'DECLINED') AS declined,
		       COUNT(a.id) FILTER (WHERE a.state = 'CHANNEL_ERROR') AS channel_errors,
		       COUNT(a.id) FILTER (WHERE a.state = 'STARTED') AS started,
		       COUNT(a.id) FILTER (WHERE a.state = 'UNKNOWN') AS unknown,
		       COUNT(a.id) FILTER (WHERE a.state = 'CANCELLED') AS cancelled,
		       COUNT(a.id) FILTER (
		           WHERE a.state IN ('STARTED', 'UNKNOWN') AND p.state <> 'MANUAL_REVIEW'
		       ) AS in_flight
		FROM channels c
		LEFT JOIN attempts a ON a.channel_id = c.id
		LEFT JOIN payments p ON p.id = a.payment_id
		GROUP BY c.id
		ORDER BY c.id`)
	if err != nil {
		return nil, fmt.Errorf("list channel overview: %w", err)
	}
	defer rows.Close()

	items := make([]ChannelOverview, 0)
	for rows.Next() {
		var item ChannelOverview
		var configJSON []byte
		if err := rows.Scan(
			&item.ID, &item.Name, &item.Enabled, &item.LatencyMS, &configJSON,
			&item.Status, &item.Stats.Attempts, &item.Stats.Approved,
			&item.Stats.Declined, &item.Stats.ChannelError, &item.Stats.Started,
			&item.Stats.Unknown, &item.Stats.Cancelled, &item.Stats.InFlight,
		); err != nil {
			return nil, fmt.Errorf("scan channel overview: %w", err)
		}

		if !item.Enabled {
			item.Status = "DISABLED"
		}
		var config channelLoadConfig
		if err := json.Unmarshal(configJSON, &config); err != nil {
			return nil, fmt.Errorf("decode load config for channel %q: %w", item.ID, err)
		}
		capacity := config.RPSLimit * float64(item.LatencyMS) / 1000
		if capacity > 0 {
			item.Load = math.Min(1, float64(item.Stats.InFlight)/capacity)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate channel overview: %w", err)
	}
	return items, nil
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
