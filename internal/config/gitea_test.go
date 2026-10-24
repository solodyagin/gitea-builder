package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGiteaValidationAndRepositoryBoundary(t *testing.T) {
	valid := Gitea{Enabled: true, URL: "https://git.example/gitea", BuilderURL: "https://builder.example", Token: "private-token", Repositories: []string{"team/repo"}}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, cloneURL := range []string{"https://git.example/gitea/team/repo.git", "https://git.example/gitea/TEAM/Repo", "https://git.example/gitea/team/repo/"} {
		if _, ok := valid.Repository(cloneURL); !ok {
			t.Fatalf("allowed clone URL rejected: %s", cloneURL)
		}
	}
	for _, cloneURL := range []string{
		"https://other.example/gitea/team/repo.git", "http://git.example/gitea/team/repo.git", "https://git.example:444/gitea/team/repo.git",
		"https://git.example/gitea/team/other.git", "https://git.example/team/repo.git", "https://git.example/gitea2/team/repo.git",
		"https://user:secret@git.example/gitea/team/repo.git", "https://git.example/gitea/team/repo.git?token=secret", "https://git.example/gitea/team/repo.git?",
		"https://git.example/gitea/team/repo.git#secret", "https://git.example/gitea/team/%72epo.git", "https://git.example/gitea/team/repo/../other",
		"https://git.example/gitea/team/repo%2f.git", "git@git.example:team/repo.git", "ssh://git@git.example/team/repo.git", ":invalid",
	} {
		if _, ok := valid.Repository(cloneURL); ok {
			t.Fatalf("untrusted clone URL accepted: %s", cloneURL)
		}
	}
	for _, mutate := range []func(*Gitea){
		func(settings *Gitea) { settings.URL = "https://user:secret@git.example" },
		func(settings *Gitea) { settings.URL = "https://git.example/../escape" },
		func(settings *Gitea) { settings.URL = "https://git.example?token=secret" },
		func(settings *Gitea) { settings.URL = "https://git.example?" },
		func(settings *Gitea) { settings.URL = "https://git.example/%2e%2e" },
		func(settings *Gitea) { settings.URL = "https://git.example/#fragment" },
		func(settings *Gitea) { settings.BuilderURL = "file:///tmp/builder" },
		func(settings *Gitea) { settings.BuilderURL = "https://builder.example/with space" },
		func(settings *Gitea) { settings.Token = "" },
		func(settings *Gitea) { settings.Token = "secret\ninjected" },
		func(settings *Gitea) { settings.Repositories = nil },
		func(settings *Gitea) { settings.Repositories = []string{"team/.."} },
		func(settings *Gitea) { settings.Repositories = []string{"team/repo/extra"} },
	} {
		settings := valid
		mutate(&settings)
		if settings.Validate() == nil {
			t.Fatal("invalid Gitea configuration accepted")
		}
	}
	encoded, err := json.Marshal(valid)
	if err != nil || strings.Contains(string(encoded), valid.Token) {
		t.Fatal("configuration exposed token", err)
	}
}

func TestGiteaTokenEnvironmentAndFile(t *testing.T) {
	t.Setenv("SECRET_KEY", strings.Repeat("01", 32))
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("DATABASE_PASSWORD_FILE", "")
	t.Setenv("GITEA_TOKEN", "")
	t.Setenv("GITEA_TOKEN_FILE", "")
	filename := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(filename, []byte("gitea:\n  enabled: true\n  url: https://git.example\n  builder_url: https://builder.example\n  repositories: [team/repo]\n  token: ignored-yaml-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(filename); err == nil || strings.Contains(err.Error(), "ignored-yaml-secret") {
		t.Fatal("YAML token accepted or leaked")
	}
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("file-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITEA_TOKEN_FILE", tokenFile)
	settings, err := Load(filename)
	if err != nil || settings.Gitea.Token != "file-token" {
		t.Fatal("secret file not loaded", err)
	}
	t.Setenv("GITEA_TOKEN", "environment-token")
	t.Setenv("GITEA_TOKEN_FILE", "/nonexistent")
	settings, err = Load(filename)
	if err != nil || settings.Gitea.Token != "environment-token" {
		t.Fatal("environment did not take precedence", err)
	}
	t.Setenv("GITEA_TOKEN", "")
	if _, err = Load(filename); err == nil {
		t.Fatal("missing token file accepted")
	}
	if err := os.WriteFile(filename, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	settings, err = Load(filename)
	if err != nil || settings.Gitea.Enabled {
		t.Fatal("disabled integration needs no token", err)
	}
}
