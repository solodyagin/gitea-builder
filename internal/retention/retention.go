package retention

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	"gorm.io/gorm"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
)

type Manager struct {
	Changed   func(uint)
	DB        *gorm.DB
	Config    *config.Config
	Guard     *storage.AssetGuard
	statusMu  sync.Mutex
	lastRun   *time.Time
	lastError bool
}

type Usage struct {
	ArtifactsBytes     int64  `json:"artifacts_bytes"`
	LogsBytes          int64  `json:"logs_bytes"`
	BackupBytes        int64  `json:"backup_bytes"`
	TotalBytes         int64  `json:"total_bytes"`
	ProtectedArtifacts int    `json:"protected_artifacts"`
	Disks              []disk `json:"disks"`
	OverLimit          bool   `json:"over_limit"`
	LowDisk            bool   `json:"low_disk"`
}

type Report struct {
	Policy           config.Retention `json:"policy"`
	IntervalSeconds  int64            `json:"interval_seconds"`
	Usage            Usage            `json:"usage"`
	DryRun           bool             `json:"dry_run"`
	ArtifactSets     int              `json:"artifact_sets"`
	LogSets          int              `json:"log_sets"`
	ReclaimableBytes int64            `json:"reclaimable_bytes"`
	FreedBytes       int64            `json:"freed_bytes"`
	LastRun          *time.Time       `json:"last_run"`
	LastError        bool             `json:"last_error"`
}

// New связывает обслуживание с тем же барьером файлов, что и очередь запуска откатов.
func New(db *gorm.DB, configuration *config.Config, guard *storage.AssetGuard) *Manager {
	return &Manager{DB: db, Config: configuration, Guard: guard}
}

// Run выполняет периодическую очистку только при явном включении; отмена останавливает обход файлов.
func (manager *Manager) Run(ctx context.Context) {
	if !manager.Config.Retention.Enabled {
		return
	}
	ticker := time.NewTicker(manager.Config.Retention.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := manager.Cleanup(ctx, false); err != nil && ctx.Err() == nil {
				slog.Error("storage cleanup failed", "error", err)
			}
		}
	}
}

