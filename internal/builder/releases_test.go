package builder

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gitea-builder/internal/config"
	"gitea-builder/internal/deployer"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

type releaseFake struct {
	uploads int
	scripts []string
}

func (fake *releaseFake) CheckBash(context.Context, storage.Project) error { return nil }
func (fake *releaseFake) RunScript(_ context.Context, _ storage.Project, _, script string, _ time.Duration, _, _ io.Writer) error {
	fake.scripts = append(fake.scripts, script)
	return nil
}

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
	server := storage.DeployServer{Name: "app", Kind: "ssh", Host: "app.internal", Port: 22, User: "deploy"}
	if err := db.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	project.AutoRollback = true
	project.DeployTargets = []storage.DeployTarget{{ServerID: server.ID, Artifact: "app", DeployPath: "/opt/app", ServiceName: "app.service", PreStartCommand: "initial prepare", RollbackCommand: "undo"}}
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
	targets, err := storage.ResolveDeployTargets(db, project)
	if err != nil {
		t.Fatal(err)
	}
	targets = releaseTargets(project, targets)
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
	var manifest storage.BuildArtifactManifest
	if err := db.First(&manifest, "build_id = ?", build.ID).Error; err != nil || !reflect.DeepEqual(manifest.Artifacts, release.Artifacts) {
		t.Fatal("release did not use build manifest", manifest, err)
	}
	project.DeployTargets[0].PreStartCommand = "current prepare"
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
	if fake.uploads != 2 || strings.Join(fake.scripts, ",") != "initial prepare,current prepare" {
		t.Fatal("expected original and rollback deployments with current commands", fake.uploads, fake.scripts)
	}
	var deployed storage.Release
	if err := db.Where("build_id = ?", rollback.ID).First(&deployed).Error; err != nil {
		t.Fatal(err)
	}
	if deployed.ArtifactBuildID != build.ID || deployed.SourceReleaseID == nil || *deployed.SourceReleaseID != release.ID {
		t.Fatal(deployed)
	}
	var manifestCount int64
	if err := db.Model(&storage.BuildArtifactManifest{}).Count(&manifestCount).Error; err != nil || manifestCount != 1 {
		t.Fatal("rollback duplicated source manifest", manifestCount, err)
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

func TestPromotionUsesStagingArtifactsAndProductionPlanWithoutDocker(t *testing.T) {
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	server := storage.DeployServer{Name: "environments", Kind: "ssh", Host: "app.internal", Port: 22, User: "deploy"}
	if err := db.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	project.Environments = &storage.Environments{
		Staging:    storage.EnvironmentConfig{DeployTargets: []storage.DeployTarget{{ServerID: server.ID, Artifact: "app", DeployPath: "/opt/staging/app", ServiceName: "stage-app"}}},
		Production: storage.EnvironmentConfig{DeployTargets: []storage.DeployTarget{{ServerID: server.ID, Artifact: "app", DeployPath: "/opt/production/app", ServiceName: "prod-app"}}},
	}
	project.Environments.Staging.AutoRollback = true
	project.Environments.Production.AutoRollback = true
	project.Environments.Staging.DeployTargets[0].PreStartCommand = "staging prepare"
	project.Environments.Staging.DeployTargets[0].RollbackCommand = "staging undo"
	project.Environments.Production.DeployTargets[0].PreStartCommand = "production prepare"
	project.Environments.Production.DeployTargets[0].RollbackCommand = "production undo"
	project.BuildCommand = "exit 77"
	project.GitCredentials = "unavailable-git-credentials"
	if err := db.Save(&project).Error; err != nil {
		t.Fatal(err)
	}
	configuration := new(config.Config)
	configuration.Builder.DockerHost = "unix:///no-docker-required-for-promotion"
	configuration.Builder.ArtifactsDir = t.TempDir()
	configuration.Logging.Dir = t.TempDir()
	runner, err := New(db, configuration)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Client.Close()
	fake := &releaseFake{}
	runner.Deployer = fake
	original := storage.Build{ProjectID: project.ID, Environment: "staging", CommitSHA: strings.Repeat("b", 40), Ref: "main", Status: "success", Priority: "normal"}
	if err := db.Create(&original).Error; err != nil {
		t.Fatal(err)
	}
	dir := runner.releaseArtifactDir(original, nil)
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "app"), []byte("tested-stage-artifact"), 0o755)
	stage, err := storage.ProjectForEnvironment(project, "staging")
	if err != nil {
		t.Fatal(err)
	}
	stageTargets, err := storage.ResolveDeployTargets(db, stage)
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.deployRelease(context.Background(), original, stage, stageTargets, dir, nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	var source storage.Release
	if err := db.First(&source).Error; err != nil {
		t.Fatal(err)
	}
	promotion := storage.Build{ProjectID: project.ID, Project: project, Environment: "production", Promotion: true, SourceReleaseID: &source.ID, CommitSHA: original.CommitSHA, Ref: "main", Status: "running", Priority: "normal"}
	if err := db.Omit("Project").Create(&promotion).Error; err != nil {
		t.Fatal(err)
	}
	for position, name := range storage.StepNames {
		db.Create(&storage.Step{BuildID: promotion.ID, Name: name, Position: position, Status: "pending"})
	}
	if err := runner.Run(context.Background(), promotion); err != nil {
		t.Fatal(err)
	}
	var deployed storage.Release
	if err := db.Where("build_id = ?", promotion.ID).First(&deployed).Error; err != nil {
		t.Fatal(err)
	}
	if deployed.Environment != "production" || deployed.ArtifactBuildID != original.ID || deployed.SourceReleaseID == nil || *deployed.SourceReleaseID != source.ID || deployed.Targets[0].DeployPath != "/opt/production/app" || deployed.Artifacts[0].SHA256 != source.Artifacts[0].SHA256 {
		t.Fatal("promotion did not reuse verified staging artifacts")
	}
	var skipped int64
	db.Model(&storage.Step{}).Where("build_id = ? AND status = ?", promotion.ID, "skipped").Count(&skipped)
	if skipped != 7 || fake.uploads != 2 || strings.Join(fake.scripts, ",") != "staging prepare,production prepare" {
		t.Fatal("promotion rebuilt or redeployed staging", skipped, fake.uploads)
	}
	// Повторный деплой production использует его собственную историю и исходные артефакты staging.
	rollback := promotion
	rollback.ID = 0
	rollback.Promotion = false
	rollback.SourceReleaseID = &deployed.ID
	db.Omit("Project").Create(&rollback)
	for position, name := range storage.StepNames {
		db.Create(&storage.Step{BuildID: rollback.ID, Name: name, Position: position, Status: "pending"})
	}
	if err := runner.Run(context.Background(), rollback); err != nil {
		t.Fatal(err)
	}
	if fake.uploads != 3 {
		t.Fatal("production rollback did not deploy")
	}
	rollback.SourceReleaseID = &source.ID
	if err := runner.Run(context.Background(), rollback); err == nil {
		t.Fatal("rollback crossed environments")
	}
	os.WriteFile(filepath.Join(dir, "app"), []byte("corrupt"), 0o755)
	if err := runner.Run(context.Background(), promotion); err == nil {
		t.Fatal("corrupt source was promoted")
	}
	if fake.uploads != 3 {
		t.Fatal("services changed before verifying artifacts")
	}
}

