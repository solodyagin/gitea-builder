//go:build tools

package main

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// main запускает команду проекта и сохраняет код завершения дочернего процесса.
func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(exitCode(err))
	}
}

// exitCode извлекает код дочернего процесса; внутренние ошибки дают код 1.
func exitCode(err error) int {
	var processError *exec.ExitError
	if errors.As(err, &processError) && processError.ExitCode() > 0 {
		return processError.ExitCode()
	}
	return 1
}

const availableCommands = "all, build, build-web, clean, test, test-web, test-e2e, check-docs, lint, migrate, run, builder-image, docker, init, fmt"

// run проверяет аргументы и выполняет выбранную команду из корня репозитория.
func run(arguments []string) error {
	command, static, err := parseArguments(arguments)
	if err != nil {
		return err
	}
	goCommand := tool("GO", "go")
	pnpmCommand := tool("PNPM", "pnpm")
	switch command {
	case "build", "all":
		if runtime.GOOS != "linux" {
			return fmt.Errorf("сборка поддерживается только на Linux, текущая ОС: %s", runtime.GOOS)
		}
		version := currentVersion()
		if err := run([]string{"build-web"}); err != nil {
			return err
		}
		return build(static, version)
	case "build-web":
		return runCommands(
			toolCommand{name: pnpmCommand, arguments: []string{"--dir", "frontend", "install", "--frozen-lockfile"}},
			toolCommand{name: pnpmCommand, arguments: []string{"--dir", "frontend", "run", "build"}},
		)
	case "clean":
		if err := os.RemoveAll("bin"); err != nil {
			return fmt.Errorf("очистка bin: %w", err)
		}
		return nil
	case "test":
		if err := runCommands(
			toolCommand{name: goCommand, arguments: []string{"test", "-tags", "tools", "-race", "."}},
			toolCommand{name: goCommand, arguments: []string{"test", "-race", "-coverprofile=coverage.out", "./..."}},
			toolCommand{name: goCommand, arguments: []string{"tool", "cover", "-func=coverage.out"}},
		); err != nil {
			return err
		}
		profile, err := os.Open("coverage.out")
		if err != nil {
			return err
		}
		defer profile.Close()
		return checkCoverage(profile, os.Stdout)
	case "test-web":
		return runCommands(toolCommand{name: pnpmCommand, arguments: []string{"--dir", "frontend", "test"}})
	case "test-e2e":
		return runCommands(
			toolCommand{name: goCommand, arguments: []string{"test", "-tags=e2e", "-timeout=15m", "-v", "./test/e2e"}},
			toolCommand{name: pnpmCommand, arguments: []string{"--dir", "frontend", "exec", "playwright", "test"}},
		)
	case "check-docs":
		return runCommands(toolCommand{name: pnpmCommand, arguments: []string{"--dir", "frontend", "run", "check:docs"}})
	case "lint":
		return runCommands(
			toolCommand{name: "golangci-lint", arguments: []string{"run"}},
			toolCommand{name: pnpmCommand, arguments: []string{"--dir", "frontend", "run", "lint"}},
		)
	case "migrate":
		return runCommands(toolCommand{name: goCommand, arguments: []string{"run", "./cmd/acli", "--config=config.yaml", "migrate", "up"}})
	case "run":
		return runCommands(toolCommand{name: goCommand, arguments: []string{"run", "./cmd/server"}})
	case "builder-image":
		return runCommands(toolCommand{name: "docker", arguments: []string{"build", "-f", "build/builder/Dockerfile", "-t", tool("BUILDER_IMAGE", "gitea-builder:2026-10-30.1"), "."}})
	case "docker":
		return runCommands(toolCommand{name: "docker", arguments: []string{"build", "-f", "build/package/Dockerfile", "--build-arg", "VERSION=" + currentVersion(), "-t", "gitea-builder:local", "."}})
	case "init":
		return initialize(os.Stdout)
	case "fmt":
		return runCommands(
			toolCommand{name: goCommand, arguments: []string{"fmt", "./..."}},
			toolCommand{name: goCommand, arguments: []string{"fmt", "./test/e2e"}, environment: []string{"GOFLAGS=-tags=e2e"}},
		)
	}
	return fmt.Errorf("неизвестная команда %q", command)
}

