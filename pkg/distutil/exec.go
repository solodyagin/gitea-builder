//go:build tools

package distutil

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Exec
func Exec(cwd string, env map[string]string, name string, arg ...string) error {
	goPath, err := exec.Command("go", "env", "GOPATH").CombinedOutput()
	if err != nil {
		return err
	}

	goBinDir := filepath.Join(strings.TrimSpace(string(goPath)), "bin")
	stat, err := os.Stat(goBinDir)
	if err != nil && os.IsNotExist(err) {
		return err
	}

	cmd := exec.Command(name, arg...)
	cmd.Env = os.Environ()
	if stat.IsDir() {
		for i, s := range cmd.Env {
			if strings.HasPrefix(s, "PATH=") {
				cmd.Env[i] = fmt.Sprintf("%s%c%s", s, os.PathListSeparator, goBinDir)
				break
			}
		}
	}
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Dir = cwd
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd.Run()
}

// ChainExec выполняет цепочку команд
func ChainExec(stdout *bytes.Buffer, stack ...*exec.Cmd) error {
	if len(stack) == 0 {
		return nil
	}

	// Создаем пайпы между командами
	pipes := make([]*io.PipeWriter, len(stack)-1)
	for i := 0; i < len(stack)-1; i++ {
		stdinPipe, stdoutPipe := io.Pipe()
		stack[i].Stdout = stdoutPipe
		stack[i+1].Stdin = stdinPipe
		pipes[i] = stdoutPipe
	}

	// Настраиваем вывод последней команды
	stack[len(stack)-1].Stdout = stdout

	// Единый stderr для всех команд (можно сделать отдельный для каждой)
	var stderr bytes.Buffer
	for i := range stack {
		stack[i].Stderr = &stderr
	}

	return executeStack(stack, pipes)
}

// executeStack
func executeStack(stack []*exec.Cmd, pipes []*io.PipeWriter) error {
	// Запускаем все команды
	for i, cmd := range stack {
		if err := cmd.Start(); err != nil {
			// При ошибке запуска убиваем уже запущенные процессы
			for j := range i {
				if stack[j].Process != nil {
					stack[j].Process.Kill()
				}
				// Закрываем пайпы для уже запущенных команд
				if j < len(pipes) {
					pipes[j].Close()
				}
			}
			return fmt.Errorf("failed to start command %d: %w", i, err)
		}
	}

	var firstError error

	// Ждем завершения команд по порядку
	for i, cmd := range stack {
		err := cmd.Wait()

		// Закрываем пайп после завершения команды, которая в него пишет
		if i < len(pipes) {
			pipes[i].Close()
		}

		if err != nil {
			// Сохраняем первую ошибку
			if firstError == nil {
				firstError = fmt.Errorf("command %d failed: %w", i, err)
			}

			// Убиваем последующие команды
			for j := i + 1; j < len(stack); j++ {
				if stack[j].Process != nil {
					stack[j].Process.Kill()
				}
			}
		}
	}

	return firstError
}

// ChainExecWithContext выполняет цепочку команд с контекстом для таймаута
func ChainExecWithContext(ctx context.Context, stdout *bytes.Buffer, stack ...*exec.Cmd) error {
	// Добавляем контекст ко всем командам
	for i := range stack {
		stack[i] = exec.CommandContext(ctx, stack[i].Path, stack[i].Args[1:]...)
	}
	return ChainExec(stdout, stack...)
}
