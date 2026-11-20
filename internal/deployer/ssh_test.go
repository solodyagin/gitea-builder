package deployer

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
)

func fixture(t *testing.T) (*Client, storage.Project) {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(priv)
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) { return nil, nil }}
	cfg.AddHostKey(signer)
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, e := ln.Accept()
			if e != nil {
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer conn.Close()
				server, chans, reqs, e := ssh.NewServerConn(conn, cfg)
				if e != nil {
					return
				}
				defer server.Close()
				go ssh.DiscardRequests(reqs)
				for channel := range chans {
					ch, reqs, e := channel.Accept()
					if e != nil {
						continue
					}
					wg.Add(1)
					go func() {
						defer wg.Done()
						defer ch.Close()
						for req := range reqs {
							switch req.Type {
							case "exec":
								var v struct{ Command string }
								ssh.Unmarshal(req.Payload, &v)
								req.Reply(true, nil)
								if v.Command == "hang" {
									io.Copy(io.Discard, ch)
									return
								}
								if strings.HasPrefix(v.Command, "scp -t -- ") {
									cmd := exec.Command("/bin/sh", "-c", v.Command)
									cmd.Stdin = ch
									cmd.Stdout = ch
									cmd.Stderr = ch.Stderr()
									status := uint32(0)
									if cmd.Run() != nil {
										status = 1
									}
									ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
									return
								}
								if v.Command == "bash -e -o pipefail -s --" {
									input, err := io.ReadAll(ch)
									if err != nil {
										return
									}
									cmd := exec.Command("bash", "-e", "-o", "pipefail", "-s", "--")
									cmd.Stdin = bytes.NewReader(input)
									cmd.Stdout = ch
									cmd.Stderr = ch.Stderr()
									status := uint32(0)
									if cmd.Run() != nil {
										status = 1
									}
									if strings.Contains(string(input), "# fixture:drop-reply") {
										return
									}
									ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
									return
								}
								fmt.Fprintln(ch, "executed", v.Command)
								status := uint32(0)
								if v.Command == "fail" {
									status = 1
								}
								ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
								return
							case "subsystem":
								req.Reply(true, nil)
								s, e := sftp.NewServer(ch)
								if e != nil {
									return
								}
								s.Serve()
								s.Close()
								return
							default:
								req.Reply(false, nil)
							}
						}
					}()
				}
			}()
		}
	}()
	t.Cleanup(func() { ln.Close(); wg.Wait() })
	dir := t.TempDir()
	block, _ := ssh.MarshalPrivateKey(priv, "test")
	key := filepath.Join(dir, "key")
	os.WriteFile(key, pem.EncodeToMemory(block), 0o600)
	hosts := filepath.Join(dir, "known_hosts")
	os.WriteFile(hosts, []byte(knownhosts.Line([]string{ln.Addr().String()}, signer.PublicKey())+"\n"), 0o600)
	c := new(config.Config)
	c.SecretKey = bytes.Repeat([]byte{7}, 32)
	c.Deployer.SSHKeyPath = key
	c.Deployer.KnownHostsPath = hosts
	c.Deployer.StrictHostKey = true
	c.Deployer.Transport = "sftp"
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	pn, _ := strconv.Atoi(port)
	return &Client{Config: c}, storage.Project{DeployHost: host, DeployPort: pn, DeployUser: "deploy", DeployPath: filepath.Join(dir, "remote"), ServiceName: "myapp.service"}
}

func TestSSHCommandsUploadAndHostKey(t *testing.T) {
	c, p := fixture(t)
	var out bytes.Buffer
	if e := c.Service(context.Background(), p, "stop", &out, &out); e != nil {
		t.Fatal(e)
	}
	expected := fmt.Sprintf("[SSH deploy@%s:%d] sudo -n systemctl stop -- 'myapp.service'\n", p.DeployHost, p.DeployPort)
	if !strings.HasPrefix(out.String(), expected) {
		t.Fatal(out.String())
	}
	p.Rootless = true
	if !strings.Contains(ServiceCommand(p, "start"), "--user") {
		t.Fatal("rootless missing")
	}
	if e := c.Command(context.Background(), p, "fail", io.Discard, io.Discard); e == nil {
		t.Fatal("exit code ignored")
	}
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "bin"), 0o700)
	os.WriteFile(filepath.Join(dir, "bin/app"), []byte("binary"), 0o755)
	if e := c.Upload(context.Background(), p, dir, &out); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(p.DeployPath, "bin/app"))
	if e != nil || string(b) != "binary" {
		t.Fatal(e)
	}
	os.WriteFile(filepath.Join(dir, "bin/app"), []byte("updated"), 0o755)
	if e = c.Upload(context.Background(), p, dir, &out); e != nil {
		t.Fatal(e)
	}
	raw, _ := os.ReadFile(c.Config.Deployer.SSHKeyPath)
	p.SSHKey, _ = storage.Encrypt(c.Config.SecretKey, string(raw))
	if e = c.Service(context.Background(), p, "start", io.Discard, io.Discard); e != nil {
		t.Fatal(e)
	}
	p.SSHKey = "invalid"
	if _, e = c.dial(context.Background(), p); e == nil {
		t.Fatal("invalid encrypted key accepted")
	}
	p.SSHKey = ""
	c.Config.Deployer.KnownHostsPath = "/missing"
	if _, e = c.dial(context.Background(), p); e == nil {
		t.Fatal("host verification bypass")
	}
	c.Config.Deployer.StrictHostKey = false
	cl, e := c.dial(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	cl.Close()
	c.Config.Deployer.SSHKeyPath = "/missing"
	if _, e = c.dial(context.Background(), p); e == nil {
		t.Fatal("missing key accepted")
	}
}

