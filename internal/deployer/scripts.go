package deployer

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"gitea-builder/internal/storage"
)

// CheckBash проверяет доступность Bash до изменения служб; скрипты пользователя здесь не выполняются.
func (deployer *Client) CheckBash(ctx context.Context, project storage.Project) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return deployer.commandOnce(ctx, project, "command -v bash >/dev/null", nil, io.Discard, io.Discard)
}

// RunScript передаёт Bash-скрипт через stdin и никогда не повторяет отправленную команду.
func (deployer *Client) RunScript(ctx context.Context, project storage.Project, directory, script string, timeout time.Duration, stdout, stderr io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	input := strings.NewReader("cd -- " + Quote(directory) + "\n" + script + "\n")
	return deployer.commandOnce(ctx, project, "bash -e -o pipefail -s --", input, stdout, stderr)
}

// commandOnce закрывает SSH при отмене и возвращает только техническую ошибку без тела скрипта.
func (deployer *Client) commandOnce(ctx context.Context, project storage.Project, command string, input io.Reader, stdout, stderr io.Writer) error {
	client, err := deployer.dial(ctx, project)
	if err != nil {
		return err
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { client.Close() })
	defer stop()
	session, err := client.NewSession()
	if err != nil {
		return err
	}
	defer session.Close()
	var mu sync.Mutex
	session.Stdin = input
	session.Stdout = lockedWriter{&mu, stdout}
	session.Stderr = lockedWriter{&mu, stderr}
	err = session.Run(command)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("remote command failed: %w", err)
	}
	return nil
}
