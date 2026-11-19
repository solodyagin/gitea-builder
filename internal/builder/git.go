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

const gitTLSCommand = "cat /etc/ssl/certs/ca-certificates.crt /tmp/gb-git-ca.pem > /tmp/gb-git-ca-bundle.pem; export GIT_SSL_CAINFO=/tmp/gb-git-ca-bundle.pem; "

// gitCheckoutCommand получает один коммит и теги, указывающие на него в момент опроса origin.
func gitCheckoutCommand(repositoryURL, ref string) string {
	return "git init .\ngit remote add origin " + deployer.Quote(repositoryURL) +
		"\ngit fetch --no-tags --depth=1 origin " + deployer.Quote(ref) +
		"\ngit checkout --detach FETCH_HEAD" + `
head=$(git rev-parse HEAD)
tags=$(git ls-remote --tags origin)
# Для аннотированного тега строка ^{} содержит коммит, а основная строка — объект тега.
refspecs=$(printf '%s\n' "$tags" | awk -v head="$head" '
	/\^\{\}$/ { sub(/\^\{\}$/, "", $2); peeled[$2] = $1; next }
	NF == 2 { object[$2] = $1 }
	END {
		for (ref in object)
			if (object[ref] == head || peeled[ref] == head)
				print object[ref] ":" ref
	}')
if [ -n "$refspecs" ]; then
	printf '%s\n' "$refspecs" | git fetch --no-tags --no-write-fetch-head --depth=1 --stdin origin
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

// checkout передаёт CA и credentials через tmpfs; вывод приватного Git подавляется для защиты секретов.
func (docker *Docker) checkout(ctx context.Context, containerID, command string, project storage.Project, stepLog *Log) error {
	if docker.Config.Builder.GitCAFile != "" {
		archive, err := gitCAArchive(docker.Config.Builder.GitCAFile)
		if err != nil {
			return err
		}
		if err := docker.execOutput(ctx, containerID, "tar -x -f - -C /tmp", bytes.NewReader(archive), io.Discard, io.Discard); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("cannot install builder Git CA certificates")
		}
		command = gitTLSCommand + command
	}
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
		return errors.New("private repository checkout failed; check Git credentials, repository URL, ref and TLS CA trust (builder.git_ca_file)")
	}
	return nil
}
