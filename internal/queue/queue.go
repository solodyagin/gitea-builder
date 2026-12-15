package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"sync"
	"time"

	"gorm.io/gorm"

	"gitea-builder/internal/storage"
	"gitea-builder/internal/updates"
)

type Runner interface {
	Run(context.Context, storage.Build) error
}
type Queue struct {
	Updates  *updates.Service
	Assets   *storage.AssetGuard
	DB       *gorm.DB
	Runner   Runner
	Strategy string
	Timeout  time.Duration
	Max      int
	mu       sync.Mutex
	active   map[uint]context.CancelFunc
	wake     chan struct{}
	stop     chan struct{}
	done     chan struct{}
	stopped  bool
	wg       sync.WaitGroup
	OnChange func(uint)
}

// New создаёт очередь с заданными исполнителем, параллелизмом и стратегией дедупликации.
func New(db *gorm.DB, runner Runner, max int, timeout time.Duration, strategy string) *Queue {
	return &Queue{Assets: &storage.AssetGuard{}, DB: db, Runner: runner, Max: max, Timeout: timeout, Strategy: strategy, active: map[uint]context.CancelFunc{}, wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
}

// notify уведомляет подписчиков и будит планировщик без блокировки.
func (queue *Queue) notify(id uint) {
	if queue.OnChange != nil {
		queue.OnChange(id)
	}
	select {
	case queue.wake <- struct{}{}:
	default:
	}
}

// event сохраняет событие изменения состояния сборки.
func event(transaction *gorm.DB, id uint, kind, reason string) error {
	return transaction.Create(&storage.BuildEvent{BuildID: id, EventType: kind, Payload: fmt.Sprintf("%q", reason)}).Error
}

// Enqueue добавляет задание с дедупликацией по окружению и атомарной защитой артефактов отката/продвижения от очистки.
// Права отмены и смена статуса по-прежнему синхронизируются отдельной блокировкой очереди.
// Для одной базы данных должен работать только один планировщик.
func (queue *Queue) Enqueue(build storage.Build, retry bool) (storage.Build, bool, error) {
	queue.Assets.Lock()
	defer queue.Assets.Unlock()
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.stopped {
		return build, false, errors.New("server is shutting down")
	}
	if build.Priority == "" {
		build.Priority = "normal"
	}
	if build.Priority != "low" && build.Priority != "normal" && build.Priority != "high" {
		return build, false, errors.New("invalid priority")
	}
	duplicate := false
	err := queue.DB.Transaction(func(transaction *gorm.DB) error {
		var project storage.Project
		if operationErr := transaction.First(&project, build.ProjectID).Error; operationErr != nil {
			return operationErr
		}
		var source *storage.Release
		if build.SourceReleaseID != nil {
			source = new(storage.Release)
			if err := transaction.Where("id = ? AND project_id = ? AND status = ? AND artifacts_expired_at IS NULL", *build.SourceReleaseID, build.ProjectID, "success").First(source).Error; err != nil {
				return errors.New("source release is unavailable or expired")
			}
			build.CommitSHA = source.CommitSHA
			if build.Environment == "" {
				build.Environment = source.Environment
			}
		} else if build.Environment == "" && project.Environments != nil {
			build.Environment = "staging"
		}
		if _, err := storage.ProjectForEnvironment(project, build.Environment); err != nil {
			return err
		}
		if err := storage.ValidateReleaseOperation(build, source); err != nil {
			return err
		}
		if build.Ref == "" {
			build.Ref = project.TargetBranch
		}
		var old storage.Build
		check := transaction.Where("project_id = ? AND commit_sha = ? AND ref = ? AND environment = ?", build.ProjectID, build.CommitSHA, build.Ref, build.Environment)
		if retry {
			check = check.Where("status IN ?", []string{"pending", "running", "cancel_requested"})
		}
		operationErr := check.Order("id DESC").First(&old).Error
		if operationErr == nil {
			if retry && (!reflect.DeepEqual(build.SourceReleaseID, old.SourceReleaseID) || build.Promotion != old.Promotion) {
				return errors.New("another operation for this commit is already queued or running")
			}
			build = old
			duplicate = true
			return nil
		}
		if !errors.Is(operationErr, gorm.ErrRecordNotFound) {
			return operationErr
		}
		if queue.Strategy == "skip" && build.SourceReleaseID == nil {
			operationErr = transaction.Where("project_id = ? AND ref = ? AND status = ? AND environment = ? AND source_release_id IS NULL", build.ProjectID, build.Ref, "pending", build.Environment).First(&old).Error
			if operationErr == nil {
				build = old
				duplicate = true
				return nil
			}
			if !errors.Is(operationErr, gorm.ErrRecordNotFound) {
				return operationErr
			}
		}
		if queue.Strategy == "replace" && build.SourceReleaseID == nil {
			var pending []storage.Build
			if operationErr := transaction.Where("project_id = ? AND ref = ? AND status = ? AND environment = ? AND source_release_id IS NULL", build.ProjectID, build.Ref, "pending", build.Environment).Find(&pending).Error; operationErr != nil {
				return operationErr
			}
			for _, pendingBuild := range pending {
				if operationErr := transaction.Model(&pendingBuild).Updates(map[string]any{"status": "cancelled", "finished_at": time.Now(), "cancel_reason": "superseded"}).Error; operationErr != nil {
					return operationErr
				}
				if operationErr := transaction.Model(&storage.Step{}).Where("build_id = ?", pendingBuild.ID).Update("status", "skipped").Error; operationErr != nil {
					return operationErr
				}
				if operationErr := event(transaction, pendingBuild.ID, "cancelled", "superseded"); operationErr != nil {
					return operationErr
				}
			}
		}
		build.ID = 0
		build.Project = storage.Project{}
		build.Steps = nil
		build.Status = "pending"
		build.QueuedAt = time.Now()
		build.StartedAt = nil
		build.FinishedAt = nil
		build.CancelReason = ""
		build.ArtifactsExpiredAt = nil
		build.LogsExpiredAt = nil
		if operationErr := transaction.Omit("Project", "Steps").Create(&build).Error; operationErr != nil {
			return operationErr
		}
		for position, name := range storage.StepNames {
			if operationErr := transaction.Create(&storage.Step{BuildID: build.ID, Name: name, Position: position, Status: "pending"}).Error; operationErr != nil {
				return operationErr
			}
		}
		return event(transaction, build.ID, "queued", build.TriggeredBy)
	})
	if err == nil {
		queue.notify(build.ID)
	}
	return build, duplicate, err
}

var ErrCancelDenied = errors.New("cancellation not permitted for current build status")

// Cancel запрашивает отмену ожидающей или выполняющейся сборки.
func (queue *Queue) Cancel(id uint, reason string) error {
	return queue.CancelWithPolicy(id, reason, true, true)
}

// CancelWithPolicy проверяет статус и права под блокировкой планировщика,
// чтобы право отмены ожидающей задачи не позволяло остановить уже начавшуюся сборку.
func (queue *Queue) CancelWithPolicy(id uint, reason string, pending, running bool) error {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	err := queue.DB.Transaction(func(transaction *gorm.DB) error {
		var build storage.Build
		if operationErr := transaction.First(&build, id).Error; operationErr != nil {
			return operationErr
		}
		if (build.Status == "pending" && !pending) || ((build.Status == "running" || build.Status == "cancel_requested") && !running) {
			return ErrCancelDenied
		}
		previousStatus := build.Status
		switch build.Status {
		case "pending":
			if operationErr := transaction.Model(&build).Updates(map[string]any{"status": "cancelled", "finished_at": time.Now(), "cancel_reason": reason}).Error; operationErr != nil {
				return operationErr
			}
			if operationErr := transaction.Model(&storage.Step{}).Where("build_id = ?", id).Update("status", "skipped").Error; operationErr != nil {
				return operationErr
			}
		case "running":
			if operationErr := transaction.Model(&build).Updates(map[string]any{"status": "cancel_requested", "cancel_reason": reason}).Error; operationErr != nil {
				return operationErr
			}
		case "cancel_requested":
			return nil
		default:
			return errors.New("build is already finished")
		}
		kind := "cancel_requested"
		if previousStatus == "pending" {
			kind = "cancelled"
		}
		return event(transaction, id, kind, reason)
	})
	if err == nil {
		if cancel := queue.active[id]; cancel != nil {
			cancel()
		}
		queue.notify(id)
	}
	return err
}

// Recover помечает прерванные при остановке сервера сборки и их шаги.
func (queue *Queue) Recover() error {
	return queue.DB.Transaction(func(transaction *gorm.DB) error {
		var builds []storage.Build
		if operationErr := transaction.Where("status IN ?", []string{"running", "cancel_requested"}).Find(&builds).Error; operationErr != nil {
			return operationErr
		}
		for _, build := range builds {
			if operationErr := interruptRelease(transaction, build.ID); operationErr != nil {
				return operationErr
			}
			if operationErr := transaction.Model(&build).Updates(map[string]any{"status": "failed", "cancel_reason": "interrupted", "finished_at": time.Now()}).Error; operationErr != nil {
				return operationErr
			}
			if operationErr := transaction.Model(&storage.Step{}).Where("build_id = ? AND status = ?", build.ID, "running").Updates(map[string]any{"status": "failed", "finished_at": time.Now(), "exit_code": -1}).Error; operationErr != nil {
				return operationErr
			}
			if operationErr := transaction.Model(&storage.Step{}).Where("build_id = ? AND status = ?", build.ID, "pending").Update("status", "skipped").Error; operationErr != nil {
				return operationErr
			}
			if operationErr := event(transaction, build.ID, "failed", "interrupted"); operationErr != nil {
				return operationErr
			}
		}
		return nil
	})
}

// Start запускает фоновый планировщик очереди.
func (queue *Queue) Start() {
	go func() {
		defer close(queue.done)
		dispatchTicker := time.NewTicker(250 * time.Millisecond)
		defer dispatchTicker.Stop()
		for {
			select {
			case <-queue.stop:
				return
			case <-dispatchTicker.C:
			case <-queue.wake:
			}
			queue.dispatch()
		}
	}()
}

// dispatch занимает свободные слоты, исключая одновременный деплой одного проекта.
func (queue *Queue) dispatch() {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.stopped {
		return
	}
	for len(queue.active) < queue.Max {
		var build storage.Build
		// Deployments for a project must never overlap even when global parallelism > 1.
		operationErr := queue.DB.Preload("Project").Where("status = ? AND project_id NOT IN (?)", "pending", queue.DB.Model(&storage.Build{}).Select("project_id").Where("status IN ?", []string{"running", "cancel_requested"})).Order("CASE priority WHEN 'high' THEN 0 WHEN 'normal' THEN 1 ELSE 2 END, id ASC").First(&build).Error
		if operationErr != nil {
			return
		}
		now := time.Now()
		result := queue.DB.Model(&build).Where("status = ?", "pending").Updates(map[string]any{"status": "running", "started_at": now})
		if result.Error != nil || result.RowsAffected != 1 {
			return
		}
		event(queue.DB, build.ID, "running", "")
		slog.Info("build started", "build_id", build.ID, "project_id", build.ProjectID)
		build.Status = "running"
		build.StartedAt = &now
		ctx, cancel := context.WithTimeout(context.Background(), queue.Timeout)
		queue.active[build.ID] = cancel
		queue.wg.Add(1)
		queue.notify(build.ID)
		go queue.run(ctx, cancel, build)
	}
}

// run выполняет сборку и сохраняет итог с учётом отмены, таймаута и паники.
func (queue *Queue) run(ctx context.Context, cancel context.CancelFunc, build storage.Build) {
	defer queue.wg.Done()
	defer cancel()
	var settings *storage.UpdatePublication
	var snapshotError error
	if queue.Updates != nil {
		settings, snapshotError = queue.Updates.Snapshot(ctx, build)
	}
	err := func() (err error) {
		if snapshotError != nil {
			return snapshotError
		}
		defer func() {
			if panicValue := recover(); panicValue != nil {
				err = fmt.Errorf("runner panic: %v", panicValue)
			}
		}()
		return queue.Runner.Run(ctx, build)
	}()
	// Порядок AssetGuard → mu совпадает с постановкой задач и очисткой.
	queue.Assets.Lock()
	defer queue.Assets.Unlock()
	var bundles []storage.UpdateBundle
	publicationError := "Публикация обновлений не выполнена; проверьте состояние сборки"
	if err == nil && settings != nil {
		bundles, err = queue.Updates.Prepare(ctx, build, *settings)
		if err != nil {
			publicationError = err.Error()
		}
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	status, reason := "success", ""
	var current storage.Build
	queue.DB.First(&current, build.ID)
	if err != nil {
		status = "failed"
		reason = err.Error()
	}
	if ctx.Err() != nil {
		status = "failed"
		reason = ctx.Err().Error()
	}
	if current.Status == "cancel_requested" {
		status = "cancelled"
		reason = current.CancelReason
	}
	if current.CancelReason == "shutdown" {
		status = "failed"
		reason = "shutdown"
	}
	finish := func(transaction *gorm.DB) error {
		if status == "success" && settings != nil {
			if activationError := updates.Activate(transaction, build, *settings, bundles); activationError != nil {
				return activationError
			}
		}
		if status != "success" && settings != nil {
			if updateError := transaction.Model(&storage.UpdatePublication{}).Where("project_id = ? AND revision = ?", build.ProjectID, settings.Revision).Update("last_error", publicationError).Error; updateError != nil {
				return updateError
			}
		}
		if operationErr := interruptRelease(transaction, build.ID); operationErr != nil {
			return operationErr
		}
		if operationErr := transaction.Model(&build).Updates(map[string]any{"status": status, "cancel_reason": reason, "finished_at": time.Now()}).Error; operationErr != nil {
			return operationErr
		}
		if operationErr := transaction.Model(&storage.Step{}).Where("build_id = ? AND status = ?", build.ID, "pending").Update("status", "skipped").Error; operationErr != nil {
			return operationErr
		}
		return event(transaction, build.ID, status, reason)
	}
	if finishError := queue.DB.Transaction(finish); finishError != nil {
		status, reason = "failed", "build finalization or update activation failed"
		publicationError = "Не удалось завершить публикацию; настройки могли измениться во время сборки"
		if retryError := queue.DB.Transaction(finish); retryError != nil {
			slog.Error("build finalization failed", "build_id", build.ID)
		}
	}
	queue.DB.Model(&storage.Step{}).Where("build_id = ? AND status = ?", build.ID, "running").Updates(map[string]any{"status": "failed", "finished_at": time.Now(), "exit_code": -1})
	slog.Info("build finished", "build_id", build.ID, "status", status, "reason", reason)
	delete(queue.active, build.ID)
	queue.notify(build.ID)
}

// Shutdown останавливает планировщик и ожидает сборки, отменяя их по истечении контекста.
func (queue *Queue) Shutdown(ctx context.Context) error {
	queue.mu.Lock()
	if !queue.stopped {
		queue.stopped = true
		close(queue.stop)
	}
	queue.mu.Unlock()
	<-queue.done
	finished := make(chan struct{})
	go func() { queue.wg.Wait(); close(finished) }()
	select {
	case <-finished:
		return nil
	case <-ctx.Done():
		queue.mu.Lock()
		for id, cancel := range queue.active {
			queue.DB.Model(&storage.Build{}).Where("id = ?", id).Update("cancel_reason", "shutdown")
			cancel()
		}
		queue.mu.Unlock()
		select {
		case <-finished:
		case <-time.After(10 * time.Second):
		}
		return ctx.Err()
	}
}

// interruptRelease помечает незавершённый деплой и его активную цель после сбоя исполнителя или рестарта.
func interruptRelease(db *gorm.DB, buildID uint) error {
	var releases []storage.Release
	if err := db.Where("build_id = ? AND status = ?", buildID, "deploying").Find(&releases).Error; err != nil {
		return err
	}
	for _, release := range releases {
		for index := range release.Targets {
			if release.Targets[index].Status == "deploying" {
				release.Targets[index].Status = "interrupted"
			}
		}
		finished := time.Now()
		release.Status = "interrupted"
		release.FinishedAt = &finished
		if err := db.Model(&release).Select("Status", "Targets", "FinishedAt").Updates(&release).Error; err != nil {
			return err
		}
	}
	return nil
}
