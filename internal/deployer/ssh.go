package deployer

import (
	"context"
	"crypto/rsa"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
)

// Quote экранирует строку как один аргумент POSIX shell.
func Quote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }

type Client struct{ Config *config.Config }

// dial подключается по SSH с проверкой типа ключа и настроенной проверкой ключа хоста.
func (deployer *Client) dial(ctx context.Context, project storage.Project) (*ssh.Client, error) {
	var raw []byte
	var err error
	if project.SSHKey != "" {
		privateKey, operationErr := storage.Decrypt(deployer.Config.SecretKey, project.SSHKey)
		if operationErr != nil {
			return nil, operationErr
		}
		raw = []byte(privateKey)
	} else {
		raw, err = os.ReadFile(deployer.Config.Deployer.SSHKeyPath)
		if err != nil {
			return nil, err
		}
	}
	signer, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		return nil, err
	}
	publicKey := signer.PublicKey()
	if publicKey.Type() != "ssh-ed25519" && publicKey.Type() != "ssh-rsa" {
		return nil, errors.New("only ed25519 and RSA keys supported")
	}
	if publicKey.Type() == "ssh-rsa" {
		cryptoPublicKey, ok := publicKey.(ssh.CryptoPublicKey)
		if !ok {
			return nil, errors.New("invalid RSA key")
		}
		if cryptoPublicKey.CryptoPublicKey().(*rsa.PublicKey).N.BitLen() < 4096 {
			return nil, errors.New("RSA key must have at least 4096 bits")
		}
	}
	var hostKey ssh.HostKeyCallback
	var hostKeyAlgorithms []string
	if project.DeployServerID != nil && project.ServerHostKey != "" {
		key, _, _, _, operationErr := ssh.ParseAuthorizedKey([]byte(project.ServerHostKey))
		if operationErr != nil {
			return nil, errors.New("invalid server host key")
		}
		hostKey = ssh.FixedHostKey(key)
		hostKeyAlgorithms = []string{key.Type()}
		if key.Type() == ssh.KeyAlgoRSA {
			hostKeyAlgorithms = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}
		}
	} else if project.DeployServerID != nil || deployer.Config.Deployer.StrictHostKey {
		hostKey, err = knownhosts.New(deployer.Config.Deployer.KnownHostsPath)
		if err != nil {
			return nil, err
		}
	} else {
		hostKey = ssh.InsecureIgnoreHostKey()
	}
	sshConfig := &ssh.ClientConfig{User: project.DeployUser, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: hostKey, HostKeyAlgorithms: hostKeyAlgorithms, Timeout: 30 * time.Second}
	address := net.JoinHostPort(project.DeployHost, fmt.Sprint(project.DeployPort))
	conn, err := (&net.Dialer{Timeout: 30 * time.Second}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	connection, channels, requests, err := ssh.NewClientConn(conn, address, sshConfig)
	if err != nil {
		conn.Close()
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return ssh.NewClient(connection, channels, requests), nil
}

// Retry повторяет операцию с экспоненциальной задержкой, учитывая отмену и SSH exit-ошибки.
func Retry(ctx context.Context, attempts int, delay time.Duration, operation func() error) error {
	var err error
	for attempt := 0; attempt < attempts; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err = operation()
		if err == nil {
			return nil
		}
		var exit *ssh.ExitError
		if errors.As(err, &exit) {
			return err
		}
		if attempt+1 < attempts {
			retryTimer := time.NewTimer(delay << attempt)
			select {
			case <-ctx.Done():
				retryTimer.Stop()
				return ctx.Err()
			case <-retryTimer.C:
			}
		}
	}
	return err
}

// With выполняет операцию с повторами и закрывает SSH-соединение при отмене.
func (deployer *Client) With(ctx context.Context, project storage.Project, operation func(*ssh.Client) error) error {
	return Retry(ctx, 3, time.Second, func() error {
		sshClient, operationErr := deployer.dial(ctx, project)
		if operationErr != nil {
			return operationErr
		}
		defer sshClient.Close()
		stop := context.AfterFunc(ctx, func() { sshClient.Close() })
		defer stop()
		return operation(sshClient)
	})
}

// Command выполняет удалённую команду с минутным таймаутом и синхронизацией вывода.
func (deployer *Client) Command(ctx context.Context, project storage.Project, command string, stdout, stderr io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	return deployer.With(ctx, project, func(sshClient *ssh.Client) error {
		session, operationErr := sshClient.NewSession()
		if operationErr != nil {
			return operationErr
		}
		defer session.Close()
		var mu sync.Mutex
		session.Stdout = lockedWriter{&mu, stdout}
		session.Stderr = lockedWriter{&mu, stderr}
		return session.Run(command)
	})
}

