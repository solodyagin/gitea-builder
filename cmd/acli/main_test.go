package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/alecthomas/kong"
)

func TestCLIEnvironment(t *testing.T) {
	for _, command := range [][]string{{"login"}, {"user", "create"}} {
		for _, useCurrent := range []bool{false, true} {
			name := command[0] + "/legacy-only"
			if useCurrent {
				name = command[0] + "/current-and-legacy"
			}
			t.Run(name, func(t *testing.T) {
				for _, suffix := range []string{"URL", "TOKEN", "PASSWORD"} {
					t.Setenv("GB_"+suffix, "legacy-value")
					t.Setenv("ACLI_"+suffix, "")
					if err := os.Unsetenv("ACLI_" + suffix); err != nil {
						t.Fatal(err)
					}
				}
				wantURL, wantToken, wantPassword := "http://localhost:8080", "", ""
				if useCurrent {
					wantURL, wantToken, wantPassword = "https://builder.example", "current-token", "current-password"
					t.Setenv("ACLI_URL", wantURL)
					t.Setenv("ACLI_TOKEN", wantToken)
					t.Setenv("ACLI_PASSWORD", wantPassword)
				}
				options := cli
				parser, err := kong.New(&options, kong.Name("acli"))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := parser.Parse(command); err != nil {
					t.Fatal(err)
				}
				if options.URL != wantURL || options.Token != wantToken {
					t.Fatal("unexpected URL or token from environment")
				}
				password := options.Login.Password
				if command[0] == "user" {
					password = options.User.Create.Password
				}
				if password != wantPassword {
					t.Fatal("unexpected password from environment")
				}
			})
		}
	}
}

func TestSessionPath(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("проверка Linux-путей конфигурации")
	}
	configDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configDir)
	if got, want := sessionPath(), filepath.Join(configDir, "gitea-builder", "session.json"); got != want {
		t.Fatalf("sessionPath() = %q, want %q", got, want)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	if _, err := os.UserConfigDir(); err == nil {
		t.Fatal("expected unavailable user config directory")
	}
	if got := sessionPath(); got != ".acli-session.json" {
		t.Fatalf("sessionPath() = %q, want .acli-session.json", got)
	}
}
