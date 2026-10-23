package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRetentionDefaultsAndValidation(t *testing.T) {
	t.Setenv("SECRET_KEY", strings.Repeat("01", 32))
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("DATABASE_PASSWORD_FILE", "")
	filename := filepath.Join(t.TempDir(), "config.yaml")
	os.WriteFile(filename, []byte("{}"), 0o600)
	settings, err := Load(filename)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Retention.Enabled || settings.Retention.KeepArtifacts != 20 || settings.Retention.ArtifactDays != 30 || settings.Retention.Interval != time.Hour {
		t.Fatal(settings.Retention)
	}
	for _, policy := range []Retention{
		{Interval: time.Second, KeepArtifacts: 1},
		{Interval: time.Hour, KeepArtifacts: 0},
		{Interval: time.Hour, KeepArtifacts: 1, MaxBytes: -1},
		{Interval: time.Hour, KeepArtifacts: 1, LogDays: -1},
	} {
		if policy.Validate() == nil {
			t.Fatal("unsafe policy accepted", policy)
		}
	}
}
