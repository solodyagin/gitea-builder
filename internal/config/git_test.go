package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadGitCAFile(t *testing.T) {
	t.Setenv("SECRET_KEY", strings.Repeat("01", 32))
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("DATABASE_PASSWORD_FILE", "")
	for _, scenario := range []struct{ name, yaml, environment, want string }{
		{"default", "{}", "", ""},
		{"yaml", "builder:\n  git_ca_file: /certs/company.pem", "", "/certs/company.pem"},
		{"environment", "builder:\n  git_ca_file: /certs/company.pem", "/certs/override.pem", "/certs/override.pem"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Setenv("BUILDER_GIT_CA_FILE", scenario.environment)
			filename := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(filename, []byte(scenario.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			settings, err := Load(filename)
			if err != nil {
				t.Fatal(err)
			}
			if settings.Builder.GitCAFile != scenario.want {
				t.Fatalf("Git CA file = %q, want %q", settings.Builder.GitCAFile, scenario.want)
			}
		})
	}
}

func TestLoadBuilderImage(t *testing.T) {
	t.Setenv("SECRET_KEY", strings.Repeat("01", 32))
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("DATABASE_PASSWORD_FILE", "")
	for _, scenario := range []struct{ name, yaml, environment, want string }{
		{"default", "{}", "", "gitea-builder:2026-10-30.1"},
		{"yaml", "builder:\n  image: local:one\n  enable_cache: false", "", "local:one"},
		{"environment", "builder:\n  image: local:one", "local:two", "local:two"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Setenv("BUILDER_IMAGE", scenario.environment)
			filename := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(filename, []byte(scenario.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			settings, err := Load(filename)
			if err != nil {
				t.Fatal(err)
			}
			if settings.Builder.Image != scenario.want {
				t.Fatalf("image = %q, want %q", settings.Builder.Image, scenario.want)
			}
		})
	}
}
