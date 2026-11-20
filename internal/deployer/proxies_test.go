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

func TestMixedProxyPolicies(t *testing.T) {
	for _, state := range []string{"maint", "ready"} {
		for _, failed := range []string{"proxy-a", "proxy-b", "both"} {
			t.Run(state+"/"+failed, func(t *testing.T) {
				target := multipleProxyTarget(true) // Старый флаг не должен перекрыть явное false.
				target.Proxies[0].Target.IgnoreErrors = new(true)
				target.Proxies[1].Target.IgnoreErrors = new(false)
				recorder := &proxyRecorder{failures: map[string]bool{}}
				if failed == "proxy-a" || failed == "both" {
					recorder.failures["proxy-a:"+state] = true
				}
				if failed == "proxy-b" || failed == "both" {
					recorder.failures["proxy-b:"+state] = true
				}
				var warnings bytes.Buffer
				err := targetProxyState(context.Background(), recorder, target, state, state == "maint", io.Discard, &warnings)
				if (err != nil) != (failed != "proxy-a") {
					t.Fatal(err, recorder.calls)
				}
				if failed != "proxy-b" && !strings.Contains(warnings.String(), "proxy-a") {
					t.Fatal("missing optional proxy warning")
				}
				if !strings.Contains(strings.Join(recorder.calls, ","), "proxy-b:"+state) {
					t.Fatal("required proxy was skipped")
				}
			})
		}
	}
}

func TestMixedReleaseFailureAndRecovery(t *testing.T) {
	for _, failure := range []string{"proxy-a:maint", "proxy-a:ready", "proxy-b:ready"} {
		t.Run(failure, func(t *testing.T) {
			target := multipleProxyTarget(false)
			target.Proxies[0].Target.IgnoreErrors = new(true)
			target.Proxies[1].Target.IgnoreErrors = new(false)
			recorder := &proxyRecorder{failures: map[string]bool{failure: true}}
			status, err := deployReleaseTarget(context.Background(), recorder, target, "unused", false, io.Discard, io.Discard)
			calls := strings.Join(recorder.calls, ",")
			if failure == "proxy-b:ready" {
				if err == nil || status != "failed" || !strings.HasSuffix(calls, "proxy-a:maint,proxy-b:maint") {
					t.Fatal("required failure did not isolate all proxies", status, err, calls)
				}
			} else if err != nil || status != "success" || !strings.Contains(calls, "proxy-b:ready") {
				t.Fatal("optional failure blocked deploy", status, err, calls)
			}
		})
	}
}
