package storage_test

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"

	"gitea-builder/internal/migrations"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

// manifestDatabase создаёт отдельную БД и сборку для проверки сохранения манифеста.
func manifestDatabase(t *testing.T) (*gorm.DB, storage.Build, string) {
	t.Helper()
	filename := filepath.Join(t.TempDir(), "manifests.db")
	db, err := storage.Open("sqlite", filename)
	if err != nil {
		t.Fatal(err)
	}
	connection, _ := db.DB()
	t.Cleanup(func() { connection.Close() })
	if err := migrations.Up(db, "sqlite"); err != nil {
		t.Fatal(err)
	}
	project := testutil.Project(t, db)
	build := storage.Build{ProjectID: project.ID, Ref: "main", Status: "success", Priority: "normal"}
	if err := db.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	return db, build, filename
}

func TestBuildArtifactsPersistOnceAcrossConnections(t *testing.T) {
	db, build, filename := manifestDatabase(t)
	other, err := storage.Open("sqlite", filename)
	if err != nil {
		t.Fatal(err)
	}
	connection, _ := other.DB()
	defer connection.Close()
	checkBuildArtifactsPersistence(t, db, other, build)
}

// checkBuildArtifactsPersistence проверяет однократное заполнение через независимые соединения с БД.
func checkBuildArtifactsPersistence(t *testing.T, db, other *gorm.DB, build storage.Build) {
	t.Helper()
	expected := []storage.Artifact{{Path: "app", Size: 6, SHA256: "baseline"}}
	var calls atomic.Int32
	generate := func() ([]storage.Artifact, error) {
		calls.Add(1)
		return expected, nil
	}
	var workers sync.WaitGroup
	start := make(chan struct{})
	for index := range 12 {
		database := db
		if index%2 == 0 {
			database = other
		}
		workers.Go(func() {
			<-start
			actual, err := storage.BuildArtifacts(context.Background(), database, build.ID, generate)
			if err != nil || !reflect.DeepEqual(actual, expected) {
				t.Errorf("manifest: %v, %v", actual, err)
			}
		})
	}
	close(start)
	workers.Wait()
	if calls.Load() != 1 {
		t.Fatalf("manifest generated %d times", calls.Load())
	}
	actual, err := storage.BuildArtifacts(context.Background(), db, build.ID, func() ([]storage.Artifact, error) {
		t.Error("saved manifest was recalculated")
		return nil, errors.New("files unavailable")
	})
	if err != nil || !reflect.DeepEqual(actual, expected) {
		t.Fatal(actual, err)
	}
}

func TestBuildArtifactsFailureDoesNotSaveManifest(t *testing.T) {
	db, build, _ := manifestDatabase(t)
	failed := errors.New("hash failed")
	if _, err := storage.BuildArtifacts(context.Background(), db, build.ID, func() ([]storage.Artifact, error) { return nil, failed }); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	if _, err := storage.BuildArtifacts(context.Background(), db, build.ID, func() ([]storage.Artifact, error) { return nil, nil }); err == nil {
		t.Fatal("empty manifest accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := storage.BuildArtifacts(ctx, db, build.ID, func() ([]storage.Artifact, error) {
		cancel()
		return []storage.Artifact{{Path: "app"}}, nil
	}); err == nil {
		t.Fatal("cancelled manifest accepted")
	}
	var count int64
	if err := db.Model(&storage.BuildArtifactManifest{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal(count, err)
	}
	if _, err := storage.BuildArtifacts(context.Background(), db, build.ID+1, func() ([]storage.Artifact, error) {
		t.Error("generated manifest for missing build")
		return nil, nil
	}); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal(err)
	}
	if _, err := storage.BuildArtifacts(context.Background(), db, build.ID, func() ([]storage.Artifact, error) {
		return []storage.Artifact{{Path: "app"}}, nil
	}); err != nil {
		t.Fatal("retry failed", err)
	}
}
