package config

import (
	"errors"
	"time"
)

type Retention struct {
	Enabled       bool          `yaml:"enabled" json:"enabled"`
	Interval      time.Duration `yaml:"interval" json:"-"`
	ArtifactDays  int           `yaml:"artifact_days" json:"artifact_days"`
	LogDays       int           `yaml:"log_days" json:"log_days"`
	KeepArtifacts int           `yaml:"keep_artifacts" json:"keep_artifacts"`
	MaxBytes      int64         `yaml:"max_bytes" json:"max_bytes"`
	MinFreeBytes  int64         `yaml:"min_free_bytes" json:"min_free_bytes"`
}

// Validate проверяет пределы хранения; выключенный планировщик не отключает ручной предпросмотр.
func (settings Retention) Validate() error {
	if settings.Interval < time.Minute || settings.KeepArtifacts < 1 || settings.KeepArtifacts > 100000 || settings.ArtifactDays < 0 || settings.ArtifactDays > 36500 || settings.LogDays < 0 || settings.LogDays > 36500 || settings.MaxBytes < 0 || settings.MinFreeBytes < 0 {
		return errors.New("invalid retention interval, age, count or disk limits")
	}
	return nil
}
