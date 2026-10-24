package queue

import (
	"strings"
	"testing"
	"time"

	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

func TestQueueEnvironmentIsolationAndSourceValidation(t *testing.T) {
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	config := storage.EnvironmentConfig{DeployTargets: []storage.DeployTarget{{Artifact: "app"}}}
	project.Environments = &storage.Environments{Staging: config, Production: config}
	db.Save(&project)
	queue := New(db, nil, 1, time.Minute, "replace")
	stage, _, err := queue.Enqueue(storage.Build{ProjectID: project.ID, Ref: "main", CommitSHA: strings.Repeat("a", 40)}, true)
	if err != nil || stage.Environment != "staging" {
		t.Fatal("default environment not staging", err)
	}
	db.Model(&stage).Update("status", "success")
	source := storage.Release{ProjectID: project.ID, BuildID: stage.ID, ArtifactBuildID: stage.ID, Environment: "staging", CommitSHA: stage.CommitSHA, Status: "success", Artifacts: []storage.Artifact{}, Targets: []storage.ReleaseTarget{}}
	if err := db.Create(&source).Error; err != nil {
		t.Fatal(err)
	}
	promoted, duplicate, err := queue.Enqueue(storage.Build{ProjectID: project.ID, Environment: "production", Promotion: true, SourceReleaseID: &source.ID}, true)
	if err != nil || duplicate || promoted.CommitSHA != source.CommitSHA {
		t.Fatal("promotion did not use source identity", err)
	}
	// Новая staging-сборка не заменяет ожидающее продвижение того же commit.
	next, duplicate, err := queue.Enqueue(storage.Build{ProjectID: project.ID, CommitSHA: source.CommitSHA}, true)
	if err != nil || duplicate || next.Environment != "staging" {
		t.Fatal("environments deduplicated together", err)
	}
	var saved storage.Build
	db.First(&saved, promoted.ID)
	if saved.Status != "pending" {
		t.Fatal("staging superseded production")
	}
	for _, invalid := range []storage.Build{
		{ProjectID: project.ID, Environment: "production"},
		{ProjectID: project.ID, Environment: "unknown"},
		{ProjectID: project.ID, Environment: "production", SourceReleaseID: &source.ID},
		{ProjectID: project.ID, Environment: "staging", SourceReleaseID: &source.ID, Promotion: true},
	} {
		if _, _, err := queue.Enqueue(invalid, true); err == nil {
			t.Fatal("invalid environment operation queued")
		}
	}
}
