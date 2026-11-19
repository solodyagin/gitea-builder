package deployer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gitea-builder/internal/storage"
)

type rollingRecorder struct {
	calls  []string
	fail   string
	cancel context.CancelFunc
}

func (r *rollingRecorder) record(ctx context.Context, call string) error {
	r.calls = append(r.calls, call)
	if call == r.fail {
		if r.cancel != nil {
			r.cancel()
		}
		return errors.New("injected failure")
	}
	return ctx.Err()
}

func (r *rollingRecorder) Service(ctx context.Context, p storage.Project, action string, _, _ io.Writer) error {
	return r.record(ctx, p.ServiceName+":"+action)
}

func (r *rollingRecorder) UploadFile(ctx context.Context, p storage.Project, _, artifact string, _ io.Writer) error {
	return r.record(ctx, p.ServiceName+":upload:"+artifact+":"+p.DeployPath)
}

func (r *rollingRecorder) HAProxyState(ctx context.Context, _ storage.Project, h storage.HAProxyTarget, state string, _ io.Writer) error {
	return r.record(ctx, h.Server+":"+state)
}

func rollingTargets() []storage.ResolvedTarget {
	var result []storage.ResolvedTarget
	for _, name := range []string{"one", "two"} {
		t := storage.DeployTarget{Artifact: "myapp", DeployPath: "/opt/" + name, ServiceName: name, HAProxy: &storage.HAProxyTarget{Server: name}}
		result = append(result, storage.ResolvedTarget{Target: t, Project: storage.Project{DeployPath: t.DeployPath, ServiceName: name}})
	}
	return result
}

func TestRollingDeploymentOrderAndFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "myapp"), []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	sequence := []string{"one:maint", "one:stop", "one:upload:myapp:/opt/one", "one:start", "one:is-active --quiet", "one:ready", "two:maint", "two:stop", "two:upload:myapp:/opt/two", "two:start", "two:is-active --quiet", "two:ready"}
	for _, fail := range append([]string{""}, sequence...) {
		t.Run(fail, func(t *testing.T) {
			c := &rollingRecorder{fail: fail}
			err := RollingDeploy(context.Background(), c, rollingTargets(), dir, io.Discard, io.Discard)
			if fail == "" {
				if err != nil || !reflect.DeepEqual(c.calls, sequence) {
					t.Fatal(err, c.calls)
				}
				return
			}
			if err == nil {
				t.Fatal("failure ignored")
			}
			n := 0
			for sequence[n] != fail {
				n++
			}
			expected := append([]string{}, sequence[:n+1]...)
			if strings.Contains(fail, ":stop") || strings.Contains(fail, ":upload:") || strings.HasSuffix(fail, ":start") {
				expected = append(expected, strings.Split(fail, ":")[0]+":start")
			}
			if strings.HasSuffix(fail, ":ready") {
				expected = append(expected, strings.Split(fail, ":")[0]+":maint")
			}
			if !reflect.DeepEqual(c.calls, expected) {
				t.Fatal("unsafe continuation or missing recovery", c.calls, expected)
			}
		})
	}
}

func TestRollingCancellationRecoversServiceWithoutReady(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "myapp"), []byte("binary"), 0o755)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &rollingRecorder{fail: "one:upload:myapp:/opt/one", cancel: cancel}
	if RollingDeploy(ctx, c, rollingTargets(), dir, io.Discard, io.Discard) == nil {
		t.Fatal("cancellation ignored")
	}
	if got := strings.Join(c.calls, ","); got != "one:maint,one:stop,one:upload:myapp:/opt/one,one:start" {
		t.Fatal(got)
	}
}

