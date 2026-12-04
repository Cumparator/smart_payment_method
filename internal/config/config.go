// Package config — конфигурация сервиса через переменные окружения.
package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

// Config — настройки сервиса.
type Config struct {
	Addr                string
	Database            string
	LogLevel            string
	ReconcilerInterval  time.Duration
	StaleAttemptAfter   time.Duration
	ReconcilerBatchSize int
	Workers             int
	ChargeTimeout       time.Duration
	PersistTimeout      time.Duration
	ReconcileDelay      time.Duration
	Strategy            string
}

// Load читает конфигурацию из переменных окружения.
func Load() (Config, error) {
	reconcilerInterval, err := durationEnv("SPM_RECONCILER_POLL_INTERVAL", 30*time.Second)
	if err != nil {
		return Config{}, err
	}
	staleAttemptAfter, err := durationEnv("SPM_STALE_ATTEMPT_AGE", time.Minute)
	if err != nil {
		return Config{}, err
	}
	reconcilerBatchSize, err := intEnv("SPM_RECONCILER_BATCH_SIZE", 100)
	if err != nil {
		return Config{}, err
	}

	workers, err := intEnv("SPM_WORKERS", 4)
	if err != nil {
		return Config{}, err
	}
	chargeTimeout, err := durationEnv("SPM_CHARGE_TIMEOUT", 10*time.Second)
	if err != nil {
		return Config{}, err
	}
	persistTimeout, err := durationEnv("SPM_WORKER_PERSIST_TIMEOUT", 5*time.Second)
	if err != nil {
		return Config{}, err
	}

	reconcileDelay, err := durationEnv("SPM_RECONCILE_DELAY", 5*time.Second)
	if err != nil {
		return Config{}, err
	}

	c := Config{
		Addr:                getenv("SPM_ADDR", ":8080"),
		Database:            getenv("SPM_DATABASE_URL", "postgres://spm:spm@localhost:5432/spm?sslmode=disable"),
		LogLevel:            getenv("SPM_LOG_LEVEL", "info"),
		ReconcilerInterval:  reconcilerInterval,
		StaleAttemptAfter:   staleAttemptAfter,
		ReconcilerBatchSize: reconcilerBatchSize,
		Workers:             workers,
		ChargeTimeout:       chargeTimeout,
		PersistTimeout:      persistTimeout,
		ReconcileDelay:      reconcileDelay,
		Strategy:            getenv("SPM_STRATEGY", "expected_cost"),
	}
	if c.Addr == "" {
		return c, fmt.Errorf("SPM_ADDR не может быть пустым")
	}
	if c.Database == "" {
		return c, fmt.Errorf("SPM_DATABASE_URL не может быть пустым")
	}
	if c.Strategy != "cheapest" && c.Strategy != "expected_cost" {
		return c, fmt.Errorf("SPM_STRATEGY должен быть cheapest или expected_cost")
	}
	return c, nil
}

func durationEnv(key string, fallback time.Duration) (time.Duration, error) {
	value := getenv(key, "")
	if value == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s должен быть положительной длительностью", key)
	}
	return d, nil
}

func intEnv(key string, fallback int) (int, error) {
	value := getenv(key, "")
	if value == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s должен быть положительным целым числом", key)
	}
	return n, nil
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
