package deployer

import (
	"context"
	"net"
	"path"
	"strconv"
	"strings"
	"sync"

	"gitea-builder/internal/storage"
)

type Resource struct {
	Scope string
	Name  string
	Tree  bool
}

type lockRequest struct{ resources []Resource }

// DestinationLocks координирует все назначения одного экземпляра Builder без частичного захвата ресурсов.
type DestinationLocks struct {
	mu      sync.Mutex
	active  map[*lockRequest]bool
	waiting []*lockRequest
	changed chan struct{}
}

// overlaps проверяет одинаковые ресурсы и пересечения каталогов/префиксов по границам сегментов.
func overlaps(first, second Resource) bool {
	if first.Scope != second.Scope {
		return false
	}
	if first.Name == second.Name {
		return true
	}
	return (first.Tree && strings.HasPrefix(second.Name, strings.TrimSuffix(first.Name, "/")+"/")) || (second.Tree && strings.HasPrefix(first.Name, strings.TrimSuffix(second.Name, "/")+"/"))
}

// conflicts проверяет пересечение двух полных планов, не захватывая их по частям.
func conflicts(first, second *lockRequest) bool {
	for _, resource := range first.resources {
		for _, other := range second.resources {
			if overlaps(resource, other) {
				return true
			}
		}
	}
	return false
}

// signal будит ожидающих после освобождения ресурса или отмены более ранней заявки; вызывается под mu.
func (locks *DestinationLocks) signal() {
	close(locks.changed)
	locks.changed = make(chan struct{})
}

// removeWaiter удаляет завершённую заявку; вызывается под mu.
func (locks *DestinationLocks) removeWaiter(request *lockRequest) {
	for index, waiter := range locks.waiting {
		if waiter == request {
			locks.waiting = append(locks.waiting[:index], locks.waiting[index+1:]...)
			return
		}
	}
}

// Acquire атомарно занимает весь план до вызова release; отмена ожидания не затрагивает чужой деплой.
// Более ранние пересекающиеся заявки имеют приоритет, независимые планы не блокируют друг друга.
func (locks *DestinationLocks) Acquire(ctx context.Context, resources []Resource) (func(), error) {
	request := &lockRequest{resources: resources}
	locks.mu.Lock()
	if locks.changed == nil {
		locks.changed = make(chan struct{})
		locks.active = make(map[*lockRequest]bool)
	}
	locks.waiting = append(locks.waiting, request)
	for {
		if err := ctx.Err(); err != nil {
			locks.removeWaiter(request)
			locks.signal()
			locks.mu.Unlock()
			return nil, err
		}
		available := true
		for active := range locks.active {
			if conflicts(request, active) {
				available = false
				break
			}
		}
		if available {
			for _, waiter := range locks.waiting {
				if waiter == request {
					break
				}
				if conflicts(request, waiter) {
					available = false
					break
				}
			}
		}
		if available {
			locks.removeWaiter(request)
			locks.active[request] = true
			locks.mu.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() { locks.mu.Lock(); defer locks.mu.Unlock(); delete(locks.active, request); locks.signal() })
			}, nil
		}
		changed := locks.changed
		locks.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-changed:
		}
		locks.mu.Lock()
	}
}

// SSHScope объединяет одинаковые адреса разных записей каталога, игнорируя SSH-пользователя.
// Разные DNS-алиасы и разные порты одного физического хоста требуют единого адреса в настройках.
func SSHScope(project storage.Project) string {
	host := strings.ToLower(strings.TrimSuffix(strings.Trim(project.DeployHost, "[]"), "."))
	if address := net.ParseIP(host); address != nil {
		host = address.String()
	}
	port := project.DeployPort
	if port == 0 {
		port = 22
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// SSHResources возвращает блокировки файлов, systemd и HAProxy для полного плана релиза.
func SSHResources(targets []storage.ResolvedTarget) []Resource {
	var resources []Resource
	for _, target := range targets {
		scope := SSHScope(target.Project)
		resources = append(resources, Resource{Scope: "ssh-path:" + scope, Name: path.Clean(target.Project.DeployPath), Tree: true})
		service := target.Project.ServiceName
		if !strings.Contains(service, ".") {
			service += ".service"
		}
		namespace := "system"
		if target.Project.Rootless {
			namespace = "user:" + target.Project.DeployUser
		}
		resources = append(resources, Resource{Scope: "ssh-service:" + scope + ":" + namespace, Name: service})
		for _, resolved := range target.HAProxies() {
			proxy := resolved.Target
			resources = append(resources, Resource{Scope: "haproxy:" + SSHScope(resolved.Project) + ":" + path.Clean(proxy.Socket), Name: proxy.Backend + "/" + proxy.Server})
		}
	}
	return resources
}

// S3Resources исключает одновременную запись в пересекающиеся префиксы одного bucket/endpoint.
func S3Resources(project storage.Project) []Resource {
	endpoint := strings.ToLower(strings.TrimRight(project.S3Target.S3Endpoint, "/"))
	if endpoint == "" {
		endpoint = "aws"
	}
	prefix := strings.Trim(project.DeployPath, "/")
	return []Resource{{Scope: "s3:" + endpoint + ":" + project.S3Target.S3Bucket, Name: path.Clean("/" + prefix), Tree: true}}
}
