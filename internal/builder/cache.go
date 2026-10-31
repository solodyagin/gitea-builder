package builder

import (
	"context"
	"io"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
)

// initializeCache готовит права кэша без исходников, сети и секретов проекта.
func (docker *Docker) initializeCache(ctx context.Context, imageName, volumeName string) error {
	response, err := docker.Client.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config:     &container.Config{Image: imageName, User: "root", Entrypoint: []string{"/bin/sh", "-c"}, Cmd: []string{"exec sleep infinity"}, Labels: map[string]string{"gitea-builder": "true"}},
		HostConfig: &container.HostConfig{ReadonlyRootfs: true, NetworkMode: "none", CapDrop: []string{"ALL"}, SecurityOpt: []string{"no-new-privileges:true"}, Resources: container.Resources{Memory: 64 * 1024 * 1024, PidsLimit: ptr(int64(64)), NanoCPUs: 1e9}, Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: volumeName, Target: "/cache"}}},
	})
	if err != nil {
		return err
	}
	defer docker.remove(response.ID)
	if _, err := docker.Client.ContainerStart(ctx, response.ID, client.ContainerStartOptions{}); err != nil {
		return err
	}
	// Открываем корень тома для произвольного UID без обхода содержимого кэша.
	return docker.execOutput(ctx, response.ID, "chmod 1777 /cache", nil, io.Discard, io.Discard)
}
