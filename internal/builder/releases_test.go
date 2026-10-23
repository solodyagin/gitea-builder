package builder

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitea-builder/internal/config"
	"gitea-builder/internal/deployer"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

type releaseFake struct{ uploads int }

func (fake *releaseFake) Service(context.Context, storage.Project, string, io.Writer, io.Writer) error {
	return nil
}

func (fake *releaseFake) Upload(context.Context, storage.Project, string, io.Writer) error {
	fake.uploads++
	return nil
}

func (fake *releaseFake) UploadFile(context.Context, storage.Project, string, string, io.Writer) error {
	fake.uploads++
	return nil
}

func (fake *releaseFake) UploadS3(context.Context, storage.Project, string, io.Writer) error {
	return nil
}

func (fake *releaseFake) HAProxyState(context.Context, storage.Project, storage.HAProxyTarget, string, io.Writer) error {
	return nil
}

func (fake *releaseFake) BackupFiles(context.Context, storage.Project, string, string) (*deployer.Backup, error) {
	return &deployer.Backup{Restore: func(context.Context) error { return nil }, Close: func() error { return nil }}, nil
}

func TestReleaseRollbackSkipsDockerBuildAndVerifiesDestinations(t *testing.T) {
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	project.DeployHost = "app.internal"
	project.DeployPath = "/opt/app"
	project.DeployPort = 22
	project.DeployUser = "deploy"
	project.ServiceName = "app.service"
	if err := db.Save(&project).Error; err != nil {
		t.Fatal(err)
	}
	configuration := new(config.Config)
	configuration.Builder.ArtifactsDir = t.TempDir()
	configuration.Logging.Dir = t.TempDir()
	// Откат не обращается к Docker, кроме совместимой очистки ресурсов в конце задания.
	dockerAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_ping") {
			w.Header().Set("API-Version", "1.47")
			fmt.Fprint(w, "OK")
			return
		}
		if r.Method != "DELETE" {
			t.Errorf("rollback used Docker: %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(204)
	}))
	defer dockerAPI.Close()
	configuration.Builder.DockerHost = strings.Replace(dockerAPI.URL, "http://", "tcp://", 1)
	runner, err := New(db, configuration)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Client.Close()
	fake := &releaseFake{}
	runner.Deployer = fake
	build := storage.Build{ProjectID: project.ID, Project: project, Ref: "main", CommitSHA: strings.Repeat("a", 40), Status: "success", Priority: "normal"}
	if err := db.Omit("Project").Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	dir := runner.releaseArtifactDir(build, nil)
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "app"), []byte("binary"), 0o755)
	targets := releaseTargets(project, nil)
	if err := runner.deployRelease(context.Background(), build, project, targets, dir, nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	var release storage.Release
	if err := db.First(&release).Error; err != nil {
		t.Fatal(err)
	}
	if release.Status != "success" || release.Targets[0].Status != "success" || len(release.Artifacts) != 1 {
		t.Fatal(release)
	}
	rollback := storage.Build{ProjectID: project.ID, Project: project, Ref: "main", CommitSHA: build.CommitSHA, Status: "running", Priority: "normal", SourceReleaseID: &release.ID}
	if err := db.Omit("Project").Create(&rollback).Error; err != nil {
		t.Fatal(err)
	}
	for index, name := range storage.StepNames {
		db.Create(&storage.Step{BuildID: rollback.ID, Name: name, Position: index, Status: "pending"})
	}
	if err := runner.Run(context.Background(), rollback); err != nil {
		t.Fatal(err)
	}
	if fake.uploads != 2 {
		t.Fatal("expected original and rollback deployments", fake.uploads)
	}
	var deployed storage.Release
	if err := db.Where("build_id = ?", rollback.ID).First(&deployed).Error; err != nil {
		t.Fatal(err)
	}
	if deployed.ArtifactBuildID != build.ID || deployed.SourceReleaseID == nil || *deployed.SourceReleaseID != release.ID {
		t.Fatal(deployed)
	}
	var skipped int64
	db.Model(&storage.Step{}).Where("build_id = ? AND status = ?", rollback.ID, "skipped").Count(&skipped)
	if skipped != 7 {
		t.Fatal("rollback rebuilt artifacts or repeated service lifecycle", skipped)
	}
	changed := append([]storage.ResolvedTarget(nil), targets...)
	changed[0].Project.DeployPath = "/opt/elsewhere"
	if _, err := runner.loadSourceRelease(rollback, changed); err == nil {
		t.Fatal("rollback changed destination")
	}
	os.WriteFile(filepath.Join(dir, "app"), []byte("tampered"), 0o755)
	if err := runner.Run(context.Background(), rollback); err == nil {
		t.Fatal("corrupt artifacts deployed")
	}
	if fake.uploads != 2 {
		t.Fatal("modified services before integrity check")
	}
}
