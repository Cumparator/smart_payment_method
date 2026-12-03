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
	} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			if _, err := Load(); err == nil {
				t.Fatalf("Load() succeeded for %s=%q", key, value)
			}
		})
	}
}
