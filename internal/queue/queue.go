package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"gorm.io/gorm"

	"gitea-builder/internal/storage"
)

type Runner interface {
	Run(context.Context, storage.Build) error
}
type Queue struct {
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

func New(db *gorm.DB, r Runner, max int, timeout time.Duration, strategy string) *Queue {
	return &Queue{DB: db, Runner: r, Max: max, Timeout: timeout, Strategy: strategy, active: map[uint]context.CancelFunc{}, wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
}

func (q *Queue) notify(id uint) {
	if q.OnChange != nil {
		q.OnChange(id)
	}
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func event(tx *gorm.DB, id uint, kind, reason string) error {
	return tx.Create(&storage.BuildEvent{BuildID: id, EventType: kind, Payload: fmt.Sprintf("%q", reason)}).Error
}

// Enqueue serializes deduplication and claiming with cancellation. Run one scheduler per database.
func (q *Queue) Enqueue(b storage.Build, retry bool) (storage.Build, bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopped {
		return b, false, errors.New("server is shutting down")
	}
	if b.Priority == "" {
		b.Priority = "normal"
	}
	if b.Priority != "low" && b.Priority != "normal" && b.Priority != "high" {
		return b, false, errors.New("invalid priority")
	}
	duplicate := false
	err := q.DB.Transaction(func(tx *gorm.DB) error {
		var p storage.Project
		if e := tx.First(&p, b.ProjectID).Error; e != nil {
			return e
		}
		if b.Ref == "" {
			b.Ref = p.TargetBranch
		}
		var old storage.Build
		check := tx.Where("project_id = ? AND commit_sha = ? AND ref = ?", b.ProjectID, b.CommitSHA, b.Ref)
		if retry {
			check = check.Where("status IN ?", []string{"pending", "running", "cancel_requested"})
		}
		e := check.Order("id DESC").First(&old).Error
		if e == nil {
			b = old
			duplicate = true
			return nil
		}
		if !errors.Is(e, gorm.ErrRecordNotFound) {
			return e
		}
		if q.Strategy == "skip" {
			e = tx.Where("project_id = ? AND ref = ? AND status = ?", b.ProjectID, b.Ref, "pending").First(&old).Error
			if e == nil {
				b = old
				duplicate = true
				return nil
			}
			if !errors.Is(e, gorm.ErrRecordNotFound) {
				return e
			}
		}
		if q.Strategy == "replace" {
			var pending []storage.Build
			if e := tx.Where("project_id = ? AND ref = ? AND status = ?", b.ProjectID, b.Ref, "pending").Find(&pending).Error; e != nil {
				return e
			}
			for _, v := range pending {
				if e := tx.Model(&v).Updates(map[string]any{"status": "cancelled", "finished_at": time.Now(), "cancel_reason": "superseded"}).Error; e != nil {
					return e
				}
				if e := tx.Model(&storage.Step{}).Where("build_id = ?", v.ID).Update("status", "skipped").Error; e != nil {
					return e
				}
				if e := event(tx, v.ID, "cancelled", "superseded"); e != nil {
					return e
				}
			}
		}
		b.ID = 0
		b.Project = storage.Project{}
		b.Steps = nil
		b.Status = "pending"
		b.QueuedAt = time.Now()
		b.StartedAt = nil
		b.FinishedAt = nil
		b.CancelReason = ""
		if e := tx.Omit("Project", "Steps").Create(&b).Error; e != nil {
			return e
		}
		for i, name := range storage.StepNames {
			if e := tx.Create(&storage.Step{BuildID: b.ID, Name: name, Position: i, Status: "pending"}).Error; e != nil {
				return e
			}
		}
		return event(tx, b.ID, "queued", b.TriggeredBy)
	})
	if err == nil {
		q.notify(b.ID)
	}
	return b, duplicate, err
}

var ErrCancelDenied = errors.New("cancellation not permitted for current build status")

func (q *Queue) Cancel(id uint, reason string) error {
	return q.CancelWithPolicy(id, reason, true, true)
}

// Check status under the scheduler lock so a pending-only user cannot stop a newly running build.
func (q *Queue) CancelWithPolicy(id uint, reason string, pending, running bool) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	err := q.DB.Transaction(func(tx *gorm.DB) error {
		var b storage.Build
		if e := tx.First(&b, id).Error; e != nil {
			return e
		}
		if (b.Status == "pending" && !pending) || ((b.Status == "running" || b.Status == "cancel_requested") && !running) {
			return ErrCancelDenied
		}
		previousStatus := b.Status
		switch b.Status {
		case "pending":
			if e := tx.Model(&b).Updates(map[string]any{"status": "cancelled", "finished_at": time.Now(), "cancel_reason": reason}).Error; e != nil {
				return e
			}
			if e := tx.Model(&storage.Step{}).Where("build_id = ?", id).Update("status", "skipped").Error; e != nil {
				return e
			}
		case "running":
			if e := tx.Model(&b).Updates(map[string]any{"status": "cancel_requested", "cancel_reason": reason}).Error; e != nil {
				return e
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
		return event(tx, id, kind, reason)
	})
	if err == nil {
		if cancel := q.active[id]; cancel != nil {
			cancel()
		}
		q.notify(id)
	}
	return err
}

func (q *Queue) Recover() error {
	return q.DB.Transaction(func(tx *gorm.DB) error {
		var builds []storage.Build
		if e := tx.Where("status IN ?", []string{"running", "cancel_requested"}).Find(&builds).Error; e != nil {
			return e
		}
		for _, b := range builds {
			if e := tx.Model(&b).Updates(map[string]any{"status": "failed", "cancel_reason": "interrupted", "finished_at": time.Now()}).Error; e != nil {
				return e
			}
			if e := tx.Model(&storage.Step{}).Where("build_id = ? AND status = ?", b.ID, "running").Updates(map[string]any{"status": "failed", "finished_at": time.Now(), "exit_code": -1}).Error; e != nil {
				return e
			}
			if e := tx.Model(&storage.Step{}).Where("build_id = ? AND status = ?", b.ID, "pending").Update("status", "skipped").Error; e != nil {
				return e
			}
			if e := event(tx, b.ID, "failed", "interrupted"); e != nil {
				return e
			}
		}
		return nil
	})
}

func (q *Queue) Start() {
	go func() {
		defer close(q.done)
		t := time.NewTicker(250 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-q.stop:
				return
			case <-t.C:
			case <-q.wake:
			}
			q.dispatch()
		}
	}()
}

func (q *Queue) dispatch() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopped {
		return
	}
	for len(q.active) < q.Max {
		var b storage.Build
		// Deployments for a project must never overlap even when global parallelism > 1.
		e := q.DB.Preload("Project").Where("status = ? AND project_id NOT IN (?)", "pending", q.DB.Model(&storage.Build{}).Select("project_id").Where("status IN ?", []string{"running", "cancel_requested"})).Order("CASE priority WHEN 'high' THEN 0 WHEN 'normal' THEN 1 ELSE 2 END, id ASC").First(&b).Error
		if e != nil {
			return
		}
		now := time.Now()
		r := q.DB.Model(&b).Where("status = ?", "pending").Updates(map[string]any{"status": "running", "started_at": now})
		if r.Error != nil || r.RowsAffected != 1 {
			return
		}
		event(q.DB, b.ID, "running", "")
		slog.Info("build started", "build_id", b.ID, "project_id", b.ProjectID)
		b.Status = "running"
		b.StartedAt = &now
		ctx, cancel := context.WithTimeout(context.Background(), q.Timeout)
		q.active[b.ID] = cancel
		q.wg.Add(1)
		q.notify(b.ID)
		go q.run(ctx, cancel, b)
	}
}

func (q *Queue) run(ctx context.Context, cancel context.CancelFunc, b storage.Build) {
	defer q.wg.Done()
	defer cancel()
	err := func() (err error) {
		defer func() {
			if v := recover(); v != nil {
				err = fmt.Errorf("runner panic: %v", v)
			}
		}()
		return q.Runner.Run(ctx, b)
	}()
	q.mu.Lock()
	defer q.mu.Unlock()
	status, reason := "success", ""
	var current storage.Build
	q.DB.First(&current, b.ID)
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
	q.DB.Transaction(func(tx *gorm.DB) error {
		if e := tx.Model(&b).Updates(map[string]any{"status": status, "cancel_reason": reason, "finished_at": time.Now()}).Error; e != nil {
			return e
		}
		if e := tx.Model(&storage.Step{}).Where("build_id = ? AND status = ?", b.ID, "pending").Update("status", "skipped").Error; e != nil {
			return e
		}
		return event(tx, b.ID, status, reason)
	})
	q.DB.Model(&storage.Step{}).Where("build_id = ? AND status = ?", b.ID, "running").Updates(map[string]any{"status": "failed", "finished_at": time.Now(), "exit_code": -1})
	slog.Info("build finished", "build_id", b.ID, "status", status, "reason", reason)
	delete(q.active, b.ID)
	q.notify(b.ID)
}

func (q *Queue) Shutdown(ctx context.Context) error {
	q.mu.Lock()
	if !q.stopped {
		q.stopped = true
		close(q.stop)
	}
	q.mu.Unlock()
	<-q.done
	finished := make(chan struct{})
	go func() { q.wg.Wait(); close(finished) }()
	select {
	case <-finished:
		return nil
	case <-ctx.Done():
		q.mu.Lock()
		for id, cancel := range q.active {
			q.DB.Model(&storage.Build{}).Where("id = ?", id).Update("cancel_reason", "shutdown")
			cancel()
		}
		q.mu.Unlock()
		select {
		case <-finished:
		case <-time.After(10 * time.Second):
		}
		return ctx.Err()
	}
}
