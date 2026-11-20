package deployer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"gitea-builder/internal/storage"
)

type proxyRecorder struct {
	releaseRecorder
	failures map[string]bool
}

func (recorder *proxyRecorder) HAProxyState(ctx context.Context, _ storage.Project, proxy storage.HAProxyTarget, state string, _ io.Writer) error {
	call := proxy.Server + ":" + state
	recorder.calls = append(recorder.calls, call)
	if recorder.failures[call] {
		return errors.New("proxy unavailable")
	}
	return ctx.Err()
}

func multipleProxyTarget(ignore bool) storage.ResolvedTarget {
	target := rollingTargets()[0]
	target.Target.HAProxy = nil
	target.Project.IgnoreHAProxyErrors = ignore
	for _, name := range []string{"proxy-a", "proxy-b"} {
		target.Proxies = append(target.Proxies, storage.ResolvedHAProxy{Target: storage.HAProxyTarget{Backend: "apps", Server: name}, Project: storage.Project{DeployHost: name}})
	}
	return target
}

func TestMultipleProxyReleasePolicy(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		for _, failure := range []string{"", "maint", "ready", "all-maint", "all-ready", "upload"} {
			t.Run(failure+map[bool]string{false: "-strict", true: "-ignore"}[ignore], func(t *testing.T) {
				target := multipleProxyTarget(ignore)
				recorder := &proxyRecorder{failures: map[string]bool{}}
				if strings.Contains(failure, "maint") {
					recorder.failures["proxy-a:maint"] = true
				}
				if strings.Contains(failure, "ready") {
					recorder.failures["proxy-a:ready"] = true
				}
				if strings.HasPrefix(failure, "all-") {
					recorder.failures["proxy-b:"+strings.TrimPrefix(failure, "all-")] = true
				}
				if failure == "upload" {
					recorder.fail = "one:upload:myapp:/opt/one"
				}
				var warnings bytes.Buffer
				var final string
				err := DeployRelease(context.Background(), recorder, []storage.ResolvedTarget{target}, "unused", true, func(_ int, status string) error { final = status; return nil }, io.Discard, &warnings)
				wantFailure := failure == "upload" || (!ignore && failure != "")
				if (err != nil) != wantFailure {
					t.Fatalf("err=%v calls=%v", err, recorder.calls)
				}
				calls := strings.Join(recorder.calls, ",")
				if !wantFailure {
					if final != "success" || !strings.Contains(calls, "proxy-b:ready") || recorder.restored {
						t.Fatal(final, calls)
					}
					if ignore && strings.Contains(failure, "ready") && !strings.Contains(calls, "proxy-a:ready,proxy-a:maint") {
						t.Fatal("failed READY not isolated", calls)
					}
				}
				if ignore && failure != "" && failure != "upload" && !strings.Contains(warnings.String(), "Warning: HAProxy") {
					t.Fatal("missing warning")
				}
				if failure == "upload" && (!recorder.restored || final != "rolled_back") {
					t.Fatal("application error ignored", err, final)
				}
				if !ignore && strings.Contains(failure, "maint") && strings.Contains(calls, "one:stop") {
					t.Fatal("stopped before MAINT", calls)
				}
			})
		}
	}
}

func TestProxyCancellationNeverIgnored(t *testing.T) {
	target := multipleProxyTarget(true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	recorder := &proxyRecorder{}
	if err := targetProxyState(ctx, recorder, target, "maint", true, io.Discard, io.Discard); !errors.Is(err, context.Canceled) || len(recorder.calls) > 0 {
		t.Fatal(err, recorder.calls)
	}
	// Отмена во время индивидуальной паузы не должна запускать службу.
	target.Proxies[0].Target.WaitSeconds = 10
	ctx, cancel = context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := targetProxyState(ctx, recorder, target, "maint", true, io.Discard, io.Discard); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestProxyRecoveryContinuesAfterMaintFailure(t *testing.T) {
	target := multipleProxyTarget(true)
	recorder := &proxyRecorder{failures: map[string]bool{"proxy-a:maint": true, "proxy-b:maint": true}}
	recorder.fail = "one:upload:myapp:/opt/one"
	status, err := deployReleaseTarget(context.Background(), recorder, target, "unused", true, io.Discard, io.Discard)
	if err == nil || !recorder.restored || status != "rolled_back" {
		t.Fatal(status, err, recorder.calls)
	}
}
