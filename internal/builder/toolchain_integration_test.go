//go:build e2e

package builder

import (
	"bytes"
	"context"
	"fmt"
	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
	"io"
	"testing"
	"time"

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
	configuration.Builder.Image = "ubuntu:22.04"
	configuration.Builder.EnableCache = true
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
			containerID, err := docker.create(ctx, imageName, volumeName, user, true)
			if err != nil {
				t.Fatal(err)
			}
			defer docker.remove(containerID)
			command := nodeBuildCommand(`test "$(go env GOVERSION)" = go1.27.3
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
command -v nvm
cd /tmp
printf '22.22.0\n' > .nvmrc
nvm install
test "$(node --version)" = v22.22.0
npm install -g pnpm@11.25.0
test "$(pnpm --version)" = 11.25.0
nvm exec 22.22.0 node --version
test ! -w /usr/local
`)
			var output bytes.Buffer
			if err := docker.execOutput(ctx, containerID, command, nil, &output, &output); err != nil {
				t.Fatalf("Go/CGO/Node.js/pnpm for %s: %v\n%s", user, err, output.String())
			}
			if err := docker.execOutput(ctx, containerID, nodeBuildCommand("exit 7"), nil, io.Discard, io.Discard); err != (ExitError{Code: 7}) {
				t.Fatalf("build exit status was lost: %v", err)
			}
		})
	}
}
