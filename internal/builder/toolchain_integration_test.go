//go:build e2e

package builder

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"

	"github.com/moby/moby/client"
)

func TestBuildToolchainDocker(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	dockerClient, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatal(err)
	}
	defer dockerClient.Close()
	if _, err := dockerClient.Ping(ctx, client.PingOptions{}); err != nil {
		t.Fatalf("Docker is required for explicit e2e tests: %v", err)
	}
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	build := storage.Build{ProjectID: project.ID, Status: "running", Priority: "normal"}
	db.Create(&build)
	step := storage.Step{BuildID: build.ID, Name: "prepare", Status: "running"}
	db.Create(&step)
	stepLog, err := NewLog(db, t.TempDir(), step)
	if err != nil {
		t.Fatal(err)
	}
	defer stepLog.Close()
	configuration := new(config.Config)
	configuration.Builder.Image = os.Getenv("BUILDER_IMAGE")
	if configuration.Builder.Image == "" {
		configuration.Builder.Image = "gitea-builder:2026-11-26.1"
	}
	configuration.Builder.EnableCache = true
	// Готовые инструменты должны работать без доступа к registry и серверам загрузки.
	configuration.Builder.Network = "none"
	docker := &Docker{Client: dockerClient, Config: configuration, DB: db}
	imageName, err := docker.toolImage(ctx, stepLog)
	if err != nil {
		t.Fatal(err)
	}
	for _, user := range []string{"root", "12345:12345"} {
		t.Run(user, func(t *testing.T) {
			volumeName := fmt.Sprintf("builder-toolchain-test-%d", time.Now().UnixNano())
			defer docker.Client.VolumeRemove(context.Background(), volumeName, client.VolumeRemoveOptions{Force: true})
			defer docker.Client.VolumeRemove(context.Background(), volumeName+"-artifacts", client.VolumeRemoveOptions{Force: true})
			defer docker.Client.VolumeRemove(context.Background(), volumeName+"-go", client.VolumeRemoveOptions{Force: true})
			containerID, err := docker.create(ctx, imageName, volumeName, user, true, docker.goModuleEnvironment(storage.Project{GoProxy: "https://proxy.example.org,direct", GoNoProxy: "none", GoNoSumDB: "private.example.org/*"}), "")
			if err != nil {
				t.Fatal(err)
			}
			defer docker.remove(containerID)
			command := `test "$(go env GOPROXY)" = https://proxy.example.org,direct
test "$(go env GONOPROXY)" = none
test "$(go env GONOSUMDB)" = 'private.example.org/*'
test "$(go env GOVERSION)" = go1.27.4
# Рабочий том Go должен вмещать больше прежнего лимита tmpfs в 1 GiB.
dd if=/dev/zero of=/go/toolchain-large bs=1M count=1025 2>/dev/null
rm /go/toolchain-large
cat > /go/main.go <<'GO'
package main

/* #include <stdlib.h> */
import "C"
import "fmt"

func main() { fmt.Println(C.int(42)) }
GO
# CGO должен собираться даже при заполненном /tmp после frontend-сборки.
trap 'rm -f /tmp/toolchain-fill' EXIT
dd if=/dev/zero of=/tmp/toolchain-fill bs=1M count=257 2>/dev/null || true
if printf x >> /tmp/toolchain-fill 2>/dev/null; then
    echo '/tmp is not full' >&2
    exit 1
fi
CGO_ENABLED=1 go build -o /go/hello /go/main.go
test "$(/go/hello)" = 42
CGO_ENABLED=1 go install /go/main.go
test "$(main)" = 42
rm /tmp/toolchain-fill
trap - EXIT
cd /tmp
test "$(node --version)" = v24.22.1
test "$(pnpm --version)" = 12.23.0
npm --version
test "$(pnpm store path)" = /go/cache/pnpm/v11
mkdir -p /src/node-test
cd /src/node-test
printf '{"name":"toolchain-test","version":"1.0.0"}\n' > package.json
pnpm install --offline --ignore-scripts
node -e 'require("fs").writeFileSync("/artifacts/node-result", "ok")'
test "$(cat /artifacts/node-result)" = ok
# Несовместимый packageManager должен дать ошибку вместо загрузки другого pnpm.
printf '{"name":"toolchain-test","packageManager":"pnpm@10.0.0"}\n' > package.json
if pnpm install --offline --ignore-scripts > /go/pnpm-mismatch.log 2>&1; then
    echo 'pnpm version mismatch was accepted' >&2
    exit 1
fi
grep -q 'This project is configured to use 10.0.0 of pnpm' /go/pnpm-mismatch.log
test "$(go env GOTOOLCHAIN)" = local
test ! -w /usr/local
`
			var output bytes.Buffer
			if err := docker.execOutput(ctx, containerID, command, nil, &output, &output); err != nil {
				t.Fatalf("Go/CGO/Node.js/pnpm for %s: %v\n%s", user, err, output.String())
			}
			if err := docker.execOutput(ctx, containerID, "exit 7", nil, io.Discard, io.Discard); err != (ExitError{Code: 7}) {
				t.Fatalf("build exit status was lost: %v", err)
			}
		})
	}
}
