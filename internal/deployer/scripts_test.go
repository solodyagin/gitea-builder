package deployer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gitea-builder/internal/storage"
)

type scriptRecorder struct {
	releaseRecorder
	events []string
	fail   string
	cancel context.CancelFunc
	failed bool
}

func (recorder *scriptRecorder) event(ctx context.Context, event string) error {
	recorder.events = append(recorder.events, event)
	if err := ctx.Err(); err != nil {
		return err
	}
	if event == recorder.fail && !recorder.failed {
		recorder.failed = true
		if recorder.cancel != nil {
			recorder.cancel()
			return context.Canceled
		}
		return errors.New("injected failure")
	}
	return nil
}

func (recorder *scriptRecorder) CheckBash(ctx context.Context, _ storage.Project) error {
	return recorder.event(ctx, "bash")
}

func (recorder *scriptRecorder) Service(ctx context.Context, _ storage.Project, action string, _, _ io.Writer) error {
	return recorder.event(ctx, action)
}

func (recorder *scriptRecorder) HAProxyState(ctx context.Context, _ storage.Project, _ storage.HAProxyTarget, state string, _ io.Writer) error {
	return recorder.event(ctx, state)
}

func (recorder *scriptRecorder) UploadFile(ctx context.Context, _ storage.Project, _, _ string, _ io.Writer) error {
	return recorder.event(ctx, "upload")
}

func (recorder *scriptRecorder) BackupFiles(ctx context.Context, _ storage.Project, _, _ string) (*Backup, error) {
	if err := recorder.event(ctx, "backup"); err != nil {
		return nil, err
	}
	return &Backup{Directory: "retained", Close: func() error { return recorder.event(context.Background(), "close") }, Restore: func(ctx context.Context) error { return recorder.event(ctx, "restore") }}, nil
}

func (recorder *scriptRecorder) RunScript(ctx context.Context, _ storage.Project, directory, script string, timeout time.Duration, _, _ io.Writer) error {
	if directory != "/opt" || timeout != 300*time.Second {
		return errors.New("incorrect script directory or timeout")
	}
	return recorder.event(ctx, script)
}

func TestReleaseCommandsAndRecovery(t *testing.T) {
	success := []string{"bash", "maint", "stop", "backup", "upload", "prepare", "start", "is-active --quiet", "ready", "close"}
	for _, failure := range []string{"", "bash", "backup", "upload", "prepare", "start", "is-active --quiet", "ready", "rollback", "restore"} {
		t.Run(failure, func(t *testing.T) {
			targets := rollingTargets()[:1]
			targets[0].Target.PreStartCommand = "prepare"
			targets[0].Target.RollbackCommand = "rollback"
			recorder := &scriptRecorder{fail: failure}
			if failure == "rollback" || failure == "restore" {
				recorder.fail = "prepare"
			}
			// Для проверки неудачной компенсации используем отдельный адаптер ниже.
			var client ReleaseClient = recorder
			if failure == "rollback" || failure == "restore" {
				client = &recoveryFailure{scriptRecorder: recorder, stage: failure}
			}
			var statuses []string
			var log bytes.Buffer
			err := DeployRelease(context.Background(), client, targets, "unused", true, func(_ int, status string) error { statuses = append(statuses, status); return nil }, &log, &log)
			if failure == "" {
				if err != nil || !reflect.DeepEqual(recorder.events, success) || statuses[len(statuses)-1] != "success" {
					t.Fatal(err, recorder.events, statuses)
				}
				return
			}
			if err == nil {
				t.Fatal("failure ignored")
			}
			events := strings.Join(recorder.events, ",")
			if failure == "bash" {
				if events != "bash" || len(statuses) != 0 {
					t.Fatal(events, statuses)
				}
				return
			}
			if failure == "backup" || failure == "upload" {
				if strings.Contains(events, "prepare") || strings.Contains(events, "rollback") {
					t.Fatal(events)
				}
				return
			}
			if strings.Count(events, "prepare") != 1 || strings.Count(events, "rollback") != 1 {
				t.Fatal(events)
			}
			if failure == "rollback" || failure == "restore" {
				if statuses[len(statuses)-1] != "rollback_failed" || strings.Contains(events, "start") || strings.Contains(events, "close") {
					t.Fatal(events, statuses)
				}
				if failure == "rollback" && strings.Contains(events, "restore") {
					t.Fatal(events)
				}
			} else {
				if statuses[len(statuses)-1] != "rolled_back" || !strings.HasSuffix(events, "maint,stop,rollback,restore,start,is-active --quiet,ready,close") {
					t.Fatal(events, statuses)
				}
			}
		})
	}
}

type recoveryFailure struct {
	*scriptRecorder
	stage string
}

func (recorder *recoveryFailure) RunScript(ctx context.Context, project storage.Project, directory, script string, timeout time.Duration, stdout, stderr io.Writer) error {
	if script == "rollback" && recorder.stage == "rollback" {
		recorder.events = append(recorder.events, "rollback")
		return errors.New("compensation failed")
	}
	return recorder.scriptRecorder.RunScript(ctx, project, directory, script, timeout, stdout, stderr)
}

