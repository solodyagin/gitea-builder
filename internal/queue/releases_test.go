package queue

import (
	"testing"
	"time"

	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

func TestRollbackQueueDoesNotReplaceOrDeduplicateOrdinaryBuild(t *testing.T) {
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	queue := New(db, nil, 1, time.Minute, "replace")
	sourceBuild := storage.Build{ProjectID: project.ID, Ref: "main", CommitSHA: "previous", Status: "success", Priority: "normal"}
	db.Create(&sourceBuild)
	sourceRelease := storage.Release{ProjectID: project.ID, BuildID: sourceBuild.ID, ArtifactBuildID: sourceBuild.ID, CommitSHA: "previous", Status: "success", Artifacts: []storage.Artifact{}, Targets: []storage.ReleaseTarget{}}
	db.Create(&sourceRelease)
	source := sourceRelease.ID
	rollback, _, err := queue.Enqueue(storage.Build{ProjectID: project.ID, Ref: "main", CommitSHA: "previous", SourceReleaseID: &source}, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := queue.Enqueue(storage.Build{ProjectID: project.ID, Ref: "main", CommitSHA: "previous"}, true); err == nil {
		t.Fatal("rollback mistaken for build")
	}
	// Повтор вебхука сохраняет историческую дедупликацию SHA даже при активном ручном откате.
	if duplicateBuild, duplicate, err := queue.Enqueue(storage.Build{ProjectID: project.ID, Ref: "main", CommitSHA: "previous"}, false); err != nil || !duplicate || duplicateBuild.ID != rollback.ID {
		t.Fatal("webhook deduplication changed", duplicateBuild.ID, duplicate, err)
	}
	if _, _, err := queue.Enqueue(storage.Build{ProjectID: project.ID, Ref: "main", CommitSHA: "next"}, true); err != nil {
		t.Fatal(err)
	}
	var current storage.Build
	db.First(&current, rollback.ID)
	if current.Status != "pending" {
		t.Fatal("push cancelled explicit rollback", current.Status)
	}
}

func TestRecoveryMarksInterruptedRelease(t *testing.T) {
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	build := storage.Build{ProjectID: project.ID, CommitSHA: "abc", Ref: "main", Status: "running", Priority: "normal"}
	db.Create(&build)
	release := storage.Release{ProjectID: project.ID, BuildID: build.ID, ArtifactBuildID: build.ID, Status: "deploying", CommitSHA: "abc", Artifacts: []storage.Artifact{}, Targets: []storage.ReleaseTarget{{Status: "success"}, {Status: "deploying"}, {Status: "pending"}}}
	if err := db.Create(&release).Error; err != nil {
		t.Fatal(err)
	}
	queue := New(db, nil, 1, time.Minute, "replace")
	if err := queue.Recover(); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&release, release.ID).Error; err != nil {
		t.Fatal(err)
	}
	if release.Status != "interrupted" || release.Targets[0].Status != "success" || release.Targets[1].Status != "interrupted" || release.Targets[2].Status != "pending" {
		t.Fatal(release)
	}
}

func TestRetryDoesNotInheritExpiredAssetFlags(t *testing.T) {
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	queue := New(db, nil, 1, time.Minute, "replace")
	expired := time.Now()
	old := storage.Build{ProjectID: project.ID, CommitSHA: "old", Ref: "main", Priority: "normal", Status: "failed", ArtifactsExpiredAt: &expired, LogsExpiredAt: &expired}
	if err := db.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	retry, _, err := queue.Enqueue(old, true)
	if err != nil {
		t.Fatal(err)
	}
	if retry.ID == old.ID || retry.ArtifactsExpiredAt != nil || retry.LogsExpiredAt != nil {
		t.Fatal("fresh retry inherited deleted data flags", retry)
	}
	var saved storage.Build
	if err := db.First(&saved, retry.ID).Error; err != nil || saved.ArtifactsExpiredAt != nil || saved.LogsExpiredAt != nil {
		t.Fatal(saved, err)
	}
}
