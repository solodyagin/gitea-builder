package queue

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

type runFunc func(context.Context, storage.Build) error

func (f runFunc) Run(c context.Context, b storage.Build) error { return f(c, b) }
func setup(t *testing.T) (*Queue, storage.Project) {
	db := testutil.DB(t)
	p := testutil.Project(t, db)
	q := New(db, runFunc(func(context.Context, storage.Build) error { return nil }), 2, time.Second, "replace")
	return q, p
}

func build(p storage.Project, sha string) storage.Build {
	return storage.Build{ProjectID: p.ID, CommitSHA: sha, Ref: "main", TriggeredBy: "test"}
}

func waitStatus(t *testing.T, q *Queue, id uint, status string) {
	t.Helper()
	until := time.Now().Add(4 * time.Second)
	for time.Now().Before(until) {
		var b storage.Build
		if q.DB.First(&b, id).Error == nil && b.Status == status {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	var b storage.Build
	q.DB.First(&b, id)
	t.Fatalf("status %q, want %q", b.Status, status)
}

func TestDedupAndReplacement(t *testing.T) {
	q, p := setup(t)
	a, dup, e := q.Enqueue(build(p, "a"), false)
	if e != nil || dup {
		t.Fatal(e)
	}
	b, dup, e := q.Enqueue(build(p, "a"), false)
	if e != nil || !dup || a.ID != b.ID {
		t.Fatal("not deduplicated", e)
	}
	b, _, e = q.Enqueue(build(p, "b"), false)
	if e != nil || a.ID == b.ID {
		t.Fatal(e)
	}
	waitStatus(t, q, a.ID, "cancelled")
	if e = q.Cancel(b.ID, "test"); e != nil {
		t.Fatal(e)
	}
	waitStatus(t, q, b.ID, "cancelled")
	if q.Cancel(b.ID, "again") == nil {
		t.Fatal("expected conflict")
	}
	if q.Cancel(999, "test") == nil {
		t.Fatal("expected missing")
	}
	if _, _, e = q.Enqueue(storage.Build{ProjectID: 999}, false); e == nil {
		t.Fatal("expected missing project")
	}
	bad := build(p, "x")
	bad.Priority = "invalid"
	if _, _, e = q.Enqueue(bad, false); e == nil {
		t.Fatal("expected validation")
	}
}

func TestStrategies(t *testing.T) {
	for _, strategy := range []string{"skip", "parallel"} {
		t.Run(strategy, func(t *testing.T) {
			q, p := setup(t)
			q.Strategy = strategy
			a, _, _ := q.Enqueue(build(p, "a"), false)
			b, dup, e := q.Enqueue(build(p, "b"), false)
			if e != nil {
				t.Fatal(e)
			}
			if strategy == "skip" && (!dup || a.ID != b.ID) {
				t.Fatal("skip failed")
			}
			if strategy == "parallel" && (dup || a.ID == b.ID) {
				t.Fatal("parallel failed")
			}
		})
	}
}

func TestConcurrentDedup(t *testing.T) {
	q, p := setup(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, e := q.Enqueue(build(p, "same"), false); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	var n int64
	q.DB.Model(&storage.Build{}).Count(&n)
	if n != 1 {
		t.Fatal(n)
	}
}

func TestWorkersCancelAndRetry(t *testing.T) {
	q, p := setup(t)
	started := make(chan uint, 10)
	q.Runner = runFunc(func(ctx context.Context, b storage.Build) error { started <- b.ID; <-ctx.Done(); return ctx.Err() })
	q.Start()
	a, _, _ := q.Enqueue(build(p, "a"), false)
	<-started
	b, _, _ := q.Enqueue(build(p, "b"), false)
	time.Sleep(50 * time.Millisecond)
	waitStatus(t, q, a.ID, "running")
	waitStatus(t, q, b.ID, "pending")
	if e := q.Cancel(a.ID, "test"); e != nil {
		t.Fatal(e)
	}
	waitStatus(t, q, a.ID, "cancelled")
	<-started
	if e := q.Cancel(b.ID, "test"); e != nil {
		t.Fatal(e)
	}
	waitStatus(t, q, b.ID, "cancelled")
	r, dup, e := q.Enqueue(build(p, "a"), true)
	if e != nil || dup || r.ID == a.ID {
		t.Fatal("retry failed", e)
	}
	q.Cancel(r.ID, "test")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	q.Shutdown(ctx)
	if _, _, e = q.Enqueue(build(p, "c"), false); e == nil {
		t.Fatal("enqueue during shutdown")
	}
}

func TestPriorityAndFailure(t *testing.T) {
	q, p := setup(t)
	q.Strategy = "parallel"
	q.Max = 1
	var order []string
	var mu sync.Mutex
	q.Runner = runFunc(func(ctx context.Context, b storage.Build) error {
		mu.Lock()
		order = append(order, b.CommitSHA)
		mu.Unlock()
		if b.CommitSHA == "high" {
			panic("test panic")
		}
		return errors.New("failure")
	})
	low := build(p, "low")
	low.Priority = "low"
	high := build(p, "high")
	high.Priority = "high"
	l, _, _ := q.Enqueue(low, false)
	h, _, _ := q.Enqueue(high, false)
	q.Start()
	waitStatus(t, q, h.ID, "failed")
	waitStatus(t, q, l.ID, "failed")
	q.Shutdown(context.Background())
	mu.Lock()
	defer mu.Unlock()
	if order[0] != "high" {
		t.Fatal(order)
	}
}

func TestRecoveryAndShutdown(t *testing.T) {
	q, p := setup(t)
	b, _, _ := q.Enqueue(build(p, "a"), false)
	q.DB.Model(&b).Update("status", "running")
	q.DB.Model(&storage.Step{}).Where("build_id = ?", b.ID).Update("status", "running")
	if e := q.Recover(); e != nil {
		t.Fatal(e)
	}
	waitStatus(t, q, b.ID, "failed")
	started := make(chan struct{})
	q.Runner = runFunc(func(ctx context.Context, b storage.Build) error { close(started); <-ctx.Done(); return ctx.Err() })
	q.Start()
	r, _, _ := q.Enqueue(build(p, "b"), false)
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if q.Shutdown(ctx) == nil {
		t.Fatal("expected shutdown timeout")
	}
	waitStatus(t, q, r.ID, "failed")
	var got storage.Build
	q.DB.First(&got, r.ID)
	if got.CancelReason != "shutdown" {
		t.Fatal(got.CancelReason)
	}
}

func TestSuccessfulRunAndTimeout(t *testing.T) {
	q, p := setup(t)
	q.Start()
	b, _, _ := q.Enqueue(build(p, "ok"), false)
	waitStatus(t, q, b.ID, "success")
	q.Shutdown(context.Background())
	q = New(q.DB, runFunc(func(ctx context.Context, b storage.Build) error { <-ctx.Done(); return ctx.Err() }), 1, 10*time.Millisecond, "replace")
	q.Start()
	b, _, _ = q.Enqueue(build(p, "timeout"), false)
	waitStatus(t, q, b.ID, "failed")
	q.Shutdown(context.Background())
}
