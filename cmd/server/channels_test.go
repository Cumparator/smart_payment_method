package main

import (
	"testing"
	"time"
)

func TestSimulatorChannelRemainingRate(t *testing.T) {
	successRate := 0.9
	cfg := simulatorChannelConfig{SuccessRate: &successRate, ErrorRate: 0.1}
	if remaining, valid := cfg.remainingRate(); !valid || remaining != 0 {
		t.Fatalf("rates adding up to one: remaining=%g valid=%v", remaining, valid)
	}

	cfg.ErrorRate = 0.101
	if _, valid := cfg.remainingRate(); valid {
		t.Fatal("accepted rates adding up to more than one")
	}
}

func TestMaxInflightFromRPS(t *testing.T) {
	for _, tc := range []struct {
		rps     float64
		latency time.Duration
		want    int
	}{
		{rps: 0, latency: time.Second, want: 0},
		{rps: 50, latency: 1200 * time.Millisecond, want: 60},
		{rps: 200, latency: 250 * time.Millisecond, want: 50},
		{rps: 1, latency: 10 * time.Millisecond, want: 1},
	} {
		if got := maxInflight(tc.rps, tc.latency); got != tc.want {
			t.Errorf("maxInflight(%v, %v) = %d, want %d", tc.rps, tc.latency, got, tc.want)
		}
	}
}
