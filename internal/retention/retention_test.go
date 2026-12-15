package retention

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gitea-builder/internal/config"
	"gitea-builder/internal/queue"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

func fixture(t *testing.T) (*Manager, storage.Project) {
	t.Helper()
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	settings := new(config.Config)
	settings.Builder.ArtifactsDir = filepath.Join(t.TempDir(), "artifacts")
	settings.Logging.Dir = filepath.Join(t.TempDir(), "logs")
	settings.Retention = config.Retention{Interval: time.Hour, ArtifactDays: 30, LogDays: 30, KeepArtifacts: 1}
	return New(db, settings, &storage.AssetGuard{}), project
}

func addBuild(t *testing.T, manager *Manager, project storage.Project, age int, status string) storage.Build {
	t.Helper()
	finished := time.Now().Add(-time.Duration(age) * 24 * time.Hour)
	build := storage.Build{ProjectID: project.ID, CommitSHA: fmt.Sprint(age), Ref: "main", Status: status, Priority: "normal", QueuedAt: finished, FinishedAt: &finished}
	if err := manager.DB.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{manager.Config.Builder.ArtifactsDir, manager.Config.Logging.Dir} {
		dir := filepath.Join(root, fmt.Sprint(build.ID))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "app"), []byte("binary"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	step := storage.Step{BuildID: build.ID, Name: "deploy", Status: status, LogFilePath: filepath.Join(manager.Config.Logging.Dir, fmt.Sprint(build.ID), "app"), Tail: "private old tail", LogSize: 6}
	if err := manager.DB.Create(&step).Error; err != nil {
		t.Fatal(err)
	}
	return build
}

func addRelease(t *testing.T, manager *Manager, build storage.Build, status, targetStatus, destination string, pinned bool) storage.Release {
	t.Helper()
	manifest, err := storage.ArtifactManifest(filepath.Join(manager.Config.Builder.ArtifactsDir, fmt.Sprint(build.ID)))
	if err != nil {
		t.Fatal(err)
	}
	release := storage.Release{CreatedAt: finishedAt(build).Add(-time.Second), FinishedAt: build.FinishedAt, ProjectID: build.ProjectID, BuildID: build.ID, ArtifactBuildID: build.ID, Status: status, CommitSHA: build.CommitSHA, Pinned: pinned, Artifacts: manifest, Targets: []storage.ReleaseTarget{{Host: "app.internal", Port: 22, DeployPath: destination, Status: targetStatus}}}
	if err := manager.DB.Create(&release).Error; err != nil {
		t.Fatal(err)
	}
	return release
}

func exists(root string, identifier uint) bool {
	_, err := os.Stat(filepath.Join(root, fmt.Sprint(identifier)))
	return err == nil
}

func TestCleanupProtectsCurrentPinnedRollbackAndActive(t *testing.T) {
	manager, project := fixture(t)
	obsolete := addBuild(t, manager, project, 100, "success")
	addRelease(t, manager, obsolete, "success", "success", "/opt/app", false)
	pinned := addBuild(t, manager, project, 90, "success")
	addRelease(t, manager, pinned, "success", "success", "/opt/app", true)
	rollbackSource := addBuild(t, manager, project, 80, "success")
	source := addRelease(t, manager, rollbackSource, "success", "success", "/opt/app", false)
	current := addBuild(t, manager, project, 70, "success")
	addRelease(t, manager, current, "success", "success", "/opt/app", false)
	active := addBuild(t, manager, project, 60, "running")
	pending := storage.Build{ProjectID: project.ID, CommitSHA: "rollback", Ref: "main", Status: "pending", Priority: "normal", SourceReleaseID: &source.ID}
	if err := manager.DB.Create(&pending).Error; err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(manager.Config.Builder.ArtifactsDir, ".backups", "keep")
	os.MkdirAll(backupDir, 0o700)
	os.WriteFile(filepath.Join(backupDir, "binary"), []byte("restore"), 0o600)
	report, err := manager.Cleanup(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if report.ArtifactSets != 1 || report.LogSets != 4 || report.FreedBytes != 0 || report.Usage.BackupBytes != 7 {
		t.Fatal(report)
	}
	if !exists(manager.Config.Builder.ArtifactsDir, obsolete.ID) {
		t.Fatal("dry run removed files")
	}
	report, err = manager.Cleanup(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if report.ArtifactSets != 1 || report.FreedBytes != 30 {
		t.Fatal(report)
	}
	for _, build := range []storage.Build{pinned, rollbackSource, current, active} {
		if !exists(manager.Config.Builder.ArtifactsDir, build.ID) {
			t.Fatal("protected artifacts removed", build.ID)
		}
	}
	if exists(manager.Config.Builder.ArtifactsDir, obsolete.ID) || !exists(manager.Config.Logging.Dir, active.ID) {
		t.Fatal("wrong assets cleaned")
	}
	var expired storage.Build
	manager.DB.First(&expired, obsolete.ID)
	if expired.ArtifactsExpiredAt == nil || expired.LogsExpiredAt == nil {
		t.Fatal("expiry not recorded")
	}
	var step storage.Step
	manager.DB.Where("build_id = ?", obsolete.ID).First(&step)
	if step.LogExpiredAt == nil || step.LogFilePath != "" || step.Tail != "" {
		t.Fatal("log metadata not expired", step)
	}
	var count int64
	manager.DB.Model(&storage.Build{}).Count(&count)
	if count != 6 {
		t.Fatal("build history removed", count)
	}
	if _, err := os.Stat(backupDir); err != nil {
		t.Fatal("recovery backup removed")
	}
	if err := manager.SetPinned(context.Background(), source.ID, true); err != nil {
		t.Fatal(err)
	}
	report, err = manager.Cleanup(context.Background(), false)
	if err != nil || report.FreedBytes != 0 {
		t.Fatal("cleanup not idempotent", report, err)
	}
}

func TestPartialReleaseKeepsInstalledAndUncertainVersions(t *testing.T) {
	manager, project := fixture(t)
	old := addBuild(t, manager, project, 90, "success")
	addRelease(t, manager, old, "success", "success", "/opt/app", false)
	unknown := addBuild(t, manager, project, 80, "failed")
	addRelease(t, manager, unknown, "failed", "rollback_failed", "/opt/app", false)
	latest := addBuild(t, manager, project, 70, "failed")
	addRelease(t, manager, latest, "failed", "pending", "/opt/other", false)
	if _, err := manager.Cleanup(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	for _, build := range []storage.Build{old, unknown, latest} {
		if !exists(manager.Config.Builder.ArtifactsDir, build.ID) {
			t.Fatal("possibly installed version removed", build.ID)
		}
	}
}

func TestBudgetUsesOnlyUnprotectedAssetsAndReportsUnresolvedLimit(t *testing.T) {
	manager, project := fixture(t)
	manager.Config.Retention.ArtifactDays = 0
	manager.Config.Retention.LogDays = 0
	manager.Config.Retention.MaxBytes = 1
	old := addBuild(t, manager, project, 1, "success")
	addRelease(t, manager, old, "success", "success", "/app", true)
	newest := addBuild(t, manager, project, 0, "success")
	addRelease(t, manager, newest, "success", "success", "/app", false)
	report, err := manager.Cleanup(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if report.ArtifactSets != 0 || report.LogSets != 2 || !report.Usage.OverLimit {
		t.Fatal("protected files deleted to force a budget", report)
	}
	if !exists(manager.Config.Builder.ArtifactsDir, old.ID) {
		t.Fatal("pinned release removed")
	}
}

func TestCleanupRejectsUnsafeRootsAndIgnoresLinks(t *testing.T) {
	manager, project := fixture(t)
	old := addBuild(t, manager, project, 90, "success")
	addBuild(t, manager, project, 1, "success")
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "keep"), []byte("secret"), 0o600)
	os.Symlink(outside, filepath.Join(manager.Config.Builder.ArtifactsDir, fmt.Sprint(old.ID), "outside"))
	if _, err := manager.Cleanup(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Fatal("followed symlink during removal")
	}
	manager.Config.Logging.Dir = manager.Config.Builder.ArtifactsDir
	if _, err := manager.Cleanup(context.Background(), false); err == nil {
		t.Fatal("overlapping roots accepted")
	}
	manager.Config.Logging.Dir = filepath.Join(manager.Config.Builder.ArtifactsDir, "logs")
	if _, err := manager.Cleanup(context.Background(), false); err == nil {
		t.Fatal("nested roots accepted")
	}
	manager.Config.Builder.ArtifactsDir = "/"
	manager.Config.Logging.Dir = ""
	if _, err := manager.Cleanup(context.Background(), true); err == nil {
		t.Fatal("filesystem root accepted")
	}
}

func TestCancelledInventoryAndPinExpired(t *testing.T) {
	manager, project := fixture(t)
	old := addBuild(t, manager, project, 100, "success")
	release := addRelease(t, manager, old, "success", "pending", "/app", false)
	addBuild(t, manager, project, 1, "success")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := manager.Cleanup(ctx, false); err == nil {
		t.Fatal("cancel ignored")
	}
	if !exists(manager.Config.Builder.ArtifactsDir, old.ID) {
		t.Fatal("cancelled cleanup deleted files")
	}
	if _, err := manager.Cleanup(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if err := manager.SetPinned(context.Background(), release.ID, true); err == nil {
		t.Fatal("expired artifacts pinned")
	}
}

func TestEnqueueAndCleanupRaceCannotLoseRollbackArtifacts(t *testing.T) {
	for attempt := 0; attempt < 10; attempt++ {
		t.Run(fmt.Sprint(attempt), func(t *testing.T) {
			manager, project := fixture(t)
			old := addBuild(t, manager, project, 100, "success")
			release := addRelease(t, manager, old, "success", "pending", "/app", false)
			addBuild(t, manager, project, 0, "success")
			buildQueue := queue.New(manager.DB, nil, 1, time.Minute, "replace")
			manager.Guard = buildQueue.Assets
			begin := make(chan struct{})
			queued := make(chan error, 1)
			cleaned := make(chan error, 1)
			go func() {
				<-begin
				_, _, err := buildQueue.Enqueue(storage.Build{ProjectID: project.ID, CommitSHA: old.CommitSHA, Ref: "main", SourceReleaseID: &release.ID}, true)
				queued <- err
			}()
			go func() { <-begin; _, err := manager.Cleanup(context.Background(), false); cleaned <- err }()
			close(begin)
			enqueueErr, cleanupErr := <-queued, <-cleaned
			if cleanupErr != nil {
				t.Fatal(cleanupErr)
			}
			if enqueueErr == nil && !exists(manager.Config.Builder.ArtifactsDir, old.ID) {
				t.Fatal("queued rollback lost artifacts")
			}
			if enqueueErr != nil && exists(manager.Config.Builder.ArtifactsDir, old.ID) {
				t.Fatal("unexpected enqueue rejection", enqueueErr)
			}
		})
	}
}

func TestCancellationDoesNotWaitForInventoryBarrier(t *testing.T) {
	manager, project := fixture(t)
	buildQueue := queue.New(manager.DB, nil, 1, time.Minute, "replace")
	build, _, err := buildQueue.Enqueue(storage.Build{ProjectID: project.ID, CommitSHA: "a", Ref: "main"}, true)
	if err != nil {
		t.Fatal(err)
	}
	buildQueue.Assets.Lock()
	cancelled := make(chan error, 1)
	go func() { cancelled <- buildQueue.Cancel(build.ID, "cancel while inventory runs") }()
	select {
	case err := <-cancelled:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		buildQueue.Assets.Unlock()
		t.Fatal("cancellation blocked behind cleanup")
	}
	buildQueue.Assets.Unlock()
}

func TestSchedulerStopsAndDoesNotRunWhenDisabled(t *testing.T) {
	manager, _ := fixture(t)
	manager.Run(context.Background())
	manager.Config.Retention.Enabled = true
	manager.Config.Retention.Interval = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); manager.Run(ctx) }()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("maintenance goroutine leaked")
	}
}

func TestPinAndCleanupRaceHasAtomicOutcome(t *testing.T) {
	for attempt := 0; attempt < 10; attempt++ {
		t.Run(fmt.Sprint(attempt), func(t *testing.T) {
			manager, project := fixture(t)
			old := addBuild(t, manager, project, 100, "success")
			release := addRelease(t, manager, old, "success", "pending", "/app", false)
			addBuild(t, manager, project, 0, "success")
			begin := make(chan struct{})
			pinned := make(chan error, 1)
			cleaned := make(chan error, 1)
			go func() { <-begin; pinned <- manager.SetPinned(context.Background(), release.ID, true) }()
			go func() { <-begin; _, err := manager.Cleanup(context.Background(), false); cleaned <- err }()
			close(begin)
			pinErr, cleanupErr := <-pinned, <-cleaned
			if cleanupErr != nil {
				t.Fatal(cleanupErr)
			}
			if pinErr == nil && !exists(manager.Config.Builder.ArtifactsDir, old.ID) {
				t.Fatal("pinned release lost artifacts")
			}
			if pinErr != nil && exists(manager.Config.Builder.ArtifactsDir, old.ID) {
				t.Fatal("unexpected pin rejection", pinErr)
			}
		})
	}
}

func TestPeriodicCleanupActuallyRuns(t *testing.T) {
	manager, project := fixture(t)
	old := addBuild(t, manager, project, 90, "success")
	addBuild(t, manager, project, 0, "success")
	manager.Config.Retention.Enabled = true
	manager.Config.Retention.Interval = 5 * time.Millisecond
	changed := make(chan uint, 10)
	manager.Changed = func(identifier uint) { changed <- identifier }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); manager.Run(ctx) }()
	select {
	case <-changed:
	case <-time.After(2 * time.Second):
		t.Fatal("periodic cleanup did not run")
	}
	cancel()
	<-done
	if exists(manager.Config.Builder.ArtifactsDir, old.ID) {
		t.Fatal("periodic cleanup did not remove expired artifacts")
	}
}