func TestRollbackAcceptsLegacyHAProxySnapshot(t *testing.T) {
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	proxy := storage.HAProxyTarget{ServerID: 2, Socket: "/run/haproxy/admin.sock", Backend: "apps", Server: "app"}
	target := storage.ResolvedTarget{Project: storage.Project{DeployHost: "app", DeployPort: 22, DeployPath: "/opt/app"}, Proxies: []storage.ResolvedHAProxy{{Target: proxy, Project: storage.Project{DeployHost: "proxy", DeployPort: 22, DeployUser: "deploy"}}}}
	snapshot := releaseDestinations([]storage.ResolvedTarget{target})
	snapshot[0].HAProxyTargets = nil
	snapshot[0].HAProxy = &proxy
	snapshot[0].ProxyHost, snapshot[0].ProxyPort, snapshot[0].ProxyUser = "proxy", 22, "deploy"
	sourceBuild := storage.Build{ProjectID: project.ID, Status: "success"}
	if err := db.Create(&sourceBuild).Error; err != nil {
		t.Fatal(err)
	}
	release := storage.Release{ProjectID: project.ID, BuildID: sourceBuild.ID, ArtifactBuildID: sourceBuild.ID, Artifacts: []storage.Artifact{}, Status: "success", Targets: snapshot}
	if err := db.Create(&release).Error; err != nil {
		t.Fatal(err)
	}
	runner := &Docker{DB: db}
	build := storage.Build{ProjectID: project.ID, SourceReleaseID: &release.ID}
	if _, err := runner.loadSourceRelease(build, []storage.ResolvedTarget{target}); err != nil {
		t.Fatal("legacy rollback refused", err)
	}
	target.Proxies[0].Target.IgnoreErrors = new(true)
	if _, err := runner.loadSourceRelease(build, []storage.ResolvedTarget{target}); err != nil {
		t.Fatal("policy change blocked rollback", err)
	}
	target.Proxies = append(target.Proxies, target.Proxies[0])
	if _, err := runner.loadSourceRelease(build, []storage.ResolvedTarget{target}); err == nil {
		t.Fatal("changed proxy list accepted")
	}
}
