package deployer

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"gitea-builder/internal/storage"
)

func TestDestinationConflicts(t *testing.T) {
	tests := []struct {
		first, second Resource
		want          bool
	}{
		{Resource{"a", "/opt/app", false}, Resource{"a", "/opt/app", false}, true},
		{Resource{"a", "/opt", true}, Resource{"a", "/opt/app", false}, true},
		{Resource{"a", "/opt", true}, Resource{"a", "/optional/app", false}, false},
		{Resource{"a", "/opt/a", false}, Resource{"a", "/opt/b", false}, false},
		{Resource{"a", "/", true}, Resource{"a", "/any", true}, true},
		{Resource{"a", "/opt", true}, Resource{"b", "/opt/app", false}, false},
	}
	for _, test := range tests {
		if got := overlaps(test.first, test.second); got != test.want || overlaps(test.second, test.first) != got {
			t.Fatal(test, got)
		}
	}
}

func TestDestinationWaitCancellationAndRelease(t *testing.T) {
	var locks DestinationLocks
	first := []Resource{{Scope: "host", Name: "/opt", Tree: true}}
	release, err := locks.Acquire(context.Background(), first)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	waiting := make(chan error, 1)
	go func() {
		unlock, err := locks.Acquire(ctx, []Resource{{Scope: "host", Name: "/opt/app"}})
		if unlock != nil {
			unlock()
			waiting <- errors.New("overlapping destination acquired")
			return
		}
		waiting <- err
	}()
	// Независимый путь доступен, пока первый деплой удерживает ресурс и второй ожидает отмены.
	independent, err := locks.Acquire(context.Background(), []Resource{{Scope: "host", Name: "/other"}})
	if err != nil {
		t.Fatal(err)
	}
	independent()
	cancel()
	if err := <-waiting; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	release()
	release()
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	unlock, err := locks.Acquire(ctx, first)
	if err != nil {
		t.Fatal("resource leaked", err)
	}
	unlock()
}

func TestFullPlanHasNoPartialAcquisition(t *testing.T) {
	var locks DestinationLocks
	resourceA := Resource{Scope: "host", Name: "a"}
	resourceB := Resource{Scope: "host", Name: "b"}
	unlock, err := locks.Acquire(context.Background(), []Resource{resourceA, resourceB})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		release, err := locks.Acquire(ctx, []Resource{resourceB, resourceA})
		if err == nil {
			release()
		}
		done <- err
	}()
	unlock()
	if err := <-done; err != nil {
		t.Fatal("reversed order deadlocked", err)
	}
}

func TestSSHAndS3ResourceIdentity(t *testing.T) {
	project := storage.Project{DeployHost: "APP.EXAMPLE.", DeployPath: "/opt/app", DeployUser: "one", ServiceName: "app"}
	one := SSHResources([]storage.ResolvedTarget{{Project: project, Target: storage.DeployTarget{Artifact: "app"}}})
	project.DeployPort = 22
	project.DeployHost = "app.example"
	project.DeployUser = "two"
	project.ServiceName = "app.service"
	two := SSHResources([]storage.ResolvedTarget{{Project: project, Target: storage.DeployTarget{Artifact: "app"}}})
	if !reflect.DeepEqual(one, two) {
		t.Fatal("catalog entry/user alias bypassed locks", one, two)
	}
	project.Rootless = true
	three := SSHResources([]storage.ResolvedTarget{{Project: project}})
	if one[1].Scope == three[1].Scope {
		t.Fatal("user and system units conflated")
	}
	project.S3Target = &storage.DeployServer{S3Bucket: "bucket"}
	project.DeployPath = "site"
	first := S3Resources(project)[0]
	project.DeployPath = "site/assets"
	second := S3Resources(project)[0]
	if !overlaps(first, second) {
		t.Fatal("nested S3 prefixes not locked")
	}
	project.DeployPath = "other"
	if overlaps(first, S3Resources(project)[0]) {
		t.Fatal("independent S3 prefix blocked")
	}
	project.DeployPath = ""
	if !overlaps(first, S3Resources(project)[0]) {
		t.Fatal("bucket root does not lock all uploads")
	}
}

func TestHeldDestinationCannotBeAcquiredBeforeTimeout(t *testing.T) {
	var locks DestinationLocks
	resources := []Resource{{Scope: "same-host", Name: "/app", Tree: true}}
	release, err := locks.Acquire(context.Background(), resources)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	unlock, err := locks.Acquire(ctx, []Resource{{Scope: "same-host", Name: "/app/bin", Tree: true}})
	if unlock != nil {
		unlock()
		t.Fatal("overlapping deployment ran in parallel")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestEveryHAProxyDestinationIsLocked(t *testing.T) {
	target := multipleProxyTarget(false)
	for index := range target.Proxies {
		target.Proxies[index].Target.Socket = "/run/haproxy/admin.sock"
	}
	var locks DestinationLocks
	unlock, err := locks.Acquire(context.Background(), SSHResources([]storage.ResolvedTarget{target}))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	for _, proxy := range target.Proxies {
		other := storage.ResolvedTarget{Project: storage.Project{DeployHost: "other-app", DeployPath: "/opt/other", ServiceName: "other"}, Proxies: []storage.ResolvedHAProxy{proxy}}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		release, err := locks.Acquire(ctx, SSHResources([]storage.ResolvedTarget{other}))
		cancel()
		if release != nil {
			release()
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("proxy destination not protected", proxy, err)
		}
	}
}
