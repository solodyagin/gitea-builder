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

func Quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

type Client struct{ Config *config.Config }

func (c *Client) dial(ctx context.Context, p storage.Project) (*ssh.Client, error) {
	var raw []byte
	var err error
	if p.SSHKey != "" {
		v, e := storage.Decrypt(c.Config.SecretKey, p.SSHKey)
		if e != nil {
			return nil, e
		}
		raw = []byte(v)
	} else {
		raw, err = os.ReadFile(c.Config.Deployer.SSHKeyPath)
		if err != nil {
			return nil, err
		}
	}
	signer, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		return nil, err
	}
	pub := signer.PublicKey()
	if pub.Type() != "ssh-ed25519" && pub.Type() != "ssh-rsa" {
		return nil, errors.New("only ed25519 and RSA keys supported")
	}
	if pub.Type() == "ssh-rsa" {
		k, ok := pub.(ssh.CryptoPublicKey)
		if !ok {
			return nil, errors.New("invalid RSA key")
		}
		if k.CryptoPublicKey().(*rsa.PublicKey).N.BitLen() < 4096 {
			return nil, errors.New("RSA key must have at least 4096 bits")
		}
	}
	var hostKey ssh.HostKeyCallback
	if p.DeployServerID != nil && p.ServerHostKey != "" {
		key, _, _, _, e := ssh.ParseAuthorizedKey([]byte(p.ServerHostKey))
		if e != nil {
			return nil, errors.New("invalid server host key")
		}
		hostKey = ssh.FixedHostKey(key)
	} else if p.DeployServerID != nil || c.Config.Deployer.StrictHostKey {
		hostKey, err = knownhosts.New(c.Config.Deployer.KnownHostsPath)
		if err != nil {
			return nil, err
		}
	} else {
		hostKey = ssh.InsecureIgnoreHostKey()
	}
	cfg := &ssh.ClientConfig{User: p.DeployUser, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: hostKey, Timeout: 30 * time.Second}
	addr := net.JoinHostPort(p.DeployHost, fmt.Sprint(p.DeployPort))
	conn, err := (&net.Dialer{Timeout: 30 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	cc, ch, req, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		conn.Close()
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return ssh.NewClient(cc, ch, req), nil
}

func Retry(ctx context.Context, attempts int, delay time.Duration, fn func() error) error {
	var err error
	for i := 0; i < attempts; i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err = fn()
		if err == nil {
			return nil
		}
		var exit *ssh.ExitError
		if errors.As(err, &exit) {
			return err
		}
		if i+1 < attempts {
			t := time.NewTimer(delay << i)
			select {
			case <-ctx.Done():
				t.Stop()
				return ctx.Err()
			case <-t.C:
			}
		}
	}
	return err
}

func (c *Client) With(ctx context.Context, p storage.Project, fn func(*ssh.Client) error) error {
	return Retry(ctx, 3, time.Second, func() error {
		cl, e := c.dial(ctx, p)
		if e != nil {
			return e
		}
		defer cl.Close()
		stop := context.AfterFunc(ctx, func() { cl.Close() })
		defer stop()
		return fn(cl)
	})
}

func (c *Client) Command(ctx context.Context, p storage.Project, command string, out, errout io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	return c.With(ctx, p, func(cl *ssh.Client) error {
		session, e := cl.NewSession()
		if e != nil {
			return e
		}
		defer session.Close()
		var mu sync.Mutex
		session.Stdout = lockedWriter{&mu, out}
		session.Stderr = lockedWriter{&mu, errout}
		return session.Run(command)
	})
}

func ServiceCommand(p storage.Project, action string) string {
	prefix := "sudo -n systemctl"
	if p.Rootless {
		prefix = "systemctl --user"
	}
	return prefix + " " + action + " -- " + Quote(p.ServiceName)
}

func (c *Client) Service(ctx context.Context, p storage.Project, action string, out, errout io.Writer) error {
	return c.Command(ctx, p, ServiceCommand(p, action), out, errout)
}

func (c *Client) Upload(ctx context.Context, p storage.Project, dir string, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	return c.With(ctx, p, func(cl *ssh.Client) error {
		s, e := sftp.NewClient(cl)
		if e != nil {
			return e
		}
		defer s.Close()
		if e = s.MkdirAll(p.DeployPath); e != nil {
			return e
		}
		return filepath.WalkDir(dir, func(local string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if d.IsDir() {
				return nil
			}
			info, e := d.Info()
			if e != nil {
				return e
			}
			if !info.Mode().IsRegular() {
				return errors.New("only regular artifacts can be deployed")
			}
			rel, e := filepath.Rel(dir, local)
			if e != nil {
				return e
			}
			remote := path.Join(p.DeployPath, filepath.ToSlash(rel))
			if e = s.MkdirAll(path.Dir(remote)); e != nil {
				return e
			}
			// The service is stopped. Upload to an exclusive temporary name, then atomically replace.
			temp := remote + fmt.Sprintf(".gb-%d", time.Now().UnixNano())
			f, e := s.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
			if e != nil {
				return e
			}
			defer s.Remove(temp)
			src, e := os.Open(local)
			if e != nil {
				f.Close()
				return e
			}
			var closeErr error
			if c.Config.Deployer.Transport == "sftp" {
				_, e = io.Copy(f, src)
				closeErr = f.Close()
			} else {
				closeErr = f.Close()
				if closeErr == nil {
					e = copySCP(cl, temp, src, info.Size())
				}
			}
			src.Close()
			if e != nil {
				return e
			}
			if closeErr != nil {
				return closeErr
			}
			if e = s.Chmod(temp, 0o755); e != nil {
				return e
			}
			if e = s.PosixRename(temp, remote); e != nil {
				return e
			}
			fmt.Fprintln(out, "Uploaded", rel)
			return nil
		})
	})
}

type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w.Write(p)
}
