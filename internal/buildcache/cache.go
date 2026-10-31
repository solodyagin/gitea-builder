// Package buildcache управляет постоянными кэшами проектов на Docker-хосте.
package buildcache

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"
	"gorm.io/gorm"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
)

var ErrBusy = errors.New("project cache is in use")

type DockerClient interface {
	VolumeCreate(context.Context, client.VolumeCreateOptions) (client.VolumeCreateResult, error)
	VolumeRemove(context.Context, string, client.VolumeRemoveOptions) (client.VolumeRemoveResult, error)
	DiskUsage(context.Context, client.DiskUsageOptions) (client.DiskUsageResult, error)
}

type Manager struct {
	db       *gorm.DB
	docker   DockerClient
	settings config.BuildCache
	mutex    sync.Mutex
	active   map[uint]bool
}

// New создаёт общий менеджер для билдера, ручной и фоновой очистки.
func New(db *gorm.DB, docker DockerClient, settings config.BuildCache) *Manager {
	return &Manager{db: db, docker: docker, settings: settings, active: make(map[uint]bool)}
}

// Acquire резервирует кэш до удаления использующих его контейнеров; initialize готовит права тома.
func (manager *Manager) Acquire(ctx context.Context, projectID uint, initialize func(context.Context, string) error) (string, func(), error) {
	manager.mutex.Lock()
	defer manager.mutex.Unlock()
	if manager.active[projectID] {
		return "", nil, ErrBusy
	}
	var cache storage.BuildCache
	err := manager.db.WithContext(ctx).First(&cache, "project_id = ?", projectID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		cache = storage.BuildCache{ProjectID: projectID, VolumeName: "builder-cache-" + rand.Text(), LastUsedAt: time.Now()}
		// Сначала сохраняем имя: сбой Docker не должен оставлять неучтённый том.
		err = manager.db.WithContext(ctx).Create(&cache).Error
	}
	if err != nil {
		return "", nil, err
	}
	if _, err = manager.docker.VolumeCreate(ctx, client.VolumeCreateOptions{Name: cache.VolumeName, Labels: map[string]string{"gitea-builder": "true", "gitea-builder-cache": "true"}}); err != nil {
		return "", nil, err
	}
	if err = initialize(ctx, cache.VolumeName); err != nil {
		return "", nil, err
	}
	if err = manager.db.WithContext(ctx).Model(&cache).Update("last_used_at", time.Now()).Error; err != nil {
		return "", nil, err
	}
	manager.active[projectID] = true
	var once sync.Once
	return cache.VolumeName, func() {
		once.Do(func() {
			manager.mutex.Lock()
			defer manager.mutex.Unlock()
			defer delete(manager.active, projectID)
			releaseContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := manager.db.WithContext(releaseContext).Model(&cache).Update("last_used_at", time.Now()).Error; err != nil {
				slog.Warn("cannot update build cache usage", "project_id", projectID, "error", err)
			}
		})
	}, nil
}

// Clear удаляет только свободный кэш; повторное удаление безопасно.
func (manager *Manager) Clear(ctx context.Context, projectID uint) error {
	manager.mutex.Lock()
	defer manager.mutex.Unlock()
	if manager.active[projectID] {
		return ErrBusy
	}
	var cache storage.BuildCache
	if err := manager.db.WithContext(ctx).First(&cache, "project_id = ?", projectID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	return manager.remove(ctx, cache)
}

// remove удаляет том без force и только затем запись, позволяя повторить неудачную очистку.
func (manager *Manager) remove(ctx context.Context, cache storage.BuildCache) error {
	if _, err := manager.docker.VolumeRemove(ctx, cache.VolumeName, client.VolumeRemoveOptions{}); err != nil && !errdefs.IsNotFound(err) {
		return err
	}
	return manager.db.WithContext(ctx).Delete(&cache).Error
}

// Cleanup удаляет свободные устаревшие кэши и освобождает бюджет от самых старых к новым.
func (manager *Manager) Cleanup(ctx context.Context) error {
	manager.mutex.Lock()
	defer manager.mutex.Unlock()
	var caches []storage.BuildCache
	if err := manager.db.WithContext(ctx).Order("last_used_at, project_id").Find(&caches).Error; err != nil {
		return err
	}
	if len(caches) == 0 {
		return nil
	}
	var projectIDs []uint
	if err := manager.db.WithContext(ctx).Model(&storage.Project{}).Pluck("id", &projectIDs).Error; err != nil {
		return err
	}
	existing := make(map[uint]bool, len(projectIDs))
	for _, projectID := range projectIDs {
		existing[projectID] = true
	}
	// Возраст и удалённые проекты обслуживаются даже при недоступном измерении объёма.
	var result error
	survivors := make([]storage.BuildCache, 0, len(caches))
	for _, cache := range caches {
		if !manager.active[cache.ProjectID] && (!existing[cache.ProjectID] || time.Since(cache.LastUsedAt) >= manager.settings.IdleTTL) {
			if err := manager.remove(ctx, cache); err == nil {
				continue
			} else {
				result = errors.Join(result, err)
			}
		}
		survivors = append(survivors, cache)
	}
	if manager.settings.MaxBytes == 0 || len(survivors) == 0 {
		return result
	}
	usage, err := manager.docker.DiskUsage(ctx, client.DiskUsageOptions{Volumes: true, Verbose: true})
	if err != nil {
		return errors.Join(result, err)
	}
	sizes := make(map[string]int64)
	for _, item := range usage.Volumes.Items {
		if item.UsageData != nil && item.UsageData.Size >= 0 {
			sizes[item.Name] = item.UsageData.Size
		}
	}
	var total int64
	for _, cache := range survivors {
		if size, known := sizes[cache.VolumeName]; known {
			total += size
		} else {
			slog.Warn("build cache size unavailable", "project_id", cache.ProjectID)
		}
	}
	for _, cache := range survivors {
		if total <= manager.settings.MaxBytes {
			break
		}
		size, known := sizes[cache.VolumeName]
		if manager.active[cache.ProjectID] || !known {
			continue
		}
		if err := manager.remove(ctx, cache); err != nil {
			result = errors.Join(result, err)
		} else {
			total -= size
		}
	}
	return result
}

// Run обслуживает кэши независимо от enable_cache и политики хранения артефактов.
func (manager *Manager) Run(ctx context.Context) {
	ticker := time.NewTicker(manager.settings.CleanupInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cleanupContext, cancel := context.WithTimeout(ctx, 5*time.Minute)
			if err := manager.Cleanup(cleanupContext); err != nil && ctx.Err() == nil {
				slog.Warn("build cache cleanup failed", "error", err)
			}
			cancel()
		}
	}
}
