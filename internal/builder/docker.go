package builder

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
	"gorm.io/gorm"

	"gitea-builder/internal/config"
	"gitea-builder/internal/deployer"
	"gitea-builder/internal/storage"
)

func itoa(v uint) string { return strconv.FormatUint(uint64(v), 10) }

type ExitError struct{ Code int }

func (e ExitError) Error() string { return fmt.Sprintf("command exited with code %d", e.Code) }

type Docker struct {
	Client   *client.Client
	Config   *config.Config
	DB       *gorm.DB
	Deployer *deployer.Client
	Changed  func(uint)
	imageMu  sync.Mutex
}

func New(db *gorm.DB, c *config.Config) (*Docker, error) {
	cl, e := client.New(client.WithHost(c.Builder.DockerHost))
	if e != nil {
		return nil, e
	}
	return &Docker{Client: cl, Config: c, DB: db, Deployer: &deployer.Client{Config: c}}, nil
}

func (d *Docker) Ping(ctx context.Context) error {
	_, e := d.Client.Ping(ctx, client.PingOptions{})
	return e
}

func (d *Docker) pull(ctx context.Context, name string, l *Log) error {
	return deployer.Retry(ctx, 3, time.Second, func() error {
		r, e := d.Client.ImagePull(ctx, name, client.ImagePullOptions{})
		if e != nil {
			return e
		}
		defer r.Close()
		return dockerMessages(r, l)
	})
}

func dockerMessages(r io.Reader, l *Log) error {
	dec := json.NewDecoder(r)
	for {
		var m struct{ Stream, Status, Error string }
		if e := dec.Decode(&m); e != nil {
			if e == io.EOF {
				return nil
			}
			return e
		}
		if m.Error != "" {
			return errors.New(m.Error)
		}
		if m.Stream != "" {
			l.Line("stdout", strings.TrimSuffix(m.Stream, "\n"))
		}
		if m.Status != "" {
			l.Line("stdout", m.Status)
		}
	}
}

func (d *Docker) toolImage(ctx context.Context, l *Log) (string, error) {
	d.imageMu.Lock()
	defer d.imageMu.Unlock()
	dockerfile := "FROM " + d.Config.Builder.Image + "\nRUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends git make gcc build-essential ca-certificates && rm -rf /var/lib/apt/lists/*\n"
	sum := sha256.Sum256([]byte(dockerfile))
	tag := fmt.Sprintf("gitea-builder-tools:%x", sum[:8])
	if d.Config.Builder.EnableCache {
		if _, e := d.Client.ImageInspect(ctx, tag); e == nil {
			return tag, nil
		}
	}
	if e := d.pull(ctx, d.Config.Builder.Image, l); e != nil {
		return "", e
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	tw.WriteHeader(&tar.Header{Name: "Dockerfile", Mode: 0o600, Size: int64(len(dockerfile))})
	tw.Write([]byte(dockerfile))
	tw.Close()
	r, e := d.Client.ImageBuild(ctx, &buf, client.ImageBuildOptions{Tags: []string{tag}, Dockerfile: "Dockerfile", Remove: true, NoCache: !d.Config.Builder.EnableCache})
	if e != nil {
		return "", e
	}
	defer r.Body.Close()
	return tag, dockerMessages(r.Body, l)
}

func hardening(vol, user string) *container.HostConfig {
	return &container.HostConfig{ReadonlyRootfs: true, CapDrop: []string{"ALL"}, SecurityOpt: []string{"no-new-privileges:true"}, Resources: container.Resources{Memory: 2 * 1024 * 1024 * 1024, NanoCPUs: 2e9, PidsLimit: ptr(int64(256))}, Tmpfs: map[string]string{"/tmp": "rw,nosuid,nodev,size=256m"}, Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: vol, Target: "/src"}, {Type: mount.TypeVolume, Source: vol + "-artifacts", Target: "/artifacts"}}}
}

func ptr[T any](v T) *T { return &v }

func (d *Docker) create(ctx context.Context, img, vol, user string) (string, error) {
	hc := hardening(vol, user)
	info, err := d.Client.Info(ctx, client.InfoOptions{})
	if err != nil {
		return "", fmt.Errorf("Docker resources: %w", err)
	}
	if info.Info.NCPU > 0 && info.Info.NCPU < 2 {
		hc.NanoCPUs = int64(info.Info.NCPU) * 1e9
	}
	if d.Config.Builder.Network != "" {
		hc.NetworkMode = container.NetworkMode(d.Config.Builder.Network)
	}
	r, e := d.Client.ContainerCreate(ctx, client.ContainerCreateOptions{Config: &container.Config{Image: img, User: user, WorkingDir: "/src", Entrypoint: []string{"/bin/sh", "-c"}, Cmd: []string{"exec sleep infinity"}, Env: []string{"HOME=/tmp", "GIT_TERMINAL_PROMPT=0"}, Labels: map[string]string{"gitea-builder": "true"}}, HostConfig: hc})
	if e != nil {
		return "", e
	}
	if _, e = d.Client.ContainerStart(ctx, r.ID, client.ContainerStartOptions{}); e != nil {
		d.remove(r.ID)
		return "", e
	}
	return r.ID, nil
}

