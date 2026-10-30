//go:build tools

package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"text/template"

	"gitea-builder/pkg/distutil"
)

type Config struct {
	Name           string           // Имя программы
	Main           string           // Путь до пакета main
	GoMinVer       distutil.Version // Минимальная поддерживаемая версия Go
	OutputTemplate string           // Шаблон имени исполняемого файла
}

var configs = []Config{
	{
		Name:           "gitea-builder",
		Main:           "./cmd/server",
		GoMinVer:       distutil.Version{Major: 1, Minor: 26, Patch: 0},
		OutputTemplate: "server_{{.GOOS}}-{{.GOARCH}}{{.EXT}}",
	},
}

func main() {
	// ----- Создаём логгер -----
	loglevel := slog.LevelInfo

	handler := slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: loglevel,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			// Кастомный формат времени: "2006-01-02 15:04:05"
			if a.Key == slog.TimeKey {
				return slog.String(slog.TimeKey, a.Value.Time().Format("2006-01-02 15:04:05"))
			}
			return a
		},
	})

	log := slog.New(handler).With("category", "builder")

	log.Info("Go version", "version", distutil.GoVersion)

	for _, config := range configs {
		if !distutil.GoVersion.AtLeast(config.GoMinVer) {
			log.Error(fmt.Sprintf("Для сборки программы %q требуется как минимум %s", config.Name, config.GoMinVer))
			os.Exit(1)
		}
	}

	// ----- Определяем директории -----
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		return
	}
	rootDir := filepath.Dir(filename)
	outputDir := filepath.Join(rootDir, "bin")

	// ----- Определяем текущую версию приложения -----
	version, _ := getCurrentVersion()
	if version == "" {
		version = "1.0.0.0"
	}

	// ----- Определяем текущий GIT-коммит -----
	commit, _ := getCurrentGitCommit()
	if commit == "" {
		commit = "unknown"
	}

	// ----- Создаём сборщик -----
	builder := distutil.NewBuilder()

	// Функция настройки сборщика для Linux
	configureLinux := func() (bool, error) {
		builder.Env["GOOS"] = "linux"
		builder.Env["GOARCH"] = "amd64"
		builder.Env["CGO_ENABLED"] = "0"
		builder.Env["EXT"] = ""
		builder.Constants["gitea-builder/internal/buildinfo.version"] = version
		return true, nil
	}

	// ----- Парсируем командную строку -----
	var static bool     // Флаг: использовать ли статическую линковку C-библиотек?
	var quit bool       // Флаг: выйти ли из сборки?
	var configured bool // Флаг: выполнена ли настройка сборщика?
	var cErr error      // Ошибка настройки сборщика

	params := os.Args[1:]
	for _, arg := range params {
		if arg == "-s" || arg == "--static" {
			static = true
			continue
		}

		if arg == "build" {
			switch runtime.GOOS {
			case "linux":
				configured, cErr = configureLinux()
			}
			break
		}

		if arg == "build_linux" {
			configured, cErr = configureLinux()
		}

		if arg == "clean" {
			cleanDirectory(outputDir, "*")
			quit = true
			break
		}
	}

	if quit {
		return
	}

	if cErr != nil {
		log.Error(fmt.Sprintf("Сборщик не настроен: %v", cErr))
		os.Exit(1)
	}

	// Если не указали ключи build*, а просто запустили как `make / go run -tags tools make.go`
	if !configured {
		switch runtime.GOOS {
		case "linux":
			configured, cErr = configureLinux()
		}
	}

	if cErr != nil {
		log.Error(fmt.Sprintf("Сборщик не настроен: %v", cErr))
		os.Exit(1)
	}

	if !configured {
		log.Error("Сборщик не настроен")
		os.Exit(1)
	}

	// Если статическая линковка
	if static {
		log.Info("Включена статическая линковка C-библиотек")
		builder.Tags = []string{"osusergo", "netgo"}
		builder.LDFlags = append(builder.LDFlags, "-extldflags '-static'")
	}

	// ----- Собираем -----
	for _, config := range configs {
		builder.Output = filepath.Join(outputDir, executeTemplate(builder.Env, config.OutputTemplate))
		builder.Target = filepath.FromSlash(config.Main)

		if err := builder.Run(); err != nil {
			log.Error(err.Error())
			os.Exit(1)
		}
	}
}

// getCurrentVersion возвращает версию из тега
func getCurrentVersion() (string, error) {
	stack := []*exec.Cmd{
		exec.Command("git", "tag", "-l"),
		exec.Command("sort", "-V"),
		exec.Command("tail", "-n1"),
	}
	var out bytes.Buffer
	if err := distutil.ChainExec(&out, stack...); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

// getCurrentGitCommit возвращает SHA1 текущего GIT-коммита
func getCurrentGitCommit() (string, error) {
	stack := []*exec.Cmd{
		exec.Command("git", "rev-parse", "HEAD"),
	}
	var out bytes.Buffer
	if err := distutil.ChainExec(&out, stack...); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

// executeTemplate
func executeTemplate(env map[string]string, base string) string {
	t, err := template.New("platform").Option("missingkey=zero").Parse(base)
	if err != nil {
		return base
	}

	buf := &strings.Builder{}
	if err := t.Execute(buf, env); err != nil {
		return base
	}

	return buf.String()
}

// cleanDirectory очищает директорию, удаляя только файлы и папки, имена которых соответствуют переданному шаблону (pattern).
// Если pattern == "" или "*", удаляется всё содержимое.
func cleanDirectory(dir string, pattern string) error {
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil
	}

	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// Пропускаем саму корневую директорию
		if path == dir {
			return nil
		}

		// Если шаблон не задан или "*" — удаляем всё
		if pattern == "" || pattern == "*" {
			return os.RemoveAll(path)
		}

		// Проверяем соответствие имени элемента шаблону
		name := filepath.Base(path)
		matched, err := filepath.Match(pattern, name)
		if err != nil {
			return err
		}

		if matched {
			// Если это директория, удаляем её и пропускаем обход вложений
			if d.IsDir() {
				if err := os.RemoveAll(path); err != nil {
					return err
				}
				return filepath.SkipDir
			}
			// Удаляем файл
			return os.RemoveAll(path)
		}

		return nil
	})
}