// Cleanup строит предпросмотр либо удаляет только незакреплённые и неиспользуемые файлы, сохраняя историю БД.
// Барьер исключает гонку с pin и Enqueue; активные сборки продолжают работать и отменяться независимо.
func (manager *Manager) Cleanup(ctx context.Context, dryRun bool) (report Report, resultErr error) {
	manager.Guard.Lock()
	defer manager.Guard.Unlock()
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if err := validateRoots(manager.Config.Builder.ArtifactsDir, manager.Config.Logging.Dir); err != nil {
		return report, err
	}
	report.Policy = manager.Config.Retention
	report.IntervalSeconds = int64(manager.Config.Retention.Interval / time.Second)
	report.DryRun = dryRun
	manager.statusMu.Lock()
	report.LastRun = manager.lastRun
	report.LastError = manager.lastError
	manager.statusMu.Unlock()
	if !dryRun {
		defer func() {
			now := time.Now()
			manager.statusMu.Lock()
			manager.lastRun = &now
			manager.lastError = resultErr != nil
			report.LastRun = &now
			report.LastError = resultErr != nil
			manager.statusMu.Unlock()
		}()
	}
	artifacts, totalArtifacts, backups, artifactDisk, err := scanAssets(ctx, manager.Config.Builder.ArtifactsDir, "artifacts")
	if err != nil {
		return report, err
	}
	logs, totalLogs, _, logDisk, err := scanAssets(ctx, manager.Config.Logging.Dir, "logs")
	if err != nil {
		return report, err
	}
	entries := append(artifacts, logs...)
	report.Usage = Usage{ArtifactsBytes: totalArtifacts - backups, LogsBytes: totalLogs, BackupBytes: backups, TotalBytes: totalArtifacts + totalLogs, Disks: []disk{}}
	spaces := map[uint64]disk{}
	if manager.Config.Builder.ArtifactsDir != "" {
		spaces[artifactDisk.Device] = artifactDisk
	}
	if manager.Config.Logging.Dir != "" {
		spaces[logDisk.Device] = logDisk
	}
	var builds []storage.Build
	if err := manager.DB.WithContext(ctx).Order("id DESC").Find(&builds).Error; err != nil {
		return report, err
	}
	var releases []storage.Release
	if err := manager.DB.WithContext(ctx).Order("id DESC").Find(&releases).Error; err != nil {
		return report, err
	}
	protected := protectedArtifacts(builds, releases)
	var activeBundles []storage.UpdateBundle
	if err := manager.DB.WithContext(ctx).Joins("JOIN update_publications ON update_publications.project_id = update_bundles.project_id AND update_publications.active_build_id = update_bundles.build_id").Find(&activeBundles).Error; err != nil {
		return report, err
	}
	for _, bundle := range activeBundles {
		protected[bundle.ArtifactBuildID] = true
	}
	protectLatest(entries, builds, report.Policy.KeepArtifacts, protected)
	byBuild := map[uint]storage.Build{}
	for _, build := range builds {
		byBuild[build.ID] = build
	}
	for _, entry := range artifacts {
		if protected[entry.buildID] {
			report.Usage.ProtectedArtifacts++
		}
	}
	// Сначала рассматриваются самые старые завершённые данные; порядок не зависит от обхода файловой системы.
	sort.Slice(entries, func(first, second int) bool {
		firstBuild, secondBuild := byBuild[entries[first].buildID], byBuild[entries[second].buildID]
		if !finishedAt(firstBuild).Equal(finishedAt(secondBuild)) {
			return finishedAt(firstBuild).Before(finishedAt(secondBuild))
		}
		return assetKey(entries[first]) < assetKey(entries[second])
	})
	remaining := report.Usage.TotalBytes
	now := time.Now()
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		build, exists := byBuild[entry.buildID]
		if !exists || !storage.Terminal(build.Status) {
			continue
		}
		if entry.kind == "artifacts" && protected[entry.buildID] {
			continue
		}
		days := report.Policy.ArtifactDays
		if entry.kind == "logs" {
			days = report.Policy.LogDays
		}
		expired := (days > 0 && finishedAt(build).Before(now.Add(-time.Duration(days)*24*time.Hour))) || (entry.kind == "artifacts" && build.ArtifactsExpiredAt != nil) || (entry.kind == "logs" && build.LogsExpiredAt != nil)
		space := spaces[entry.device]
		pressure := (report.Policy.MaxBytes > 0 && remaining > report.Policy.MaxBytes) || (report.Policy.MinFreeBytes > 0 && space.FreeBytes < uint64(report.Policy.MinFreeBytes))
		if !expired && !pressure {
			continue
		}
		if !dryRun {
			if err := manager.expire(ctx, entry, now); err != nil {
				return report, err
			}
			if err := removeAsset(entry); err != nil {
				return report, err
			}
			report.FreedBytes += entry.size
			if manager.Changed != nil {
				manager.Changed(entry.buildID)
			}
		}
		if entry.kind == "artifacts" {
			report.ArtifactSets++
		} else {
			report.LogSets++
		}
		report.ReclaimableBytes += entry.size
		remaining -= entry.size
		space.FreeBytes += uint64(entry.size)
		spaces[entry.device] = space
	}
	// Предпросмотр возвращает текущие значения; после удаления повторно читается фактическое свободное место.
	if !dryRun {
		_, artifactTotal, backupTotal, newArtifactDisk, err := scanAssets(ctx, manager.Config.Builder.ArtifactsDir, "artifacts")
		if err != nil {
			return report, err
		}
		_, logTotal, _, newLogDisk, err := scanAssets(ctx, manager.Config.Logging.Dir, "logs")
		if err != nil {
			return report, err
		}
		report.Usage.ArtifactsBytes = artifactTotal - backupTotal
		report.Usage.BackupBytes = backupTotal
		report.Usage.LogsBytes = logTotal
		report.Usage.TotalBytes = artifactTotal + logTotal
		if manager.Config.Builder.ArtifactsDir != "" {
			spaces[newArtifactDisk.Device] = newArtifactDisk
		}
		if manager.Config.Logging.Dir != "" {
			spaces[newLogDisk.Device] = newLogDisk
		}
	} else {
		// Для предупреждений в предпросмотре нужны фактические, а не прогнозируемые свободные байты.
		if manager.Config.Builder.ArtifactsDir != "" {
			spaces[artifactDisk.Device] = artifactDisk
		}
		if manager.Config.Logging.Dir != "" {
			spaces[logDisk.Device] = logDisk
		}
	}
	report.Usage.OverLimit = report.Policy.MaxBytes > 0 && report.Usage.TotalBytes > report.Policy.MaxBytes
	for _, space := range spaces {
		report.Usage.Disks = append(report.Usage.Disks, space)
		if report.Policy.MinFreeBytes > 0 && space.FreeBytes < uint64(report.Policy.MinFreeBytes) {
			report.Usage.LowDisk = true
		}
	}
	sort.Slice(report.Usage.Disks, func(first, second int) bool {
		return report.Usage.Disks[first].Device < report.Usage.Disks[second].Device
	})
	return report, nil
}

