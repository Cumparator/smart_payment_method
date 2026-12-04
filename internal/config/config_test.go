package config

import (
	"testing"
	"time"
)

func TestLoadReconcilerDefaults(t *testing.T) {
	t.Setenv("SPM_RECONCILER_POLL_INTERVAL", "")
	t.Setenv("SPM_STALE_ATTEMPT_AGE", "")
	t.Setenv("SPM_RECONCILER_BATCH_SIZE", "")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ReconcilerInterval != 30*time.Second || cfg.StaleAttemptAfter != time.Minute || cfg.ReconcilerBatchSize != 100 {
		t.Fatalf("janitor defaults = %v/%v/%d, want 30s/1m/100", cfg.ReconcilerInterval, cfg.StaleAttemptAfter, cfg.ReconcilerBatchSize)
	}
}

func TestLoadRejectsInvalidReconcilerSettings(t *testing.T) {
	for key, value := range map[string]string{
		"SPM_RECONCILER_POLL_INTERVAL": "0s",
		"SPM_STALE_ATTEMPT_AGE":        "later",
		"SPM_RECONCILER_BATCH_SIZE":    "-1",
		"SPM_WORKERS":                  "0",
		"SPM_STRATEGY":                 "random",
	} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			if _, err := Load(); err == nil {
				t.Fatalf("Load() succeeded for %s=%q", key, value)
			}
		})
	}
}

func TestLoadWorkerDefaults(t *testing.T) {
	t.Setenv("SPM_WORKERS", "")
	t.Setenv("SPM_STRATEGY", "")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Workers != 4 || cfg.Strategy != "expected_cost" {
		t.Fatalf("worker defaults = %d/%s, want 4/expected_cost", cfg.Workers, cfg.Strategy)
	}
}
