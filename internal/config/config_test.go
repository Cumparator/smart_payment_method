package config

import (
	"testing"
	"time"
)

func TestLoadReconcilerDefaults(t *testing.T) {
	t.Setenv("SPM_RECONCILER_POLL_INTERVAL", "")
	t.Setenv("SPM_STALE_ATTEMPT_AGE", "")
	t.Setenv("SPM_RECONCILER_BATCH_SIZE", "")
	t.Setenv("SPM_WORKERS", "")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ReconcilerInterval != 30*time.Second || cfg.StaleAttemptAfter != time.Minute || cfg.ReconcilerBatchSize != 100 {
		t.Fatalf("janitor defaults = %v/%v/%d, want 30s/1m/100", cfg.ReconcilerInterval, cfg.StaleAttemptAfter, cfg.ReconcilerBatchSize)
	}
	if cfg.Workers != 4 {
		t.Fatalf("workers = %d, want 4", cfg.Workers)
	}
}

func TestLoadRejectsInvalidReconcilerSettings(t *testing.T) {
	for key, value := range map[string]string{
		"SPM_RECONCILER_POLL_INTERVAL": "0s",
		"SPM_STALE_ATTEMPT_AGE":        "later",
		"SPM_RECONCILER_BATCH_SIZE":    "-1",
		"SPM_WORKERS":                  "0",
	} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			if _, err := Load(); err == nil {
				t.Fatalf("Load() succeeded for %s=%q", key, value)
			}
		})
	}
}

func TestLoadDefaultStrategy(t *testing.T) {
	t.Setenv("SPM_STRATEGY", "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Strategy != "expected_cost" {
		t.Fatalf("стратегия по умолчанию %q", c.Strategy)
	}
}

func TestLoadStrategyFromEnv(t *testing.T) {
	t.Setenv("SPM_STRATEGY", "cheapest")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Strategy != "cheapest" {
		t.Fatalf("стратегия %q", c.Strategy)
	}
}

func TestLoadUnknownStrategy(t *testing.T) {
	t.Setenv("SPM_STRATEGY", "random")
	if _, err := Load(); err == nil {
		t.Fatal("ожидалась ошибка для неизвестной стратегии")
	}
}
