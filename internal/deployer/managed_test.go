package deployer

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitea-builder/internal/storage"
)

func (recorder *releaseRecorder) CheckBash(context.Context, storage.Project) error { return nil }
func (recorder *releaseRecorder) RunScript(context.Context, storage.Project, string, string, time.Duration, io.Writer, io.Writer) error {
	return nil
}

type releaseRecorder struct {
	rollingRecorder
	restoreFail bool
	restored    bool
	closed      bool
	backupFail  bool
}

func (recorder *releaseRecorder) Upload(ctx context.Context, project storage.Project, dir string, out io.Writer) error {
	return recorder.record(ctx, project.ServiceName+":upload")
}

func (recorder *releaseRecorder) BackupFiles(ctx context.Context, project storage.Project, _, _ string) (*Backup, error) {
	if recorder.backupFail {
		return nil, errors.New("backup unavailable")
	}
	return &Backup{Close: func() error { recorder.closed = true; return nil }, Restore: func(ctx context.Context) error {
		recorder.restored = true
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if recorder.restoreFail {
			return errors.New("restore unavailable")
		}
		return nil
	}}, nil
}

func TestReleaseRestoresFailedTargetAndStops(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		recorder := &releaseRecorder{rollingRecorder: rollingRecorder{fail: "one:upload:myapp:/opt/one"}}
		if cancelled {
			recorder.cancel = cancel
		}
		var statuses []string
		err := DeployRelease(ctx, recorder, rollingTargets(), "unused", true, func(_ int, status string) error { statuses = append(statuses, status); return nil }, io.Discard, io.Discard)
		cancel()
		if err == nil || !recorder.restored || !recorder.closed || strings.Join(statuses, ",") != "deploying,rolled_back" {
			t.Fatal(err, statuses, recorder)
		}
		if strings.Contains(strings.Join(recorder.calls, ","), "two:") {
			t.Fatal("updated later target", recorder.calls)
		}
	}
}

func TestReleaseRecoveryFailures(t *testing.T) {
	for _, kind := range []string{"backup", "restore", "report", "no-auto"} {
		t.Run(kind, func(t *testing.T) {
			recorder := &releaseRecorder{rollingRecorder: rollingRecorder{fail: "one:upload:myapp:/opt/one"}, backupFail: kind == "backup", restoreFail: kind == "restore"}
			var statuses []string
			err := DeployRelease(context.Background(), recorder, rollingTargets(), "unused", kind != "no-auto", func(_ int, status string) error {
				statuses = append(statuses, status)
				if kind == "report" {
					return errors.New("database down")
				}
				return nil
			}, io.Discard, io.Discard)
			if err == nil {
				t.Fatal("failure ignored")
			}
			if kind == "restore" && recorder.closed {
				t.Fatal("deleted the only recovery copy after failed restore")
			}
			if kind == "restore" && statuses[len(statuses)-1] != "rollback_failed" {
				t.Fatal(statuses)
			}
			if kind == "report" && len(recorder.calls) != 0 {
				t.Fatal("deployed without journal")
			}
			if kind == "backup" && strings.Contains(strings.Join(recorder.calls, ","), "upload") {
				t.Fatal("deployed without backup")
			}
			if kind == "no-auto" && recorder.restored {
				t.Fatal("unexpected rollback")
			}
		})
	}
}

func TestReleaseHealthFailureBeforeReady(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer server.Close()
	targets := rollingTargets()[:1]
	targets[0].Target.HealthCheck = &storage.HealthCheck{URL: server.URL, ExpectedStatus: 200, TimeoutSeconds: 1, Successes: 1}
	recorder := &releaseRecorder{}
	err := DeployRelease(context.Background(), recorder, targets, "unused", false, func(int, string) error { return nil }, io.Discard, io.Discard)
	if err == nil || strings.Contains(strings.Join(recorder.calls, ","), ":ready") {
		t.Fatal("unhealthy instance returned to traffic", err, recorder.calls)
	}
}

func TestBackupRestoresContentsModesAndMissingFiles(t *testing.T) {
	client, project := fixture(t)
	client.Config.Builder.ArtifactsDir = t.TempDir()
	dir := t.TempDir()
	if err := os.MkdirAll(project.DeployPath, 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "app"), []byte("new"), 0o755)
	os.WriteFile(filepath.Join(dir, "added"), []byte("added"), 0o755)
	remote := filepath.Join(project.DeployPath, "app")
	os.WriteFile(remote, []byte("old"), 0o750)
	backup, err := client.BackupFiles(context.Background(), project, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	if !strings.HasPrefix(backup.Directory, filepath.Join(client.Config.Builder.ArtifactsDir, ".backups")) {
		t.Fatal("backup not stored beside persistent artifacts", backup.Directory)
	}
	if _, err := os.Stat(filepath.Join(backup.Directory, "manifest.json")); err != nil {
		t.Fatal("recovery metadata missing", err)
	}
	if err := client.Upload(context.Background(), project, dir, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := backup.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(remote)
	if err != nil || string(data) != "old" {
		t.Fatal(string(data), err)
	}
	info, _ := os.Stat(remote)
	if info.Mode().Perm() != 0o750 {
		t.Fatal("mode lost")
	}
	if _, err := os.Stat(filepath.Join(project.DeployPath, "added")); !os.IsNotExist(err) {
		t.Fatal("new file not removed", err)
	}
	// Повторное восстановление после потерянного ответа не меняет результат.
	if err := backup.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	os.Remove(remote)
	os.Symlink(filepath.Join(dir, "app"), remote)
	if _, err := client.BackupFiles(context.Background(), project, dir, ""); err == nil {
		t.Fatal("remote symlink accepted")
	}
}

func TestBackupSingleArtifact(t *testing.T) {
	client, project := fixture(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "app"), []byte("new"), 0o755)
	os.MkdirAll(filepath.Dir(project.DeployPath), 0o700)
	os.WriteFile(project.DeployPath, []byte("old"), 0o755)
	backup, err := client.BackupFiles(context.Background(), project, dir, "app")
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	if err := client.UploadFile(context.Background(), project, dir, "app", io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := backup.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(project.DeployPath)
	if string(data) != "old" {
		t.Fatal(string(data))
	}
}
