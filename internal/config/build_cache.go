package config

import (
	"errors"
	"time"
)

type BuildCache struct {
	MaxBytes        int64         `yaml:"max_bytes"`
	IdleTTL         time.Duration `yaml:"idle_ttl"`
	CleanupInterval time.Duration `yaml:"cleanup_interval"`
}

// Validate проверяет бюджет и интервалы обслуживания постоянного кэша.
func (settings BuildCache) Validate() error {
	if settings.MaxBytes < 0 || settings.IdleTTL < time.Minute || settings.CleanupInterval < time.Minute {
		return errors.New("invalid builder cache budget, idle TTL or cleanup interval")
	}
	return nil
}