// ServiceCommand формирует команду systemd для системного или пользовательского сервиса.
func ServiceCommand(project storage.Project, action string) string {
	prefix := "sudo -n systemctl"
	if project.Rootless {
		prefix = "systemctl --user"
	}
	return prefix + " " + action + " -- " + Quote(project.ServiceName)
}

// logSSHCommand пишет адрес подключения и подготовленную команду перед её выполнением.
func logSSHCommand(output io.Writer, project storage.Project, command string) {
	address := net.JoinHostPort(project.DeployHost, fmt.Sprint(project.DeployPort))
	fmt.Fprintf(output, "[SSH %s@%s] %s\n", project.DeployUser, address, command)
}

// Service выполняет действие systemd для сервиса проекта.
func (deployer *Client) Service(ctx context.Context, project storage.Project, action string, stdout, stderr io.Writer) error {
	command := ServiceCommand(project, action)
	logSSHCommand(stdout, project, command)
	return deployer.Command(ctx, project, command, stdout, stderr)
}

// Upload загружает каталог артефактов в каталог деплоя проекта.
func (deployer *Client) Upload(ctx context.Context, project storage.Project, dir string, stdout io.Writer) error {
	return deployer.upload(ctx, project, dir, "", "", stdout)
}

// UploadFile загружает выбранный артефакт по точному пути назначения.
func (deployer *Client) UploadFile(ctx context.Context, project storage.Project, dir, artifact string, stdout io.Writer) error {
	return deployer.upload(ctx, project, dir, artifact, project.DeployPath, stdout)
}

// upload переносит обычные файлы через временные имена с атомарной заменой назначения.
func (deployer *Client) upload(ctx context.Context, project storage.Project, dir, artifact, destination string, stdout io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	return deployer.With(ctx, project, func(sshClient *ssh.Client) error {
		sftpClient, operationErr := sftp.NewClient(sshClient)
		if operationErr != nil {
			return operationErr
		}
		defer sftpClient.Close()
		base := project.DeployPath
		if artifact != "" {
			base = path.Dir(destination)
		}
		if operationErr = sftpClient.MkdirAll(base); operationErr != nil {
			return operationErr
		}
		return filepath.WalkDir(dir, func(local string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if entry.IsDir() {
				return nil
			}
			info, operationErr := entry.Info()
			if operationErr != nil {
				return operationErr
			}
			if !info.Mode().IsRegular() {
				return errors.New("only regular artifacts can be deployed")
			}
			rel, operationErr := filepath.Rel(dir, local)
			if operationErr != nil {
				return operationErr
			}
			if artifact != "" && filepath.ToSlash(rel) != artifact {
				return nil
			}
			remote := path.Join(project.DeployPath, filepath.ToSlash(rel))
			if artifact != "" {
				remote = destination
			}
			if operationErr = sftpClient.MkdirAll(path.Dir(remote)); operationErr != nil {
				return operationErr
			}
			// The service is stopped. Upload to an exclusive temporary name, then atomically replace.
			temp := remote + fmt.Sprintf(".gb-%d", time.Now().UnixNano())
			remoteFile, operationErr := sftpClient.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
			if operationErr != nil {
				return operationErr
			}
			defer sftpClient.Remove(temp)
			localFile, operationErr := os.Open(local)
			if operationErr != nil {
				remoteFile.Close()
				return operationErr
			}
			var closeErr error
			if deployer.Config.Deployer.Transport == "sftp" {
				_, operationErr = io.Copy(remoteFile, localFile)
				closeErr = remoteFile.Close()
			} else {
				closeErr = remoteFile.Close()
				if closeErr == nil {
					operationErr = copySCP(sshClient, temp, localFile, info.Size())
				}
			}
			localFile.Close()
			if operationErr != nil {
				return operationErr
			}
			if closeErr != nil {
				return closeErr
			}
			if operationErr = sftpClient.Chmod(temp, 0o755); operationErr != nil {
				return operationErr
			}
			if operationErr = sftpClient.PosixRename(temp, remote); operationErr != nil {
				return operationErr
			}
			fmt.Fprintln(stdout, "Uploaded", rel)
			return nil
		})
	})
}

type lockedWriter struct {
	mu     *sync.Mutex
	output io.Writer
}

// Write сериализует запись в общий поток вывода.
func (writer lockedWriter) Write(data []byte) (int, error) {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	return writer.output.Write(data)
}

// TestConnection однократно проверяет SSH-вход без команд и закрывает соединение.
func (deployer *Client) TestConnection(ctx context.Context, project storage.Project) error {
	client, err := deployer.dial(ctx, project)
	if err != nil {
		return err
	}
	return client.Close()
}