func (d *Docker) remove(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d.Client.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
}

func (d *Docker) exec(ctx context.Context, id, command string, l *Log) error {
	r, e := d.Client.ExecCreate(ctx, id, client.ExecCreateOptions{Cmd: []string{"/bin/sh", "-ec", command}, AttachStdout: true, AttachStderr: true})
	if e != nil {
		return e
	}
	conn, e := d.Client.ExecAttach(ctx, r.ID, client.ExecAttachOptions{})
	if e != nil {
		return e
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close(); d.remove(id) })
	defer stop()
	out, errout := l.Writer("stdout"), l.Writer("stderr")
	defer out.Close()
	defer errout.Close()
	if _, e = stdcopy.StdCopy(out, errout, conn.Reader); e != nil {
		return e
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	state, e := d.Client.ExecInspect(ctx, r.ID, client.ExecInspectOptions{})
	if e != nil {
		return e
	}
	if state.ExitCode != 0 {
		return ExitError{state.ExitCode}
	}
	return nil
}

// ExtractArtifacts refuses archive links, traversal and oversized output before writing anything outside dir.
func ExtractArtifacts(r io.Reader, dir, glob string) error {
	return extractArtifacts(r, dir, glob, true)
}

func extractArtifacts(r io.Reader, dir, glob string, executableOnly bool) error {
	if _, e := path.Match(glob, "test"); e != nil {
		return e
	}
	tr := tar.NewReader(r)
	var total int64
	count := 0
	for {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
		clean := path.Clean(h.Name)
		if path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
			return errors.New("unsafe artifact path")
		}
		parts := strings.SplitN(clean, "/", 2)
		if len(parts) < 2 {
			continue
		}
		rel := parts[1]
		if h.Typeflag == tar.TypeDir {
			continue
		}
		if h.Typeflag != tar.TypeReg {
			return errors.New("artifact links and special files are forbidden")
		}
		match, _ := path.Match(glob, rel)
		base, _ := path.Match(glob, path.Base(rel))
		if !match && !base {
			continue
		}
		if executableOnly && h.Mode&0o111 == 0 {
			continue
		}
		total += h.Size
		count++
		if total > 512*1024*1024 || count > 10000 {
			return errors.New("artifact limit exceeded")
		}
		dest := filepath.Join(dir, filepath.FromSlash(rel))
		if e = os.MkdirAll(filepath.Dir(dest), 0o700); e != nil {
			return e
		}
		f, e := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
		if e != nil {
			return e
		}
		_, copyErr := io.Copy(f, tr)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if count == 0 {
		return errors.New("no artifacts matched; place outputs in /artifacts")
	}
	return nil
}

