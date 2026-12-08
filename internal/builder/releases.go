package builder

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"time"

	"gitea-builder/internal/deployer"
	"gitea-builder/internal/storage"
)

// releaseTargets фиксирует назначения без SSH-ключей и наследует общую HTTP-проверку проекта.
func releaseTargets(project storage.Project, targets []storage.ResolvedTarget) []storage.ResolvedTarget {
	if len(targets) == 0 && project.DeployHost != "" && project.S3Target == nil {
		targets = []storage.ResolvedTarget{{Project: project, Target: storage.DeployTarget{PreStartCommand: project.PreStartCommand, RollbackCommand: project.RollbackCommand, CommandTimeoutSeconds: project.CommandTimeoutSeconds, DeployPath: project.DeployPath, ServiceName: project.ServiceName, Rootless: project.Rootless}}}
	}
	for index := range targets {
		if targets[index].Target.HealthCheck == nil {
			targets[index].Target.HealthCheck = project.HealthCheck
		}
	}
	return targets
}

// releaseDestinations создаёт безопасную для API запись целей в исходном порядке.
func releaseDestinations(targets []storage.ResolvedTarget) []storage.ReleaseTarget {
	result := make([]storage.ReleaseTarget, 0, len(targets))
	for _, target := range targets {
		snapshot := storage.ReleaseTarget{ServerID: target.Project.DeployServerID, Host: target.Project.DeployHost, Port: target.Project.DeployPort, User: target.Project.DeployUser, DeployPath: target.Project.DeployPath, Artifact: target.Target.Artifact, ServiceName: target.Project.ServiceName, Rootless: target.Project.Rootless, Status: "pending"}
		for _, proxy := range target.HAProxies() {
			snapshot.HAProxyTargets = append(snapshot.HAProxyTargets, storage.ReleaseHAProxy{HAProxyTarget: proxy.Target, Host: proxy.Project.DeployHost, Port: proxy.Project.DeployPort, User: proxy.Project.DeployUser})
		}
		result = append(result, snapshot)
	}
	return result
}

// loadSourceRelease проверяет источник и окружение; прежние назначения обязательны для отката, продвижение использует production.
func (docker *Docker) loadSourceRelease(build storage.Build, targets []storage.ResolvedTarget) (*storage.Release, error) {
	if build.SourceReleaseID == nil {
		return nil, nil
	}
	var source storage.Release
	if err := docker.DB.Where("id = ? AND project_id = ? AND status = ? AND artifacts_expired_at IS NULL", *build.SourceReleaseID, build.ProjectID, "success").First(&source).Error; err != nil {
		return nil, errors.New("successful source release unavailable")
	}
	if err := storage.ValidateReleaseOperation(build, &source); err != nil {
		return nil, err
	}
	if build.Promotion {
		return &source, nil
	}
	destinations := releaseDestinations(targets)
	for index := range destinations {
		destinations[index].NormalizeHAProxies()
	}
	previous := append([]storage.ReleaseTarget(nil), source.Targets...)
	for index := range previous {
		previous[index].Status = "pending"
		previous[index].NormalizeHAProxies()
	}
	if len(destinations) == 0 || !reflect.DeepEqual(destinations, previous) {
		return nil, errors.New("deployment destinations changed; rollback refused")
	}
	return &source, nil
}

// deployRelease занимает общие назначения до завершения деплоя/восстановления и сохраняет манифест и итоги целей.
func (docker *Docker) deployRelease(ctx context.Context, build storage.Build, project storage.Project, targets []storage.ResolvedTarget, dir string, source *storage.Release, stdout, stderr io.Writer) error {
	fmt.Fprintln(stdout, "Waiting for deployment destinations")
	unlock, err := docker.locks.Acquire(ctx, append(deployer.SSHResources(targets), deployer.Resource{Scope: "environment", Name: fmt.Sprintf("%d:%s", build.ProjectID, build.Environment)}))
	if err != nil {
		return err
	}
	defer unlock()
	fmt.Fprintln(stdout, "Deployment destinations acquired")
	artifactBuildID := build.ID
	if source != nil {
		artifactBuildID = source.ArtifactBuildID
		if err := storage.VerifyArtifacts(dir, source.Artifacts); err != nil {
			return err
		}
	}
	artifacts, err := storage.BuildArtifacts(ctx, docker.DB, artifactBuildID, func() ([]storage.Artifact, error) {
		if source != nil {
			return source.Artifacts, nil
		}
		return storage.ArtifactManifestContext(ctx, dir)
	})
	if err != nil {
		return err
	}
	if source != nil && !reflect.DeepEqual(artifacts, source.Artifacts) {
		return errors.New("source release does not match build manifest")
	}
	if err := storage.ValidateReleaseArtifacts(artifacts, targets); err != nil {
		return err
	}
	var current storage.Build
	if err := docker.DB.First(&current, build.ID).Error; err != nil {
		return err
	}
	release := storage.Release{Environment: build.Environment, ProjectID: build.ProjectID, BuildID: build.ID, ArtifactBuildID: artifactBuildID, SourceReleaseID: build.SourceReleaseID, CommitSHA: current.CommitSHA, Status: "deploying", Artifacts: artifacts, Targets: releaseDestinations(targets)}
	if err := docker.DB.Create(&release).Error; err != nil {
		return err
	}
	// Результат цели сохраняется до перехода к следующей, чтобы частичный деплой был виден при сбое.
	report := func(index int, status string) error {
		release.Targets[index].Status = status
		err := docker.DB.Model(&release).Select("Targets").Updates(&release).Error
		if err == nil && docker.Changed != nil {
			docker.Changed(build.ID)
		}
		return err
	}
	err = deployer.DeployRelease(ctx, docker.Deployer, targets, dir, project.AutoRollback, report, stdout, stderr)
	status := "success"
	if err != nil {
		status = "failed"
	}
	if ctx.Err() != nil {
		status = "cancelled"
	}
	finished := time.Now()
	release.Status = status
	release.FinishedAt = &finished
	saveErr := docker.DB.Model(&release).Select("Status", "FinishedAt", "Targets").Updates(&release).Error
	return errors.Join(err, saveErr)
}

// releaseArtifactDir выбирает исходные неизменяемые артефакты для отката/продвижения без клонирования и компиляции.
func (docker *Docker) releaseArtifactDir(build storage.Build, source *storage.Release) string {
	identifier := build.ID
	if source != nil {
		identifier = source.ArtifactBuildID
	}
	return filepath.Join(docker.Config.Builder.ArtifactsDir, itoa(identifier))
}