// tool выбирает явно заданный исполняемый файл или значение по умолчанию.
func tool(variable, fallback string) string {
	if value := os.Getenv(variable); value != "" {
		return value
	}
	return fallback
}

type toolCommand struct {
	name        string
	arguments   []string
	environment []string
}

// runCommands последовательно запускает инструменты без shell и прекращает работу при первой ошибке.
func runCommands(commands ...toolCommand) error {
	for _, invocation := range commands {
		command := exec.Command(invocation.name, invocation.arguments...)
		command.Env = append(os.Environ(), invocation.environment...)
		command.Stdin = os.Stdin
		command.Stdout = os.Stdout
		command.Stderr = os.Stderr
		if err := command.Run(); err != nil {
			return fmt.Errorf("%s: %w", invocation.name, err)
		}
	}
	return nil
}

// parseArguments распознаёт команды и статическую линковку; отклоняет неоднозначные аргументы до выполнения.
func parseArguments(arguments []string) (string, bool, error) {
	command := ""
	static := false
	for _, argument := range arguments {
		switch argument {
		case "-s", "--static":
			static = true
		case "all", "build", "build-web", "clean", "test", "test-web", "test-e2e", "check-docs", "lint", "migrate", "run", "builder-image", "docker", "init", "fmt":
			if command != "" {
				return "", false, fmt.Errorf("укажите только одну команду")
			}
			command = argument
		default:
			return "", false, fmt.Errorf("неизвестный аргумент %q; доступны %s; флаги -s и --static для build/all", argument, availableCommands)
		}
	}
	if command == "" {
		command = "build"
	}
	if static && command != "build" && command != "all" {
		return "", false, fmt.Errorf("статическая линковка применима только к build/all")
	}
	return command, static, nil
}

// build последовательно собирает сервер и CLI с CGO; версию встраивает только в сервер.
func build(static bool, version string) error {
	goCommand := os.Getenv("GO")
	if goCommand == "" {
		goCommand = "go"
	}
	if err := os.MkdirAll("bin", 0o755); err != nil {
		return fmt.Errorf("создание bin: %w", err)
	}

	for _, target := range []string{"server", "acli"} {
		arguments := []string{"build", "-trimpath"}
		var linkerFlags []string
		if target == "server" {
			linkerFlags = append(linkerFlags, "-X 'gitea-builder/internal/buildinfo.version="+version+"'")
		}
		if static {
			arguments = append(arguments, "-tags", "osusergo,netgo")
			linkerFlags = append(linkerFlags, "-extldflags '-static'")
		}
		if len(linkerFlags) > 0 {
			arguments = append(arguments, "-ldflags", strings.Join(linkerFlags, " "))
		}
		arguments = append(arguments, "-o", filepath.Join("bin", target), "./cmd/"+target)
		if err := runCommands(toolCommand{
			name: goCommand, arguments: arguments,
			environment: []string{"GOOS=linux", "GOARCH=" + runtime.GOARCH, "CGO_ENABLED=1"},
		}); err != nil {
			return fmt.Errorf("сборка %s: %w", target, err)
		}
	}
	return nil
}

// currentVersion учитывает явный VERSION, затем git describe; без Git-метаданных возвращает dev.
func currentVersion() string {
	if version, exists := os.LookupEnv("VERSION"); exists {
		return version
	}
	output, err := exec.Command("git", "describe", "--tags", "--long", "--always", "--dirty").Output()
	if err != nil || strings.TrimSpace(string(output)) == "" {
		return "dev"
	}
	return strings.TrimSpace(string(output))
}

