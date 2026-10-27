package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateGoModuleSettings(t *testing.T) {
	for _, proxy := range []string{"", "direct", "off", "https://proxy.example.org/go,direct", "http://localhost:8080|https://proxy.example.org,direct"} {
		if err := ValidateGoModuleSettings(proxy, "none", "private.example.org/*,other.example.org/team"); err != nil {
			t.Errorf("valid proxy %q: %v", proxy, err)
		}
	}
	for _, proxy := range []string{"https://user:secret@proxy.example.org", "https://proxy.example.org?token=secret", "https://proxy.example.org?", "https://proxy.example.org#", "file:///cache", "proxy.example.org", "https://", "https://proxy.example.org,,direct", "|direct", "direct|", "https://proxy.example.org\n", " https://proxy.example.org"} {
		if err := ValidateGoModuleSettings(proxy, "", ""); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("unsafe proxy validation %q: %v", proxy, err)
		}
	}
	for _, settings := range [][3]string{{"", "bad\x00pattern", ""}, {"", "", "bad\npattern"}, {"", "bad\x7fpattern", ""}} {
		if err := ValidateGoModuleSettings(settings[0], settings[1], settings[2]); err == nil {
			t.Error("control character accepted")
		}
	}
}

func TestLoadGoModuleSettings(t *testing.T) {
	t.Setenv("SECRET_KEY", strings.Repeat("01", 32))
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("DATABASE_PASSWORD_FILE", "")
	for _, scenario := range []struct {
		name, yaml, proxy, noProxy, noSumDB string
		invalid                             bool
	}{
		{name: "defaults", yaml: "{}"},
		{name: "yaml", yaml: "builder:\n  go_proxy: https://proxy.example.org\n  go_no_proxy: none\n  go_no_sum_db: private.example.org/*"},
		{name: "env", yaml: "builder:\n  go_proxy: https://old.example.org\n  go_no_proxy: old\n  go_no_sum_db: old", proxy: "https://new.example.org|direct", noProxy: "none", noSumDB: "new.example.org/*"},
		{name: "invalid yaml", yaml: "builder:\n  go_proxy: https://user:secret@proxy.example.org", invalid: true},
		{name: "invalid env", yaml: "{}", noSumDB: "bad\npattern", invalid: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Setenv("BUILDER_GOPROXY", scenario.proxy)
			t.Setenv("BUILDER_GONOPROXY", scenario.noProxy)
			t.Setenv("BUILDER_GONOSUMDB", scenario.noSumDB)
			filename := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(filename, []byte(scenario.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			configuration, err := Load(filename)
			if scenario.invalid {
				if err == nil {
					t.Fatal("invalid setting accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := [3]string{scenario.proxy, scenario.noProxy, scenario.noSumDB}
			if scenario.name == "yaml" {
				want = [3]string{"https://proxy.example.org", "none", "private.example.org/*"}
			}
			got := [3]string{configuration.Builder.GoProxy, configuration.Builder.GoNoProxy, configuration.Builder.GoNoSumDB}
			if got != want {
				t.Fatalf("settings %v, want %v", got, want)
			}
		})
	}
}
