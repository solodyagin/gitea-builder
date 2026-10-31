//go:build e2e

package builder

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/client"

	"gitea-builder/internal/buildcache"
	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

func TestPersistentDependencyCacheDocker(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	dockerClient, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatal(err)
	}
	defer dockerClient.Close()
	if _, err := dockerClient.Ping(ctx, client.PingOptions{}); err != nil {
		t.Fatal(err)
	}
	db := testutil.DB(t)
	configuration := new(config.Config)
	configuration.Builder.Image = os.Getenv("BUILDER_IMAGE")
	if configuration.Builder.Image == "" {
		configuration.Builder.Image = "gitea-builder:2026-10-30.1"
	}
	image, err := dockerClient.ImageInspect(ctx, configuration.Builder.Image)
	if err != nil {
		t.Fatal(err)
	}
	docker := &Docker{Client: dockerClient, Config: configuration, DB: db}
	manager := buildcache.New(db, dockerClient, config.BuildCache{})
	registry, requests := dependencyRegistry(t)
	defer registry.Close()
	for index, user := range []string{"root", "12345:12345"} {
		t.Run(user, func(t *testing.T) {
			project := storage.Project{Name: fmt.Sprintf("cache-%d", index)}
			if err := db.Create(&project).Error; err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := manager.Clear(context.Background(), project.ID); err != nil {
					t.Error(err)
				}
			}()
			for run := 0; run < 2; run++ {
				func() {
					volumeName := fmt.Sprintf("builder-cache-test-%d", time.Now().UnixNano())
					defer func() {
						for _, suffix := range []string{"", "-artifacts", "-go"} {
							dockerClient.VolumeRemove(context.Background(), volumeName+suffix, client.VolumeRemoveOptions{Force: true})
						}
					}()
					cacheVolume, release, err := manager.Acquire(ctx, project.ID, func(ctx context.Context, name string) error { return docker.initializeCache(ctx, image.ID, name) })
					if err != nil {
						t.Fatal(err)
					}
					defer release()
					// Локальный registry доступен первому контейнеру через host network; второй полностью без сети.
					configuration.Builder.Network = "host"
					offline := ""
					if run == 1 {
						configuration.Builder.Network = "none"
						offline = "--offline"
					}
					containerID, err := docker.create(ctx, image.ID, volumeName, user, true, nil, cacheVolume)
					if err != nil {
						t.Fatal(err)
					}
					defer docker.remove(containerID)
					command := fmt.Sprintf(`set -eu
mkdir -p /src/go-app /src/npm-app /src/pnpm-app
printf 'module example.org/app\n\ngo 1.27\n\nrequire example.org/cached v1.0.0\n' > /src/go-app/go.mod
printf 'package main\nimport "example.org/cached"\nfunc main(){if cached.Value()!=42{panic("bad")}}\n' > /src/go-app/main.go
cd /src/go-app
GOPROXY=%s/go GOSUMDB=off go build -mod=mod -o /go/app .
/go/app
printf '{"name":"cache-app","version":"1.0.0","dependencies":{"cached-dependency":"1.0.0"}}\n' > /src/npm-app/package.json
cp /src/npm-app/package.json /src/pnpm-app/package.json
cd /src/npm-app
npm install %s --ignore-scripts --no-audit --no-fund --registry=%s/npm
node -e 'if(require("cached-dependency")!==42)process.exit(1)'
cd /src/pnpm-app
pnpm install %s --ignore-scripts --registry=%s/npm
node -e 'if(require("cached-dependency")!==42)process.exit(1)'
`, registry.URL, offline, registry.URL, offline, registry.URL)
					var output bytes.Buffer
					before := requests.Load()
					started := time.Now()
					if err := docker.execOutput(ctx, containerID, command, nil, &output, &output); err != nil {
						t.Fatalf("run %d: %v\n%s", run, err, output.String())
					}
					t.Logf("run %d (offline=%v): %s", run, run == 1, time.Since(started).Round(time.Millisecond))
					if run == 0 && requests.Load() == before {
						t.Fatal("cold build did not download fixtures")
					}
					if run == 1 && requests.Load() != before {
						t.Fatal("warm build accessed registry")
					}
				}()
			}
		})
	}
}

func dependencyRegistry(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var module bytes.Buffer
	archive := zip.NewWriter(&module)
	for name, content := range map[string]string{"go.mod": "module example.org/cached\n\ngo 1.27\n", "cached.go": "package cached\nfunc Value() int { return 42 }\n"} {
		entry, err := archive.Create("example.org/cached@v1.0.0/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	var packed bytes.Buffer
	compressor := gzip.NewWriter(&packed)
	tarball := tar.NewWriter(compressor)
	for name, content := range map[string]string{"package/package.json": `{"name":"cached-dependency","version":"1.0.0","main":"index.js"}`, "package/index.js": "module.exports = 42;\n"} {
		if err := tarball.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tarball, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarball.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressor.Close(); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int64
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		switch {
		case strings.HasSuffix(request.URL.Path, ".zip"):
			response.Write(module.Bytes())
		case strings.HasSuffix(request.URL.Path, ".mod"):
			io.WriteString(response, "module example.org/cached\n\ngo 1.27\n")
		case strings.HasSuffix(request.URL.Path, ".info"):
			io.WriteString(response, `{"Version":"v1.0.0","Time":"2026-01-01T00:00:00Z"}`)
		case strings.HasSuffix(request.URL.Path, "/list"):
			io.WriteString(response, "v1.0.0\n")
		case strings.HasSuffix(request.URL.Path, ".tgz"):
			response.Write(packed.Bytes())
		case request.URL.Path == "/npm/cached-dependency":
			response.Header().Set("Content-Type", "application/json")
			json.NewEncoder(response).Encode(map[string]any{"name": "cached-dependency", "dist-tags": map[string]string{"latest": "1.0.0"}, "versions": map[string]any{"1.0.0": map[string]any{"name": "cached-dependency", "version": "1.0.0", "dist": map[string]string{"tarball": server.URL + "/npm/cached-dependency/-/cached-dependency-1.0.0.tgz", "shasum": fmt.Sprintf("%x", sha1.Sum(packed.Bytes()))}}}})
		default:
			http.NotFound(response, request)
		}
	}))
	return server, &requests
}
