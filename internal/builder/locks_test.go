package builder

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

type blockingDeployment struct {
	releaseFake
	entered      chan struct{}
	proceed      chan struct{}
	serviceCalls atomic.Int32
}

func (fake *blockingDeployment) Service(context.Context, storage.Project, string, io.Writer, io.Writer) error {
	fake.serviceCalls.Add(1)
	return nil
}

func (fake *blockingDeployment) Upload(ctx context.Context, _ storage.Project, _ string, _ io.Writer) error {
	close(fake.entered)
	select {
	case <-fake.proceed:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// lockTestTargets создаёт явно заданную цель с подключением для проверки блокировок.
func lockTestTargets(project storage.Project) []storage.ResolvedTarget {
	return []storage.ResolvedTarget{{Project: project, Target: storage.DeployTarget{Artifact: "app", DeployPath: project.DeployPath, ServiceName: project.ServiceName}}}
}

func (fake *blockingDeployment) UploadFile(ctx context.Context, project storage.Project, _, _ string, output io.Writer) error {
	return fake.Upload(ctx, project, "", output)
}

func TestDifferentProjectsShareDestinationLockUntilDeploymentCompletes(t *testing.T) {
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	settings := new(config.Config)
	fake := &blockingDeployment{entered: make(chan struct{}), proceed: make(chan struct{})}
	runner := &Docker{DB: db, Config: settings, Deployer: fake}
	project.DeployHost = "app.example"
	project.DeployPort = 22
	project.DeployUser = "deploy"
	project.DeployPath = "/opt/app"
	project.ServiceName = "app.service"
	target := lockTestTargets(project)
	build := storage.Build{ProjectID: project.ID, Ref: "main", CommitSHA: "a", Status: "running", Priority: "normal"}
	db.Create(&build)
	otherProject := project
	otherProject.ID = 0
	otherProject.Name = "other"
	db.Create(&otherProject)
	other := storage.Build{ProjectID: otherProject.ID, Ref: "main", CommitSHA: "b", Status: "running", Priority: "normal"}
	db.Create(&other)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "app"), []byte("binary"), 0o755)
	done := make(chan error, 1)
	go func() {
		done <- runner.deployRelease(context.Background(), build, project, target, dir, nil, io.Discard, io.Discard)
	}()
	<-fake.entered
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := runner.deployRelease(ctx, other, otherProject, target, dir, nil, io.Discard, io.Discard)
	if !errors.Is(err, context.DeadlineExceeded) || fake.serviceCalls.Load() != 1 {
		close(fake.proceed)
		<-done
		t.Fatal("second project touched shared service", err, fake.serviceCalls.Load())
	}
	close(fake.proceed)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if fake.serviceCalls.Load() != 3 {
		t.Fatal("first lifecycle not completed", fake.serviceCalls.Load())
	}
}

func TestEnvironmentLockCoversChangedDestinations(t *testing.T) {
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	project.DeployHost = "app.internal"
	project.DeployPort = 22
	project.DeployUser = "deploy"
	project.DeployPath = "/opt/old-app"
	project.ServiceName = "old-app"
	fake := &blockingDeployment{entered: make(chan struct{}), proceed: make(chan struct{})}
	runner := &Docker{DB: db, Config: new(config.Config), Deployer: fake}
	first := storage.Build{ProjectID: project.ID, Environment: "production", Ref: "main", CommitSHA: "old", Status: "running", Priority: "normal"}
	second := first
	second.ID = 0
	second.CommitSHA = "new"
	if err := db.Create(&first).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&second).Error; err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "app"), []byte("binary"), 0o755)
	done := make(chan error, 1)
	go func() {
		done <- runner.deployRelease(context.Background(), first, project, lockTestTargets(project), dir, nil, io.Discard, io.Discard)
	}()
	<-fake.entered
	changed := project
	changed.DeployPath = "/opt/new-app"
	changed.ServiceName = "new-app"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := runner.deployRelease(ctx, second, changed, lockTestTargets(changed), dir, nil, io.Discard, io.Discard)
	close(fake.proceed)
	firstErr := <-done
	if !errors.Is(err, context.DeadlineExceeded) || firstErr != nil || fake.serviceCalls.Load() != 3 {
		t.Fatal("environment allowed simultaneous deployment after destination change", err, firstErr)
	}
}