func TestRollingPreflightAndCancelledWait(t *testing.T) {
	c := &rollingRecorder{}
	dir := t.TempDir()
	if RollingDeploy(context.Background(), c, rollingTargets(), dir, io.Discard, io.Discard) == nil || len(c.calls) > 0 {
		t.Fatal("missing artifact changed services")
	}
	os.WriteFile(filepath.Join(dir, "myapp"), []byte("binary"), 0o755)
	targets := rollingTargets()
	targets[1].Target.Artifact = "absent"
	if RollingDeploy(context.Background(), c, targets, dir, io.Discard, io.Discard) == nil || len(c.calls) > 0 {
		t.Fatal("preflight did not check later target")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !errors.Is(RollingDeploy(ctx, c, rollingTargets(), dir, io.Discard, io.Discard), context.Canceled) {
		t.Fatal("cancel ignored")
	}
}

func TestUploadFileRenamesArtifact(t *testing.T) {
	for _, transport := range []string{"sftp", "scp"} {
		t.Run(transport, func(t *testing.T) {
			c, p := fixture(t)
			c.Config.Deployer.Transport = transport
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, "myapp"), []byte("new binary"), 0o755)
			os.WriteFile(filepath.Join(dir, "other"), []byte("excluded"), 0o755)
			p.DeployPath = filepath.Join(t.TempDir(), "nested", "myapp-3001")
			if err := c.UploadFile(context.Background(), p, dir, "myapp", io.Discard); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(p.DeployPath)
			if err != nil || string(data) != "new binary" {
				t.Fatal(string(data), err)
			}
			entries, _ := os.ReadDir(filepath.Dir(p.DeployPath))
			if len(entries) != 1 {
				t.Fatal("extra files", entries)
			}
		})
	}
}

type proxyCommands struct {
	commands []string
	reply    string
	stats    string
	err      error
}

func (p *proxyCommands) Command(_ context.Context, _ storage.Project, command string, out, _ io.Writer) error {
	p.commands = append(p.commands, command)
	if strings.Contains(command, "show stat") {
		fmt.Fprint(out, p.stats)
	} else {
		fmt.Fprint(out, p.reply)
	}
	return p.err
}

func TestHAProxyProtocol(t *testing.T) {
	h := storage.HAProxyTarget{Socket: "/run/haproxy/admin.sock", Backend: "apps", Server: "one"}
	c := &proxyCommands{stats: "# pxname,svname,status,\napps,one,UP,\n"}
	proxy := storage.Project{DeployUser: "lb", DeployHost: "2001:db8::1", DeployPort: 2222}
	var log strings.Builder
	if err := setHAProxyState(context.Background(), c, proxy, h, "ready", &log); err != nil {
		t.Fatal(err)
	}
	if len(c.commands) != 2 || !strings.Contains(c.commands[0], "set server apps/one state ready") || !strings.Contains(c.commands[1], "show stat apps 4 -1") {
		t.Fatal(c.commands)
	}
	for _, command := range c.commands {
		if !strings.Contains(log.String(), "[SSH lb@[2001:db8::1]:2222] "+command+"\n") {
			t.Fatal(log.String())
		}
	}
	c.reply = "No such server."
	if setHAProxyState(context.Background(), c, storage.Project{}, h, "maint", io.Discard) == nil {
		t.Fatal("HAProxy API error ignored")
	}
	c.reply = ""
	c.err = errors.New("SSH unavailable")
	if setHAProxyState(context.Background(), c, storage.Project{}, h, "maint", io.Discard) == nil {
		t.Fatal("SSH error ignored")
	}
	if setHAProxyState(context.Background(), c, storage.Project{}, h, "injected", io.Discard) == nil {
		t.Fatal("invalid state")
	}
	for _, status := range []string{"UP", "no check", "DOWN", "MAINT", "DRAIN", "UP 1/2"} {
		up, err := haproxyUp("# pxname,svname,status,\napps,one,"+status+",\n", h)
		if err != nil || up != (status == "UP" || status == "no check") {
			t.Fatal(status, up, err)
		}
	}
	for _, raw := range []string{"", "Permission denied", "# pxname,svname,\napps,one,\n", "# pxname,svname,status,\napps,other,UP,\n"} {
		if _, err := haproxyUp(raw, h); err == nil {
			t.Fatal("invalid statistics", raw)
		}
	}
}