// finishedAt возвращает время завершения с безопасным резервом для старых записей без finished_at.
func finishedAt(build storage.Build) time.Time {
	if build.FinishedAt != nil {
		return *build.FinishedAt
	}
	return build.QueuedAt
}

// expire фиксирует недоступность файлов до удаления; повторный запуск завершит очистку после файловой ошибки.
func (manager *Manager) expire(ctx context.Context, entry asset, now time.Time) error {
	return manager.DB.WithContext(ctx).Transaction(func(transaction *gorm.DB) error {
		if entry.kind == "artifacts" {
			if err := transaction.Model(&storage.Release{}).Where("artifact_build_id = ?", entry.buildID).Update("artifacts_expired_at", now).Error; err != nil {
				return err
			}
			if err := transaction.Where("artifact_build_id = ?", entry.buildID).Delete(&storage.UpdateBundle{}).Error; err != nil {
				return err
			}
			return transaction.Model(&storage.Build{}).Where("id = ?", entry.buildID).Update("artifacts_expired_at", now).Error
		}
		if err := transaction.Model(&storage.Step{}).Where("build_id = ?", entry.buildID).Updates(map[string]any{"log_expired_at": now, "log_file_path": "", "log_size": 0, "tail": ""}).Error; err != nil {
			return err
		}
		return transaction.Model(&storage.Build{}).Where("id = ?", entry.buildID).Update("logs_expired_at", now).Error
	})
}

// SetPinned меняет закрепление под общим барьером, проверяя наличие и SHA-256 файлов перед защитой.
func (manager *Manager) SetPinned(ctx context.Context, releaseID uint, pinned bool) error {
	manager.Guard.Lock()
	defer manager.Guard.Unlock()
	if pinned {
		var release storage.Release
		if err := manager.DB.WithContext(ctx).First(&release, releaseID).Error; err != nil {
			return err
		}
		if release.Status != "success" || release.ArtifactsExpiredAt != nil {
			return errors.New("release artifacts unavailable")
		}
		dir := filepath.Join(manager.Config.Builder.ArtifactsDir, strconv.FormatUint(uint64(release.ArtifactBuildID), 10))
		if err := storage.VerifyArtifacts(dir, release.Artifacts); err != nil {
			return errors.New("release artifacts unavailable or changed")
		}
	}
	query := manager.DB.WithContext(ctx).Model(&storage.Release{}).Where("id = ?", releaseID)
	if pinned {
		query = query.Where("status = ? AND artifacts_expired_at IS NULL", "success")
	}
	result := query.Update("pinned", pinned)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("release cannot be pinned because artifacts are unavailable")
	}
	return nil
}