func (recorder *recoveryFailure) BackupFiles(ctx context.Context, project storage.Project, dir, artifact string) (*Backup, error) {
	backup, err := recorder.scriptRecorder.BackupFiles(ctx, project, dir, artifact)
	if err == nil && recorder.stage == "restore" {
		backup.Restore = func(context.Context) error {
			recorder.events = append(recorder.events, "restore")
			return errors.New("restore failed")
		}
	}
	return backup, err
}

func TestReleaseCommandsCancelAndValidateBeforeMutation(t *testing.T) {
	targets := rollingTargets()
	targets[1].Target.PreStartCommand = "prepare"
	recorder := &scriptRecorder{}
	err := DeployRelease(context.Background(), recorder, targets, "unused", true, func(int, string) error { return nil }, io.Discard, io.Discard)
	if err == nil || len(recorder.events) != 0 {
		t.Fatal("invalid later target changed earlier target", err, recorder.events)
	}
	targets = targets[:1]
	targets[0].Target.PreStartCommand, targets[0].Target.RollbackCommand = "prepare", "rollback"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	recorder = &scriptRecorder{fail: "prepare", cancel: cancel}
	var status string
	err = DeployRelease(ctx, recorder, targets, "unused", true, func(_ int, next string) error { status = next; return nil }, io.Discard, io.Discard)
	if !errors.Is(err, context.Canceled) || status != "rolled_back" {
		t.Fatal(err, status, recorder.events)
	}
	if err := DeployRelease(context.Background(), recorder, targets, "unused", false, func(int, string) error { return nil }, io.Discard, io.Discard); err == nil {
		t.Fatal("commands without recovery accepted")
	}
}

func TestSSHScriptExecution(t *testing.T) {
	client, project := fixture(t)
	directory := filepath.Join(t.TempDir(), "directory with ' quote")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := client.CheckBash(context.Background(), project); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	script := "printf 'prepared' > state\nprintf 'output'\nprintf 'error-output' >&2"
	if err := client.RunScript(context.Background(), project, directory, script, time.Second, &out, &out); err != nil {
		t.Fatal(err)
	}
	state, err := os.ReadFile(filepath.Join(directory, "state"))
	if err != nil || string(state) != "prepared" || !strings.Contains(out.String(), "output") || strings.Contains(out.String(), script) {
		t.Fatal(err, string(state), out.String())
	}
	for _, script := range []string{"false\nprintf bad > bad", "false | true\nprintf bad > bad"} {
		if err := client.RunScript(context.Background(), project, directory, script, time.Second, io.Discard, io.Discard); err == nil {
			t.Fatal("shell failure ignored")
		}
	}
	if _, err := os.Stat(filepath.Join(directory, "bad")); !os.IsNotExist(err) {
		t.Fatal("script continued after failure", err)
	}
	if err := client.RunScript(context.Background(), project, directory, "printf x >> attempts\n# fixture:drop-reply", time.Second, io.Discard, io.Discard); err == nil {
		t.Fatal("lost exit status ignored")
	}
	attempts, err := os.ReadFile(filepath.Join(directory, "attempts"))
	if err != nil || string(attempts) != "x" {
		t.Fatal("script repeated", string(attempts), err)
	}
	if err := client.RunScript(context.Background(), project, directory, "sleep 0.2", 20*time.Millisecond, io.Discard, io.Discard); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("timeout ignored", err)
	}
}

func TestSSHReleaseCommandsRestoreFilesAndExternalState(t *testing.T) {
	client, project := fixture(t)
	dir := t.TempDir()
	project.DeployPath, project.ServiceName, project.Rootless = dir, "fixture.service", true
	if err := os.WriteFile(filepath.Join(dir, "app"), []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "external"), []byte("old-state"), 0o600); err != nil {
		t.Fatal(err)
	}
	artifacts := t.TempDir()
	if err := os.WriteFile(filepath.Join(artifacts, "app"), []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := storage.ResolvedTarget{Project: project, Target: storage.DeployTarget{PreStartCommand: "test \"$(cat app)\" = new\nprintf changed > external\nfalse", RollbackCommand: "test \"$(cat app)\" = new\nprintf old-state > external"}}
	var status string
	var log bytes.Buffer
	err := DeployRelease(context.Background(), client, []storage.ResolvedTarget{target}, artifacts, true, func(_ int, next string) error { status = next; return nil }, &log, &log)
	if err == nil || status != "rolled_back" {
		t.Fatal(err, status, log.String())
	}
	for name, expected := range map[string]string{"app": "old", "external": "old-state"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(data) != expected {
			t.Fatal(name, string(data), err)
		}
	}
	if strings.Contains(log.String(), target.Target.PreStartCommand) {
		t.Fatal("script text leaked")
	}
}
