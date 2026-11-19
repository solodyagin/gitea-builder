//go:build tools

package main

import (
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseArguments(t *testing.T) {
	for _, scenario := range []struct {
		name      string
		arguments []string
		command   string
		static    bool
		wantError bool
	}{
		{name: "default", command: "build"},
		{name: "build", arguments: []string{"build"}, command: "build"},
		{name: "clean", arguments: []string{"clean"}, command: "clean"},
		{name: "short static", arguments: []string{"-s", "build"}, command: "build", static: true},
		{name: "long static", arguments: []string{"build", "--static"}, command: "build", static: true},
		{name: "unknown", arguments: []string{"unknown"}, wantError: true},
		{name: "multiple commands", arguments: []string{"build", "clean"}, wantError: true},
		{name: "static clean", arguments: []string{"clean", "-s"}, wantError: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			command, static, err := parseArguments(scenario.arguments)
			if (err != nil) != scenario.wantError {
				t.Fatalf("error = %v, wantError = %v", err, scenario.wantError)
			}
			if !scenario.wantError && (command != scenario.command || static != scenario.static) {
				t.Fatalf("got (%q, %v), want (%q, %v)", command, static, scenario.command, scenario.static)
			}
		})
	}
}

func TestClean(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("bin/nested", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("bin/nested/artifact", []byte("test"), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := run([]string{"clean"}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat("bin"); !os.IsNotExist(err) {
			t.Fatalf("bin still exists or cannot be checked: %v", err)
		}
	}
}

func TestCleanError(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("проверка прав использует Linux")
	}
	if os.Geteuid() == 0 {
		t.Skip("root обходит права каталога")
	}
	t.Chdir(t.TempDir())
	if err := os.Mkdir("bin", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(".", 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(".", 0o755); err != nil {
			t.Error(err)
		}
	})
	if err := run([]string{"clean"}); err == nil {
		t.Fatal("expected removal error")
	}
}

func TestBuildOverrides(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("сборка поддерживается только на Linux")
	}
	for _, static := range []bool{false, true} {
		t.Run(map[bool]string{false: "normal", true: "static"}[static], func(t *testing.T) {
			directory := t.TempDir()
			t.Chdir(directory)
			goCommand := filepath.Join(directory, "custom-go")
			script := "#!/bin/sh\nprintf '%s\\n' \"$GOOS/$GOARCH/$CGO_ENABLED\" \"$@\" >> commands\n"
			if err := os.WriteFile(goCommand, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("GO", goCommand)
			t.Setenv("VERSION", "custom-version")
			if err := build(static, currentVersion()); err != nil {
				t.Fatal(err)
			}
			output, err := os.ReadFile("commands")
			if err != nil {
				t.Fatal(err)
			}
			commands := string(output)
			for _, expected := range []string{"linux/" + runtime.GOARCH + "/1", "-trimpath", "bin/server", "bin/acli", "./cmd/server", "./cmd/acli"} {
				wantCount := 1
				if expected == "-trimpath" || strings.HasPrefix(expected, "linux/") {
					wantCount = 2
				}
				if strings.Count(commands, expected) != wantCount {
					t.Errorf("unexpected command count for %q: %s", expected, commands)
				}
			}
			if strings.Count(commands, "gitea-builder/internal/buildinfo.version=custom-version") != 1 {
				t.Errorf("version must be embedded only in server: %s", commands)
			}
			if strings.Contains(commands, "-extldflags '-static'") != static || strings.Contains(commands, "osusergo,netgo") != static {
				t.Errorf("unexpected static flags: %s", commands)
			}
		})
	}
}

func TestVersionWithoutGit(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("VERSION", "")
	if err := os.Unsetenv("VERSION"); err != nil {
		t.Fatal(err)
	}
	if version := currentVersion(); version != "dev" {
		t.Fatalf("version = %q, want dev", version)
	}
}

func TestCommands(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("подставные инструменты используют /bin/sh и Linux-сборку")
	}
	buildSteps := []string{
		"custom-pnpm|original|0|--dir|frontend|install|--frozen-lockfile|",
		"custom-pnpm|original|0|--dir|frontend|run|build|",
		"custom-go|original|1|build|-trimpath|-ldflags|-X 'gitea-builder/internal/buildinfo.version=fixture-version'|-o|bin/server|./cmd/server|",
		"custom-go|original|1|build|-trimpath|-o|bin/acli|./cmd/acli|",
	}
	for _, scenario := range []struct {
		command string
		steps   []string
	}{
		{command: "all", steps: buildSteps},
		{command: "build", steps: buildSteps},
		{command: "build-web", steps: buildSteps[:2]},
		{command: "test", steps: []string{
			"custom-go|original|0|test|-tags|tools|-race|.|",
			"custom-go|original|0|test|-race|-coverprofile=coverage.out|./...|",
			"custom-go|original|0|tool|cover|-func=coverage.out|",
		}},
		{command: "test-web", steps: []string{"custom-pnpm|original|0|--dir|frontend|test|"}},
		{command: "test-e2e", steps: []string{
			"custom-go|original|0|test|-tags=e2e|-timeout=15m|-v|./test/e2e|",
			"custom-pnpm|original|0|--dir|frontend|exec|playwright|test|",
		}},
		{command: "check-docs", steps: []string{"custom-pnpm|original|0|--dir|frontend|run|check:docs|"}},
		{command: "lint", steps: []string{"golangci-lint|original|0|run|", "custom-pnpm|original|0|--dir|frontend|run|lint|"}},
		{command: "migrate", steps: []string{"custom-go|original|0|run|./cmd/acli|--config=config.yaml|migrate|up|"}},
		{command: "run", steps: []string{"custom-go|original|0|run|./cmd/server|"}},
		{command: "builder-image", steps: []string{"docker|original|0|build|-f|build/builder/Dockerfile|-t|fixture-builder|.|"}},
		{command: "docker", steps: []string{"docker|original|0|build|-f|build/package/Dockerfile|--build-arg|VERSION=fixture-version|-t|gitea-builder:local|.|"}},
		{command: "fmt", steps: []string{"custom-go|original|0|fmt|./...|", "custom-go|-tags=e2e|0|fmt|./test/e2e|"}},
	} {
		t.Run(scenario.command, func(t *testing.T) {
			directory := t.TempDir()
			t.Chdir(directory)
			t.Setenv("PATH", directory)
			t.Setenv("GO", filepath.Join(directory, "custom-go"))
			t.Setenv("PNPM", filepath.Join(directory, "custom-pnpm"))
			t.Setenv("VERSION", "fixture-version")
			t.Setenv("BUILDER_IMAGE", "fixture-builder")
			t.Setenv("GOFLAGS", "original")
			t.Setenv("CGO_ENABLED", "0")
			t.Setenv("FAIL_TOOL", "")
			script := "#!/bin/sh\nprintf '%s|' \"${0##*/}\" \"$GOFLAGS\" \"$CGO_ENABLED\" \"$@\" >> trace\nprintf '\\n' >> trace\nif [ \"${0##*/}\" = \"$FAIL_TOOL\" ]; then exit 23; fi\n"
			for _, name := range []string{"custom-go", "custom-pnpm", "docker", "golangci-lint"} {
				if err := os.WriteFile(name, []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			profile := "mode: atomic\n"
			for _, name := range []string{"queue", "builder", "deployer"} {
				profile += "gitea-builder/internal/" + name + "/file.go:1.1,2.1 1 1\n"
			}
			if err := os.WriteFile("coverage.out", []byte(profile), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{scenario.command}); err != nil {
				t.Fatal(err)
			}
			trace, err := os.ReadFile("trace")
			if err != nil {
				t.Fatal(err)
			}
			if string(trace) != strings.Join(scenario.steps, "\n")+"\n" {
				t.Fatalf("unexpected invocations:\n%s\nwant:\n%s", trace, strings.Join(scenario.steps, "\n"))
			}
			if os.Getenv("GOFLAGS") != "original" || os.Getenv("CGO_ENABLED") != "0" {
				t.Fatal("command changed parent environment")
			}
			if err := os.Remove("trace"); err != nil {
				t.Fatal(err)
			}
			t.Setenv("FAIL_TOOL", strings.Split(scenario.steps[0], "|")[0])
			err = run([]string{scenario.command})
			if err == nil || exitCode(err) != 23 {
				t.Fatalf("expected process exit 23, got %v", err)
			}
			trace, err = os.ReadFile("trace")
			if err != nil {
				t.Fatal(err)
			}
			if string(trace) != scenario.steps[0]+"\n" {
				t.Fatalf("commands continued after failure: %s", trace)
			}
		})
	}
}

func TestAllCommandArguments(t *testing.T) {
	for _, command := range strings.Split(availableCommands, ", ") {
		parsed, static, err := parseArguments([]string{command})
		if err != nil || parsed != command || static {
			t.Errorf("command %s: got %q, %v, %v", command, parsed, static, err)
		}
		_, _, err = parseArguments([]string{command, "--static"})
		if (err == nil) != (command == "all" || command == "build") {
			t.Errorf("command %s: unexpected static validation: %v", command, err)
		}
	}
}

func TestInitialize(t *testing.T) {
	for _, existing := range []string{"none", "config", "env", "both"} {
		t.Run(existing, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.Mkdir("configs", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile("configs/config.example.yaml", []byte("example\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if existing == "config" || existing == "both" {
				if err := os.WriteFile("config.yaml", []byte("custom\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				// При существующем конфиге пример не должен читаться.
				if err := os.Remove("configs/config.example.yaml"); err != nil {
					t.Fatal(err)
				}
			}
			if existing == "env" || existing == "both" {
				if err := os.WriteFile(".env", []byte("custom secret\n"), 0o640); err != nil {
					t.Fatal(err)
				}
			}
			var output strings.Builder
			if err := initialize(&output); err != nil {
				t.Fatal(err)
			}
			configuration, err := os.ReadFile("config.yaml")
			if err != nil {
				t.Fatal(err)
			}
			wantConfiguration := "example\n"
			if existing == "config" || existing == "both" {
				wantConfiguration = "custom\n"
			}
			if string(configuration) != wantConfiguration {
				t.Fatalf("configuration = %q", configuration)
			}
			environment, err := os.ReadFile(".env")
			if err != nil {
				t.Fatal(err)
			}
			metadata, err := os.Stat(".env")
			if err != nil {
				t.Fatal(err)
			}
			if existing == "env" || existing == "both" {
				if string(environment) != "custom secret\n" {
					t.Fatal("existing env overwritten")
				}
			} else {
				if runtime.GOOS != "windows" && metadata.Mode().Perm() != 0o600 {
					t.Fatalf("env permissions: %v", metadata.Mode())
				}
				lines := strings.Split(strings.TrimSpace(string(environment)), "\n")
				if len(lines) != 4 {
					t.Fatal("expected four keys")
				}
				seen := make(map[string]bool)
				for index, key := range []string{"SECRET_KEY", "JWT_SECRET", "ADMIN_PASSWORD", "POSTGRES_PASSWORD"} {
					name, value, found := strings.Cut(lines[index], "=")
					decoded, err := hex.DecodeString(value)
					if !found || name != key || err != nil || len(decoded) != 32 || seen[value] || strings.Contains(output.String(), value) {
						t.Fatalf("invalid or exposed secret for %s", key)
					}
					seen[value] = true
				}
			}
			secretsMetadata, err := os.Stat("secrets")
			if err != nil || !secretsMetadata.IsDir() {
				t.Fatalf("secrets directory: %v", err)
			}
			if runtime.GOOS != "windows" && secretsMetadata.Mode().Perm() != 0o700 {
				t.Fatalf("secrets permissions: %v", secretsMetadata.Mode())
			}
			if err := initialize(&output); err != nil {
				t.Fatal(err)
			}
			repeated, err := os.ReadFile(".env")
			if err != nil || string(repeated) != string(environment) {
				t.Fatal("repeated init changed env")
			}
			if strings.Contains(output.String(), "custom secret") {
				t.Fatal("existing secret exposed")
			}
		})
	}
}

func TestInitializeErrors(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := initialize(io.Discard); err == nil {
		t.Fatal("missing configuration example must fail")
	}
	if err := os.WriteFile("config.yaml", []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("secrets", []byte("blocking file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := initialize(io.Discard); err == nil {
		t.Fatal("invalid secrets directory must fail")
	}
}

func TestCoverage(t *testing.T) {
	for _, scenario := range []struct {
		name      string
		mode      string
		covered   string
		uncovered string
		suffix    string
		omit      string
		wantError bool
	}{
		{name: "threshold", mode: "atomic", covered: "7", uncovered: "3"},
		{name: "above", mode: "count", covered: "8", uncovered: "2"},
		{name: "below", mode: "set", covered: "6", uncovered: "4", wantError: true},
		{name: "zero hits", mode: "atomic", covered: "0", uncovered: "10", wantError: true},
		{name: "no statements", mode: "atomic", covered: "0", uncovered: "0", wantError: true},
		{name: "missing package", mode: "atomic", covered: "7", uncovered: "3", omit: "queue", wantError: true},
		{name: "invalid mode", mode: "invalid", covered: "7", uncovered: "3", wantError: true},
		{name: "negative count", mode: "atomic", covered: "-1", uncovered: "3", wantError: true},
		{name: "invalid number", mode: "atomic", covered: "oops", uncovered: "3", wantError: true},
		{name: "malformed record", mode: "atomic", covered: "7", uncovered: "3", suffix: "garbage\n", wantError: true},
		{name: "malformed location", mode: "atomic", covered: "7", uncovered: "3", suffix: "file:invalid 1 1\n", wantError: true},
		{name: "negative hits", mode: "atomic", covered: "7", uncovered: "3", suffix: "file.go:1.1,2.1 1 -1\n", wantError: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			profile := "mode: " + scenario.mode + "\n"
			for _, name := range []string{"queue", "builder", "deployer"} {
				if name != scenario.omit {
					profile += "gitea-builder/internal/" + name + "/one.go:1.1,2.1 " + scenario.covered + " 5\n"
					profile += "gitea-builder/internal/" + name + "/two.go:1.1,2.1 " + scenario.uncovered + " 0\n"
				}
			}
			var output strings.Builder
			err := checkCoverage(strings.NewReader(profile+scenario.suffix), &output)
			if (err != nil) != scenario.wantError {
				t.Fatalf("error = %v, wantError = %v", err, scenario.wantError)
			}
			if !scenario.wantError && !strings.Contains(output.String(), "deployer:") {
				t.Fatal("missing coverage summary")
			}
		})
	}
	for _, profile := range []string{"", "mode: atomic\n"} {
		if err := checkCoverage(strings.NewReader(profile), io.Discard); err == nil {
			t.Fatalf("empty profile %q accepted", profile)
		}
	}
}
