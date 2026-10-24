package builder

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"net/url"
	"strings"

	"gitea-builder/internal/storage"
)

const gitCredentialHelper = `#!/bin/sh
[ "$1" = get ] || exit 0
protocol= host= path=
while IFS= read -r line && [ -n "$line" ]; do
 case "$line" in
  protocol=*) protocol=${line#protocol=} ;;
  host=*) host=${line#host=} ;;
  path=*) path=${line#path=} ;;
 esac
done
[ "$protocol" = "$(cat /tmp/gb-git/protocol)" ] || exit 0
[ "$host" = "$(cat /tmp/gb-git/host)" ] || exit 0
[ "$path" = "$(cat /tmp/gb-git/path)" ] || exit 0
printf 'username=%s\npassword=%s\n' "$(cat /tmp/gb-git/username)" "$(cat /tmp/gb-git/token)"
`

// gitCredentialArchive создаёт приватные файлы для tmpfs клонирующего контейнера; тома сборки не затрагиваются.
func gitCredentialArchive(credentials storage.GitCredentials) ([]byte, error) {
	repositoryURL, err := url.Parse(credentials.RepositoryURL)
	if err != nil {
		return nil, errors.New("invalid Git credential scope")
	}
	var buffer bytes.Buffer
	writer := tar.NewWriter(&buffer)
	if err := writer.WriteHeader(&tar.Header{Name: "gb-git", Typeflag: tar.TypeDir, Mode: 0o700}); err != nil {
		return nil, err
	}
	for _, file := range []struct {
		name, content string
		mode          int64
	}{
		{"helper", gitCredentialHelper, 0o700},
		{"username", credentials.Username + "\n", 0o600},
		{"token", credentials.Token + "\n", 0o600},
		{"protocol", repositoryURL.Scheme + "\n", 0o600},
		{"host", repositoryURL.Host + "\n", 0o600},
		{"path", strings.TrimPrefix(repositoryURL.Path, "/") + "\n", 0o600},
	} {
		if err := writer.WriteHeader(&tar.Header{Name: "gb-git/" + file.name, Typeflag: tar.TypeReg, Mode: file.mode, Size: int64(len(file.content))}); err != nil {
			return nil, err
		}
		if _, err := io.WriteString(writer, file.content); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// checkout передаёт credentials через tmpfs; вывод приватного Git подавляется, поскольку сервер может вернуть секрет в ошибке.
func (docker *Docker) checkout(ctx context.Context, containerID, command string, project storage.Project, stepLog *Log) error {
	if project.GitCredentials == "" {
		return docker.exec(ctx, containerID, command, stepLog)
	}
	credentials, err := storage.OpenGitCredentials(docker.Config.SecretKey, project)
	if err != nil {
		return err
	}
	archive, err := gitCredentialArchive(credentials)
	if err != nil {
		return errors.New("cannot prepare Git credentials")
	}
	if err := docker.execOutput(ctx, containerID, "tar -x -f - -C /tmp", bytes.NewReader(archive), io.Discard, io.Discard); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("cannot install Git credentials")
	}
	stepLog.Line("stdout", "Checking out private repository (Git output hidden to protect credentials)")
	command = "export GIT_ASKPASS=/bin/false LC_ALL=C GIT_CONFIG_COUNT=4 GIT_CONFIG_KEY_0=credential.helper GIT_CONFIG_VALUE_0='' GIT_CONFIG_KEY_1=credential.helper GIT_CONFIG_VALUE_1='/bin/sh /tmp/gb-git/helper' GIT_CONFIG_KEY_2=credential.useHttpPath GIT_CONFIG_VALUE_2=true GIT_CONFIG_KEY_3=http.followRedirects GIT_CONFIG_VALUE_3=false; " + command
	if err := docker.execOutput(ctx, containerID, command, nil, io.Discard, io.Discard); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("private repository checkout failed; check Git credentials, repository URL and ref")
	}
	return nil
}
