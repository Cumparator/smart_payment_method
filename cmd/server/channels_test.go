package main

import "testing"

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