// initialize создаёт только отсутствующие настройки и секреты, не раскрывая их в выводе.
func initialize(output io.Writer) error {
	if _, err := os.Lstat("config.yaml"); errors.Is(err, os.ErrNotExist) {
		configuration, err := os.ReadFile("configs/config.example.yaml")
		if err != nil {
			return err
		}
		if _, err := createFile("config.yaml", configuration, 0o644); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	if _, err := os.Lstat(".env"); errors.Is(err, os.ErrNotExist) {
		var content strings.Builder
		for _, key := range []string{"SECRET_KEY", "JWT_SECRET", "ADMIN_PASSWORD", "POSTGRES_PASSWORD"} {
			secret := make([]byte, 32)
			if _, err := rand.Read(secret); err != nil {
				return err
			}
			fmt.Fprintf(&content, "%s=%s\n", key, hex.EncodeToString(secret))
		}
		created, err := createFile(".env", []byte(content.String()), 0o600)
		if err != nil {
			return err
		}
		if created {
			fmt.Fprintln(output, "Создан .env (0600). ADMIN_PASSWORD сохранён в файле.")
		} else {
			fmt.Fprintln(output, "Существующий .env сохранён.")
		}
	} else if err != nil {
		return err
	} else {
		fmt.Fprintln(output, "Существующий .env сохранён.")
	}
	return os.MkdirAll("secrets", 0o700)
}

// createFile эксклюзивно создаёт файл, сохраняет существующий и удаляет незавершённый при ошибке записи.
func createFile(filename string, content []byte, permissions os.FileMode) (bool, error) {
	file, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, permissions)
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, writeError := file.Write(content)
	closeError := file.Close()
	if err := errors.Join(writeError, closeError); err != nil {
		return false, errors.Join(err, os.Remove(filename))
	}
	return true, nil
}

// checkCoverage проверяет профиль Go и порог покрытия операторов трёх критических пакетов.
func checkCoverage(profile io.Reader, output io.Writer) error {
	scanner := bufio.NewScanner(profile)
	if !scanner.Scan() {
		return fmt.Errorf("отсутствует заголовок профиля покрытия: %w", errors.Join(scanner.Err(), errors.New("пустой профиль")))
	}
	switch scanner.Text() {
	case "mode: set", "mode: count", "mode: atomic":
	default:
		return fmt.Errorf("некорректный заголовок профиля покрытия")
	}
	type coverage struct {
		covered uint64
		total   uint64
	}
	counts := make(map[string]coverage)
	locationPattern := regexp.MustCompile(`^(.+):[1-9][0-9]*\.[1-9][0-9]*,[1-9][0-9]*\.[1-9][0-9]*$`)
	lineNumber := 1
	for scanner.Scan() {
		lineNumber++
		fields := strings.Fields(scanner.Text())
		if len(fields) != 3 || !locationPattern.MatchString(fields[0]) {
			return fmt.Errorf("некорректная строка профиля покрытия %d", lineNumber)
		}
		statements, statementsError := strconv.ParseUint(fields[1], 10, 32)
		hits, hitsError := strconv.ParseUint(fields[2], 10, 64)
		if statementsError != nil || hitsError != nil {
			return fmt.Errorf("некорректные счётчики покрытия в строке %d", lineNumber)
		}
		packagePath := fields[0][:strings.LastIndex(fields[0], "/")+1]
		packagePath = strings.TrimSuffix(packagePath, "/")
		count := counts[packagePath]
		count.total += statements
		if hits > 0 {
			count.covered += statements
		}
		counts[packagePath] = count
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	failed := false
	for _, packageName := range []string{"queue", "builder", "deployer"} {
		count := counts["gitea-builder/internal/"+packageName]
		percent := float64(0)
		if count.total > 0 {
			percent = float64(count.covered) / float64(count.total) * 100
		}
		fmt.Fprintf(output, "%s: %.1f%% (required: 70%%)\n", packageName, percent)
		failed = failed || percent < 70
	}
	if failed {
		return fmt.Errorf("покрытие queue, builder и deployer должно быть не ниже 70%%")
	}
	return nil
}
