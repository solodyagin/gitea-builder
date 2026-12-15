package builder

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"

	"gitea-builder/internal/deployer"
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

const gitCAEnvironment = "GIT_SSL_CAINFO=/tmp/gb-git-ca-bundle.pem"

const gitCABundleCommand = "cat /etc/ssl/certs/ca-certificates.crt /tmp/gb-git-ca.pem > /tmp/gb-git-ca-bundle.pem"

const gitTLSCommand = "export " + gitCAEnvironment + "; "

// gitCheckoutCommand получает заданный коммит и все теги без полной истории и изменения FETCH_HEAD.
func gitCheckoutCommand(repositoryURL, ref string) string {
	return "git init .\ngit remote add origin " + deployer.Quote(repositoryURL) +
		"\ngit fetch --no-tags --depth=1 origin " + deployer.Quote(ref) +
		"\ngit checkout --detach FETCH_HEAD" +
		`
tags=$(git ls-remote --tags --refs origin)
if [ -n "$tags" ]; then
	git fetch --no-tags --no-write-fetch-head --depth=1 origin 'refs/tags/*:refs/tags/*'
fi`
}

// gitCAArchive читает только PEM-сертификаты и готовит их для tmpfs, не передавая ключи в контейнер.
func gitCAArchive(filename string) ([]byte, error) {
	content, err := os.ReadFile(filename)
	if err != nil {
		return nil, errors.New("cannot read builder Git CA file")
	}
	remaining := bytes.TrimSpace(content)
	count := 0
	for len(remaining) > 0 {
		if !bytes.HasPrefix(remaining, []byte("-----BEGIN CERTIFICATE-----")) {
			return nil, errors.New("builder Git CA file must contain only PEM certificates")
		}
		block, rest := pem.Decode(remaining)
		if block == nil || block.Type != "CERTIFICATE" {
			return nil, errors.New("invalid builder Git CA certificate")
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return nil, errors.New("invalid builder Git CA certificate")
		}
		remaining = bytes.TrimSpace(rest)
		count++
	}
	if count == 0 {
		return nil, errors.New("builder Git CA file contains no certificates")
	}
	var buffer bytes.Buffer
	writer := tar.NewWriter(&buffer)
	// Перевод строки отделяет последний PEM-блок от следующих сертификатов при объединении.
	content = append(content, '\n')
	if err := writer.WriteHeader(&tar.Header{Name: "gb-git-ca.pem", Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(content))}); err != nil {
		return nil, err
	}
	if _, err := writer.Write(content); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// gitCredentialArchive создаёт приватные файлы для tmpfs контейнера без записи в тома проекта.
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

// installGitCA передаёт проверенный PEM CA в tmpfs контейнера и объединяет его с системными CA.
func (docker *Docker) installGitCA(ctx context.Context, containerID string) error {
	if docker.Config.Builder.GitCAFile == "" {
		return nil
	}
	archive, err := gitCAArchive(docker.Config.Builder.GitCAFile)
	if err != nil {
		return err
	}
	command := "tar -x -f - -C /tmp && " + gitCABundleCommand
	if err := docker.execOutput(ctx, containerID, command, bytes.NewReader(archive), io.Discard, io.Discard); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("cannot install builder Git CA certificates")
	}
	return nil
}

// gitEnvironment разрешает Git читать checkout, созданный root в томе задания, и при необходимости включает helper.
func gitEnvironment(workspace string, credentials bool) []string {
	var settings [][2]string
	var environment []string
	if workspace != "" {
		settings = append(settings, [2]string{"safe.directory", workspace})
	}
	if credentials {
		environment = append(environment, "GIT_ASKPASS=/bin/false")
		settings = append(settings,
			[2]string{"credential.helper", ""},
			[2]string{"credential.helper", "/bin/sh /tmp/gb-git/helper"},
			[2]string{"credential.useHttpPath", "true"},
			[2]string{"http.followRedirects", "false"},
		)
	}
	environment = append(environment, "GIT_CONFIG_COUNT="+strconv.Itoa(len(settings)))
	for index, setting := range settings {
		suffix := strconv.Itoa(index) + "="
		environment = append(environment, "GIT_CONFIG_KEY_"+suffix+setting[0], "GIT_CONFIG_VALUE_"+suffix+setting[1])
	}
	return environment
}

// installGitCredentials расшифровывает credentials и передаёт их в приватный tmpfs от пользователя контейнера.
func (docker *Docker) installGitCredentials(ctx context.Context, containerID string, project storage.Project) error {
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
	return nil
}

// checkout передаёт CA и credentials через tmpfs; вывод приватного Git подавляется для защиты секретов.
func (docker *Docker) checkout(ctx context.Context, containerID, command string, project storage.Project, stepLog *Log) error {
	if err := docker.installGitCA(ctx, containerID); err != nil {
		return err
	}
	if docker.Config.Builder.GitCAFile != "" {
		command = gitTLSCommand + command
	}
	if project.GitCredentials == "" {
		return docker.exec(ctx, containerID, command, stepLog)
	}
	if err := docker.installGitCredentials(ctx, containerID, project); err != nil {
		return err
	}
	stepLog.Line("stdout", "Checking out private repository (Git output hidden to protect credentials)")
	exports := []string{"LC_ALL=C"}
	for _, variable := range gitEnvironment("", true) {
		name, value, _ := strings.Cut(variable, "=")
		exports = append(exports, name+"="+deployer.Quote(value))
	}
	command = "export " + strings.Join(exports, " ") + "; " + command
	if err := docker.execOutput(ctx, containerID, command, nil, io.Discard, io.Discard); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("private repository checkout failed; check Git credentials, repository URL, ref and TLS CA trust (builder.git_ca_file)")
	}
	return nil
}
