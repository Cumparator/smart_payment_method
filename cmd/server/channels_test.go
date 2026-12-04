package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Cumparator/smart_payment_method/internal/clock"
	"github.com/Cumparator/smart_payment_method/internal/health"
	"github.com/Cumparator/smart_payment_method/internal/simulator"
	"github.com/Cumparator/smart_payment_method/internal/store"
)

func TestInflightFromRPS(t *testing.T) {
	for _, tc := range []struct {
		rps     int
		latency time.Duration
		want    int
	}{
		{50, 1200 * time.Millisecond, 60},
		{200, 250 * time.Millisecond, 50},
		{1, 10 * time.Millisecond, 1},
	} {
		if got := inflightFromRPS(tc.rps, tc.latency); got != tc.want {
			t.Errorf("inflightFromRPS(%d, %s) = %d, want %d", tc.rps, tc.latency, got, tc.want)
		}
	}
}

// fill занимает места в канале, пока реестр пускает, и возвращает их число.
func fill(reg *health.Registry, id string) int {
	n := 0
	for n < 1000 {
		if _, why := reg.TryBegin(id); why != "" {
			break
		}
		n++
	}
	return n
}

func TestRuntimeChannelsLimits(t *testing.T) {
	recs := []store.ChannelRecord{
		{ID: "explicit", AvgLatencyMS: 1000, Config: json.RawMessage(`{"success_rate":1,"rps_limit":10,"max_inflight":3}`)},
		{ID: "rps", AvgLatencyMS: 1000, Config: json.RawMessage(`{"success_rate":1,"rps_limit":10}`)},
		{ID: "default", AvgLatencyMS: 1000, Config: json.RawMessage(`{"success_rate":1}`)},
	}
	reg := health.New(0)
	if _, _, err := runtimeChannels(recs, simulator.NewMemLedger(), clock.Real{}, reg); err != nil {
		t.Fatal(err)
	}
	// Задержка канала 1 с + половина разброса 0.3 с; 10 rps × 1.15 с → 12.
	for id, want := range map[string]int{"explicit": 3, "rps": 12, "default": simulator.DefaultMaxInflight} {
		if got := fill(reg, id); got != want {
			t.Errorf("%s: limit %d, want %d", id, got, want)
		}
	}
}

func TestRuntimeChannelsRates(t *testing.T) {
	recs := []store.ChannelRecord{{ID: "ch_a", AvgLatencyMS: 1000, Config: json.RawMessage(
		`{"success_rate":0.9,"error_rate":0.04,"tariff":{"fixed":3,"percent":0.002}}`)}}
	charging, checking, err := runtimeChannels(recs, simulator.NewMemLedger(), clock.Real{}, health.New(0))
	if err != nil {
		t.Fatal(err)
	}
	if len(charging) != 1 || len(checking) != 1 || charging[0].ID() != "ch_a" {
		t.Fatalf("channels = %v / %v", charging, checking)
	}
	ch := charging[0].(*simulator.Channel)
	if tr := ch.Tariff(); tr.Fixed != 3 || tr.Percent != 0.002 {
		t.Fatalf("tariff = %+v", tr)
	}
	if ch.Latency() != 1150*time.Millisecond {
		t.Fatalf("latency = %s", ch.Latency())
	}
}

func TestRuntimeChannelsRejectsBadRates(t *testing.T) {
	for _, cfg := range []string{
		`{"success_rate":0.9,"error_rate":0.5}`,
		`{"success_rate":1,"max_inflight":-1}`,
	} {
		recs := []store.ChannelRecord{{ID: "ch_bad", Config: json.RawMessage(cfg)}}
		if _, _, err := runtimeChannels(recs, simulator.NewMemLedger(), clock.Real{}, health.New(0)); err == nil {
			t.Errorf("config %s accepted", cfg)
		}
	}
}