func TestFreeSpaceLimitPreservesUnknownFilesAndProtectedVersions(t *testing.T) {
	manager, project := fixture(t)
	manager.Config.Retention.ArtifactDays = 0
	manager.Config.Retention.LogDays = 0
	manager.Config.Retention.MinFreeBytes = 1 << 62
	old := addBuild(t, manager, project, 90, "success")
	latest := addBuild(t, manager, project, 0, "success")
	unknown := filepath.Join(manager.Config.Builder.ArtifactsDir, "99999")
	os.MkdirAll(unknown, 0o700)
	os.WriteFile(filepath.Join(unknown, "keep"), []byte("orphan"), 0o600)
	report, err := manager.Cleanup(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Usage.LowDisk || report.ArtifactSets != 1 || report.LogSets != 2 {
		t.Fatal(report)
	}
	if exists(manager.Config.Builder.ArtifactsDir, old.ID) || !exists(manager.Config.Builder.ArtifactsDir, latest.ID) {
		t.Fatal("wrong candidates under free space pressure")
	}
	if _, err := os.Stat(filepath.Join(unknown, "keep")); err != nil {
		t.Fatal("unknown data removed")
	}
}

func TestPinRejectsTamperedManifestAndRootAliases(t *testing.T) {
	manager, project := fixture(t)
	build := addBuild(t, manager, project, 90, "success")
	release := addRelease(t, manager, build, "success", "pending", "/app", false)
	os.WriteFile(filepath.Join(manager.Config.Builder.ArtifactsDir, fmt.Sprint(build.ID), "app"), []byte("tampered"), 0o600)
	if err := manager.SetPinned(context.Background(), release.ID, true); err == nil {
		t.Fatal("pinned altered artifacts")
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(manager.Config.Builder.ArtifactsDir, alias); err != nil {
		t.Fatal(err)
	}
	manager.Config.Logging.Dir = filepath.Join(alias, "nested")
	if _, err := manager.Cleanup(context.Background(), false); err == nil {
		t.Fatal("nested roots hidden by parent alias accepted")
	}
}

func TestLatestSuccessfulLegacyOrS3BuildSurvivesManyFailures(t *testing.T) {
	manager, project := fixture(t)
	successful := addBuild(t, manager, project, 100, "success")
	failed := addBuild(t, manager, project, 90, "failed")
	newest := addBuild(t, manager, project, 80, "failed")
	if _, err := manager.Cleanup(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if !exists(manager.Config.Builder.ArtifactsDir, successful.ID) || !exists(manager.Config.Builder.ArtifactsDir, newest.ID) {
		t.Fatal("last successful or minimum retained version lost")
	}
	if exists(manager.Config.Builder.ArtifactsDir, failed.ID) {
		t.Fatal("unprotected failure did not expire")
	}
}

func TestHistoricalOverlappingDeploymentsAreConservativelyRetained(t *testing.T) {
	manager, project := fixture(t)
	first := addBuild(t, manager, project, 100, "success")
	addRelease(t, manager, first, "success", "success", "/app", false)
	long := addBuild(t, manager, project, 90, "success")
	longRelease := addRelease(t, manager, long, "success", "success", "/app", false)
	overlapping := addBuild(t, manager, project, 80, "success")
	addRelease(t, manager, overlapping, "success", "success", "/app", false)
	finished := finishedAt(overlapping).Add(time.Hour)
	if err := manager.DB.Model(&longRelease).Update("finished_at", finished).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Cleanup(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	for _, build := range []storage.Build{first, long, overlapping} {
		if !exists(manager.Config.Builder.ArtifactsDir, build.ID) {
			t.Fatal("ambiguous historical version removed", build.ID)
		}
	}
	confirmed := addBuild(t, manager, project, 70, "success")
	addRelease(t, manager, confirmed, "success", "success", "/app", false)
	if _, err := manager.Cleanup(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if exists(manager.Config.Builder.ArtifactsDir, long.ID) || exists(manager.Config.Builder.ArtifactsDir, overlapping.ID) || !exists(manager.Config.Builder.ArtifactsDir, confirmed.ID) {
		t.Fatal("new confirmed deployment did not supersede historical ambiguity")
	}
}

func TestLatestEnvironmentArtifactsRemainProtected(t *testing.T) {
	manager, project := fixture(t)
	manager.Config.Retention.KeepArtifacts = 0
	stage := addBuild(t, manager, project, 90, "success")
	production := addBuild(t, manager, project, 80, "success")
	obsolete := addBuild(t, manager, project, 100, "success")
	manager.DB.Model(&stage).Update("environment", "staging")
	manager.DB.Model(&production).Update("environment", "production")
	manager.DB.Model(&obsolete).Update("environment", "staging")
	if _, err := manager.Cleanup(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if !exists(manager.Config.Builder.ArtifactsDir, stage.ID) || !exists(manager.Config.Builder.ArtifactsDir, production.ID) || exists(manager.Config.Builder.ArtifactsDir, obsolete.ID) {
		t.Fatal("latest artifacts of one environment were lost")
	}
}

func TestActiveUpdateSourceProtectedFromCleanup(t *testing.T) {
	manager, project := fixture(t)
	old := addBuild(t, manager, project, 90, "success")
	addBuild(t, manager, project, 0, "success")
	publication := storage.UpdatePublication{ProjectID: project.ID, Enabled: true, Revision: 1, ActiveBuildID: &old.ID}
	if err := manager.DB.Create(&publication).Error; err != nil {
		t.Fatal(err)
	}
	bundle := storage.UpdateBundle{BuildID: old.ID, ProjectID: project.ID, ArtifactBuildID: old.ID, Platform: "linux-amd64", Revision: 1, Manifest: []byte("{}"), Signature: []byte("signature")}
	if err := manager.DB.Create(&bundle).Error; err != nil {
		t.Fatal(err)
	}
	manager.Config.Retention.KeepArtifacts = 0
	if _, err := manager.Cleanup(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if !exists(manager.Config.Builder.ArtifactsDir, old.ID) {
		t.Fatal("active update source removed")
	}
	if err := manager.DB.Model(&publication).Update("active_build_id", nil).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Cleanup(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := manager.DB.Model(&storage.UpdateBundle{}).Where("build_id = ?", old.ID).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("expired update metadata remains", err)
	}
}
