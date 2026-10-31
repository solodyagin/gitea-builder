package buildcache

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

type fakeDocker struct {
	created                        []string
	removed                        []string
	sizes                          map[string]int64
	createErr, removeErr, usageErr error
}

func (docker *fakeDocker) VolumeCreate(_ context.Context, options client.VolumeCreateOptions) (client.VolumeCreateResult, error) {
	docker.created = append(docker.created, options.Name)
	return client.VolumeCreateResult{}, docker.createErr
}

func (docker *fakeDocker) VolumeRemove(_ context.Context, name string, options client.VolumeRemoveOptions) (client.VolumeRemoveResult, error) {
	if options.Force {
		panic("cache must never be force removed")
	}
	if docker.removeErr == nil {
		docker.removed = append(docker.removed, name)
	}
	return client.VolumeRemoveResult{}, docker.removeErr
}

func (docker *fakeDocker) DiskUsage(context.Context, client.DiskUsageOptions) (client.DiskUsageResult, error) {
	result := client.DiskUsageResult{}
	for name, size := range docker.sizes {
		result.Volumes.Items = append(result.Volumes.Items, volume.Volume{Name: name, UsageData: &volume.UsageData{Size: size}})
	}
	return result, docker.usageErr
}

func TestCacheReuseIsolationAndBusy(t *testing.T) {
	db := testutil.DB(t)
	docker := &fakeDocker{}
	manager := New(db, docker, config.BuildCache{IdleTTL: time.Hour})
	ctx := context.Background()
	initialized := 0
	initialize := func(context.Context, string) error { initialized++; return nil }
	name, release, err := manager.Acquire(ctx, 1, initialize)
	if err != nil || name == "" {
		t.Fatal(name, err)
	}
	if err := manager.Clear(ctx, 1); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	if _, _, err := manager.Acquire(ctx, 1, initialize); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	otherName, releaseOther, err := manager.Acquire(ctx, 2, initialize)
	if err != nil || otherName == name {
		t.Fatal(otherName, err)
	}
	releaseOther()
	release()
	release()
	reused, releaseAgain, err := manager.Acquire(ctx, 1, initialize)
	if err != nil || reused != name || initialized != 3 {
		t.Fatal(reused, initialized, err)
	}
	releaseAgain()
	if err := manager.Clear(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if err := manager.Clear(ctx, 1); err != nil || len(docker.removed) != 1 {
		t.Fatal(docker.removed, err)
	}
	replacement, releaseReplacement, err := manager.Acquire(ctx, 1, initialize)
	if err != nil || replacement == name {
		t.Fatal(replacement, err)
	}
	releaseReplacement()
}

func TestCacheFailureRetainsRegistryForRetry(t *testing.T) {
	for _, stage := range []string{"create", "initialize", "remove"} {
		t.Run(stage, func(t *testing.T) {
			db := testutil.DB(t)
			docker := &fakeDocker{}
			manager := New(db, docker, config.BuildCache{})
			problem := errors.New("unavailable")
			initialize := func(context.Context, string) error {
				if stage == "initialize" {
					return problem
				}
				return nil
			}
			if stage == "create" {
				docker.createErr = problem
			}
			_, release, err := manager.Acquire(context.Background(), 1, initialize)
			if stage != "remove" {
				if !errors.Is(err, problem) || release != nil {
					t.Fatal(err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				release()
				docker.removeErr = problem
				if err := manager.Clear(context.Background(), 1); !errors.Is(err, problem) {
					t.Fatal(err)
				}
			}
			var cache storage.BuildCache
			if err := db.First(&cache).Error; err != nil {
				t.Fatal("lost registry", err)
			}
			docker.createErr = nil
			docker.removeErr = nil
			if err := manager.Clear(context.Background(), 1); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCleanupAgeOrphanBudgetAndActive(t *testing.T) {
	db := testutil.DB(t)
	docker := &fakeDocker{sizes: map[string]int64{}}
	manager := New(db, docker, config.BuildCache{IdleTTL: 24 * time.Hour, MaxBytes: 15})
	ctx := context.Background()
	for identifier := uint(1); identifier <= 5; identifier++ {
		if identifier != 2 {
			if err := db.Create(&storage.Project{ID: identifier, Name: string(rune('a' + identifier))}).Error; err != nil {
				t.Fatal(err)
			}
		}
		name, release, err := manager.Acquire(ctx, identifier, func(context.Context, string) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		docker.sizes[name] = 10
		if identifier != 5 {
			release()
		} else {
			defer release()
		}
		age := time.Duration(6-identifier) * time.Hour
		if identifier == 1 {
			age = 48 * time.Hour
		}
		if err := db.Model(&storage.BuildCache{}).Where("project_id = ?", identifier).Update("last_used_at", time.Now().Add(-age)).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := manager.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	var remaining []storage.BuildCache
	db.Find(&remaining)
	if len(remaining) != 1 || remaining[0].ProjectID != 5 {
		t.Fatal(remaining)
	}
	if len(docker.removed) != 4 {
		t.Fatal(docker.removed)
	}
}

func TestCleanupWithoutMeasurementAndUnlimitedBudget(t *testing.T) {
	for _, maxBytes := range []int64{0, 1} {
		db := testutil.DB(t)
		project := testutil.Project(t, db)
		docker := &fakeDocker{usageErr: errors.New("no measurement")}
		manager := New(db, docker, config.BuildCache{IdleTTL: time.Hour, MaxBytes: maxBytes})
		name, release, err := manager.Acquire(context.Background(), project.ID, func(context.Context, string) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		release()
		err = manager.Cleanup(context.Background())
		if (maxBytes > 0) != (err != nil) {
			t.Fatal(err)
		}
		if len(docker.removed) != 0 {
			t.Fatal("removed live cache")
		}
		db.Model(&storage.BuildCache{}).Where("volume_name = ?", name).Update("last_used_at", time.Now().Add(-2*time.Hour))
		if err := manager.Cleanup(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(docker.removed) != 1 {
			t.Fatal(docker.removed)
		}
	}
}

func TestAcquireAndClearAreAtomic(t *testing.T) {
	db := testutil.DB(t)
	docker := &fakeDocker{}
	manager := New(db, docker, config.BuildCache{})
	started := make(chan struct{})
	proceed := make(chan struct{})
	var workers sync.WaitGroup
	workers.Go(func() {
		_, release, err := manager.Acquire(context.Background(), 1, func(context.Context, string) error { close(started); <-proceed; return nil })
		if err != nil {
			t.Error(err)
			return
		}
		// Keep the lease until the competing clear has returned.
		defer release()
		<-proceed
	})
	<-started
	result := make(chan error, 1)
	workers.Go(func() { result <- manager.Clear(context.Background(), 1) })
	proceed <- struct{}{}
	if err := <-result; !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	proceed <- struct{}{}
	workers.Wait()
}

func TestCleanupKeepsUnknownAndFailedVolumes(t *testing.T) {
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	docker := &fakeDocker{sizes: map[string]int64{}}
	manager := New(db, docker, config.BuildCache{IdleTTL: time.Hour, MaxBytes: 1})
	ctx := context.Background()
	name, release, err := manager.Acquire(ctx, project.ID, func(context.Context, string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	release()
	// Неизвестный размер не разрешает удалять свежий кэш ради бюджета.
	if err := manager.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	if len(docker.removed) != 0 {
		t.Fatal("removed cache with unknown size")
	}
	docker.sizes[name] = 100
	docker.removeErr = errors.New("volume in use by another container")
	if err := manager.Cleanup(ctx); err == nil {
		t.Fatal("lost removal error")
	}
	var cache storage.BuildCache
	if err := db.First(&cache).Error; err != nil {
		t.Fatal("lost retry metadata", err)
	}
	if err := db.Model(&cache).Update("last_used_at", time.Now().Add(-2*time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if err := manager.Cleanup(ctx); err == nil {
		t.Fatal("lost TTL removal error")
	}
	docker.removeErr = nil
	if err := manager.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	if len(docker.removed) != 1 {
		t.Fatal(docker.removed)
	}
}

func TestRunCleansAndStops(t *testing.T) {
	db := testutil.DB(t)
	docker := &fakeDocker{}
	manager := New(db, docker, config.BuildCache{IdleTTL: time.Hour, CleanupInterval: time.Millisecond})
	_, release, err := manager.Acquire(context.Background(), 999, func(context.Context, string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	release()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); manager.Run(ctx) }()
	for {
		var count int64
		if err := db.Model(&storage.BuildCache{}).Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		if count == 0 {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("periodic cleanup did not remove orphan")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("maintenance did not stop")
	}
}