func (d *Docker) Run(ctx context.Context, b storage.Build) error {
	vol := "gb-" + itoa(b.ID) + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	ids := []string{}
	defer func() {
		for _, id := range ids {
			d.remove(id)
		}
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		d.Client.VolumeRemove(c, vol, client.VolumeRemoveOptions{Force: true})
		d.Client.VolumeRemove(c, vol+"-artifacts", client.VolumeRemoveOptions{Force: true})
	}()
	p := b.Project
	if err := storage.ResolveDeployServer(d.DB, &p); err != nil {
		return err
	}
	artifactDir := filepath.Join(d.Config.Builder.ArtifactsDir, itoa(b.ID))
	var cloneID, buildID string
	stopped := false
	defer func() {
		if stopped {
			c, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			d.Deployer.Service(c, p, "start", io.Discard, io.Discard)
		}
	}()
	var steps []storage.Step
	if e := d.DB.Where("build_id = ?", b.ID).Order("position").Find(&steps).Error; e != nil {
		return e
	}
	for _, step := range steps {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		now := time.Now()
		if e := d.DB.Model(&step).Updates(map[string]any{"status": "running", "started_at": now}).Error; e != nil {
			return e
		}
		if d.Changed != nil {
			d.Changed(b.ID)
		}
		l, e := NewLog(d.DB, d.Config.Logging.Dir, step)
		if e != nil {
			return e
		}
		l.Line("stdout", "Starting "+step.Name)
		slog.Info("step started", "build_id", b.ID, "step_id", step.ID, "step", step.Name)
		e = func() error {
			switch step.Name {
			case "clone":
				if _, e := d.Client.VolumeCreate(ctx, client.VolumeCreateOptions{Name: vol}); e != nil {
					return e
				}
				if _, e := d.Client.VolumeCreate(ctx, client.VolumeCreateOptions{Name: vol + "-artifacts"}); e != nil {
					return e
				}
				if e := d.pull(ctx, "alpine/git:2.47.2", l); e != nil {
					return e
				}
				var e error
				cloneID, e = d.create(ctx, "alpine/git:2.47.2", vol, "root")
				if e != nil {
					return e
				}
				ids = append(ids, cloneID)
				ref := b.CommitSHA
				if ref == "" {
					ref = b.Ref
				}
				cmd := "git init . && git remote add origin " + deployer.Quote(p.RepoURL) + " && git fetch --depth=1 origin " + deployer.Quote(ref) + " && git checkout --detach FETCH_HEAD && chmod -R a+rwX /src /artifacts"
				if e := d.exec(ctx, cloneID, cmd, l); e != nil {
					return e
				}
				r, e := d.Client.CopyFromContainer(ctx, cloneID, client.CopyFromContainerOptions{SourcePath: "/src/.git/HEAD"})
				if e != nil {
					return e
				}
				defer r.Content.Close()
				tr := tar.NewReader(r.Content)
				if _, e = tr.Next(); e != nil {
					return e
				}
				raw, e := io.ReadAll(io.LimitReader(tr, 128))
				if e != nil {
					return e
				}
				sha := strings.TrimSpace(string(raw))
				if len(sha) != 40 && len(sha) != 64 {
					return errors.New("invalid resolved commit")
				}
				return d.DB.Model(&storage.Build{}).Where("id = ?", b.ID).Update("commit_sha", sha).Error
			case "prepare":
				img, e := d.toolImage(ctx, l)
				if e != nil {
					return e
				}
				buildID, e = d.create(ctx, img, vol, d.Config.Builder.ContainerUser)
				if e == nil {
					ids = append(ids, buildID)
				}
				return e
			case "build":
				return d.exec(ctx, buildID, p.BuildCommand, l)
			case "collect":
				// If a project does not explicitly populate /artifacts, copy executable build outputs (excluding .git).
				if p.S3Target == nil {
					if e := d.exec(ctx, buildID, "if ! find /artifacts -type f -print -quit | grep -q .; then find /src -path /src/.git -prune -o -type f -perm /111 -exec sh -c 'for f do r=${f#/src/}; mkdir -p \"/artifacts/$(dirname \"$r\")\"; cp \"$f\" \"/artifacts/$r\"; done' sh {} +; fi", l); e != nil {
						return e
					}
				}
				r, e := d.Client.CopyFromContainer(ctx, buildID, client.CopyFromContainerOptions{SourcePath: "/artifacts"})
				if e != nil {
					return e
				}
				defer r.Content.Close()
				return extractArtifacts(r.Content, artifactDir, p.ArtifactGlob, p.S3Target == nil)
			case "stop_service", "start_service", "healthcheck":
				if p.S3Target != nil {
					l.Line("stdout", "Skipped: S3 deployment has no systemd service")
					return nil
				}
				if p.DeployHost == "" {
					l.Line("stdout", "Deployment disabled for this project")
					return nil
				}
				action := "stop"
				if step.Name == "start_service" {
					action = "start"
				}
				if step.Name == "healthcheck" {
					action = "status --no-pager"
				}
				out, errout := l.Writer("stdout"), l.Writer("stderr")
				defer out.Close()
				defer errout.Close()
				e := d.Deployer.Service(ctx, p, action, out, errout)
				if e == nil && action == "stop" {
					stopped = true
				}
				if e == nil && action == "start" {
					stopped = false
				}
				return e
			case "deploy":
				if p.S3Target != nil {
					out := l.Writer("stdout")
					defer out.Close()
					return d.Deployer.UploadS3(ctx, p, artifactDir, out)
				}
				if p.DeployHost == "" {
					return nil
				}
				out := l.Writer("stdout")
				defer out.Close()
				return d.Deployer.Upload(ctx, p, artifactDir, out)
			}
			return errors.New("unknown pipeline step")
		}()
		status, code := "success", 0
		if p.S3Target != nil && (step.Name == "stop_service" || step.Name == "start_service" || step.Name == "healthcheck") {
			status = "skipped"
		}
		if e != nil {
			status = "failed"
			code = -1
			var exit ExitError
			if errors.As(e, &exit) {
				code = exit.Code
			}
			l.Line("stderr", e.Error())
			if errors.Is(ctx.Err(), context.Canceled) {
				status = "cancelled"
			}
		}
		if closeErr := l.Close(); e == nil && closeErr != nil {
			e = closeErr
			status = "failed"
			code = -1
		}
		slog.Info("step finished", "build_id", b.ID, "step_id", step.ID, "status", status, "exit_code", code)
		dbErr := d.DB.Model(&step).Updates(map[string]any{"status": status, "exit_code": code, "finished_at": time.Now()}).Error
		if d.Changed != nil {
			d.Changed(b.ID)
		}
		if e != nil {
			return e
		}
		if dbErr != nil {
			return dbErr
		}
	}
	return nil
}