func TestSSHCancelAndInvalidArtifacts(t *testing.T) {
	c, p := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	if e := c.Command(ctx, p, "hang", io.Discard, io.Discard); e == nil {
		t.Fatal("expected cancellation")
	}
	if time.Since(start) > time.Second {
		t.Fatal("cancellation too slow")
	}
	dir := t.TempDir()
	os.Symlink("/etc/passwd", filepath.Join(dir, "link"))
	if e := c.Upload(context.Background(), p, dir, io.Discard); e == nil {
		t.Fatal("symlink accepted")
	}
	if e := c.Upload(context.Background(), p, "/missing-directory", io.Discard); e == nil {
		t.Fatal("missing artifacts accepted")
	}
}

func TestRetryAndQuote(t *testing.T) {
	n := 0
	e := Retry(context.Background(), 3, time.Millisecond, func() error {
		n++
		if n < 3 {
			return errors.New("temporary")
		}
		return nil
	})
	if e != nil || n != 3 {
		t.Fatal(e, n)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if Retry(ctx, 3, time.Second, func() error { return nil }) == nil {
		t.Fatal("cancel ignored")
	}
	ctx, cancel = context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if Retry(ctx, 3, time.Second, func() error { return errors.New("bad") }) == nil {
		t.Fatal("cancel in delay ignored")
	}
	if Quote("a'b") != "'a'\"'\"'b'" {
		t.Fatal(Quote("a'b"))
	}
}

func TestSCPUpload(t *testing.T) {
	c, p := fixture(t)
	c.Config.Deployer.Transport = "scp"
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "app"), []byte("scp binary"), 0o755)
	if e := c.Upload(context.Background(), p, dir, io.Discard); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(p.DeployPath, "app"))
	if e != nil || string(b) != "scp binary" {
		t.Fatal(e, string(b))
	}
	if e = scpAck(bufio.NewReader(strings.NewReader("\x01denied\n"))); e == nil {
		t.Fatal("ignored server error")
	}
	if e = scpAck(bufio.NewReader(strings.NewReader(""))); e == nil {
		t.Fatal("ignored EOF")
	}
}

func TestCatalogServerPinnedHostKey(t *testing.T) {
	c, p := fixture(t)
	raw, err := os.ReadFile(c.Config.Deployer.SSHKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	p.SSHKey, err = storage.Encrypt(c.Config.SecretKey, string(raw))
	if err != nil {
		t.Fatal(err)
	}
	sid := uint(1)
	p.DeployServerID = &sid
	p.ServerHostKey = string(ssh.MarshalAuthorizedKey(signer.PublicKey()))
	c.Config.Deployer.SSHKeyPath = "/not-used"
	c.Config.Deployer.KnownHostsPath = "/not-used"
	c.Config.Deployer.StrictHostKey = false
	conn, err := c.dial(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	_, wrong, _ := ed25519.GenerateKey(rand.Reader)
	wrongSigner, _ := ssh.NewSignerFromKey(wrong)
	p.ServerHostKey = string(ssh.MarshalAuthorizedKey(wrongSigner.PublicKey()))
	if conn, err = c.dial(context.Background(), p); err == nil {
		conn.Close()
		t.Fatal("wrong pinned host key accepted")
	}
	p.ServerHostKey = ""
	if conn, err = c.dial(context.Background(), p); err == nil {
		conn.Close()
		t.Fatal("catalog server ignored missing known_hosts")
	}
}

func TestConnectionCheck(t *testing.T) {
	client, project := fixture(t)
	if err := client.TestConnection(context.Background(), project); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := client.TestConnection(ctx, project); err == nil {
		t.Fatal("cancellation ignored")
	}
}

func TestConnectionCheckHandshakeDeadline(t *testing.T) {
	client, project := fixture(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		socket, err := listener.Accept()
		if err != nil {
			return
		}
		defer socket.Close()
		io.Copy(io.Discard, socket)
	}()
	project.DeployHost = "127.0.0.1"
	project.DeployPort = listener.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := client.TestConnection(ctx, project); err == nil {
		t.Fatal("hanging handshake accepted")
	}
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("connection not closed after deadline")
	}
	if ctx.Err() != context.DeadlineExceeded {
		t.Fatal(ctx.Err())
	}
}
