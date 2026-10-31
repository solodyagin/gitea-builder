package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadBuildCache(t *testing.T) {
	t.Setenv("SECRET_KEY", strings.Repeat("01", 32))
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("DATABASE_PASSWORD_FILE", "")
	for _, scenario := range []struct {
		name, yaml       string
		enabled, invalid bool
	}{
		{name: "defaults", yaml: "{}", enabled: true},
		{name: "enabled", yaml: "builder:\n  enable_cache: true", enabled: true},
		{name: "disabled", yaml: "builder:\n  enable_cache: false"},
		{name: "negative budget", yaml: "builder:\n  cache:\n    max_bytes: -1", invalid: true},
		{name: "zero ttl", yaml: "builder:\n  cache:\n    idle_ttl: 0s", invalid: true},
		{name: "short interval", yaml: "builder:\n  cache:\n    cleanup_interval: 1s", invalid: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(scenario.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			configuration, err := Load(path)
			if scenario.invalid {
				if err == nil {
					t.Fatal("accepted invalid settings")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if configuration.Builder.EnableCache != scenario.enabled {
				t.Fatal("wrong enable_cache")
			}
			if configuration.Builder.Cache != (BuildCache{MaxBytes: 10 * 1024 * 1024 * 1024, IdleTTL: 720 * time.Hour, CleanupInterval: time.Hour}) {
				t.Fatal(configuration.Builder.Cache)
			}
		})
	}
	if err := (BuildCache{MaxBytes: 0, IdleTTL: time.Hour, CleanupInterval: time.Minute}).Validate(); err != nil {
		t.Fatal(err)
	}
}
