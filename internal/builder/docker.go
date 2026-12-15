package builder

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
	"gorm.io/gorm"

	"gitea-builder/internal/buildcache"
	"gitea-builder/internal/config"
	"gitea-builder/internal/deployer"
	"gitea-builder/internal/storage"
)

// itoa преобразует идентификатор в десятичную строку для имён файлов и ресурсов.
func itoa(identifier uint) string { return strconv.FormatUint(uint64(identifier), 10) }

type ExitError struct{ Code int }

// Error возвращает описание ненулевого кода завершения команды.
func (exitError ExitError) Error() string {
	return fmt.Sprintf("command exited with code %d", exitError.Code)
}

type releaseDeployer interface {
	deployer.ReleaseClient
	UploadS3(context.Context, storage.Project, string, io.Writer) error
}

type Docker struct {
	Cache    *buildcache.Manager
	locks    deployer.DestinationLocks
	Client   *client.Client
	Config   *config.Config
	DB       *gorm.DB
	Deployer releaseDeployer
	Changed  func(uint)
}

// New создаёт Docker-клиент и исполнитель сборок с настроенным деплоем.
func New(db *gorm.DB, configuration *config.Config) (*Docker, error) {
	dockerClient, operationErr := client.New(client.WithHost(configuration.Builder.DockerHost))
	if operationErr != nil {
		return nil, operationErr
	}
	return &Docker{Cache: buildcache.New(db, dockerClient, configuration.Builder.Cache), Client: dockerClient, Config: configuration, DB: db, Deployer: &deployer.Client{Config: configuration}}, nil
}

// Ping проверяет доступность Docker API.
func (docker *Docker) Ping(ctx context.Context) error {
	_, operationErr := docker.Client.Ping(ctx, client.PingOptions{})
	return operationErr
}

// pull скачивает образ с повторами и записью прогресса в журнал шага.
func (docker *Docker) pull(ctx context.Context, name string, stepLog *Log) error {
	return deployer.Retry(ctx, 3, time.Second, func() error {
		response, operationErr := docker.Client.ImagePull(ctx, name, client.ImagePullOptions{})
		if operationErr != nil {
			return operationErr
		}
		defer response.Close()
		return dockerMessages(response, stepLog)
	})
}

// dockerMessages читает поток Docker JSON-сообщений, записывая прогресс и возвращая ошибки.
func dockerMessages(reader io.Reader, stepLog *Log) error {
	decoder := json.NewDecoder(reader)
	for {
		var message struct{ Stream, Status, Error string }
		if operationErr := decoder.Decode(&message); operationErr != nil {
			if operationErr == io.EOF {
				return nil
			}
			return operationErr
		}
		if message.Error != "" {
			return errors.New(message.Error)
		}
		if message.Stream != "" {
			stepLog.Line("stdout", strings.TrimSuffix(message.Stream, "\n"))
		}
		if message.Status != "" {
			stepLog.Line("stdout", message.Status)
		}
	}
}

// toolImage разрешает готовый локальный образ в неизменяемый ID без скачивания или сборки.
func (docker *Docker) toolImage(ctx context.Context, stepLog *Log) (string, error) {
	imageName := docker.Config.Builder.Image
	image, err := docker.Client.ImageInspect(ctx, imageName)
	if err != nil {
		return "", fmt.Errorf("builder image %q is unavailable locally; manually build, pull or load it on the configured Docker host: %w", imageName, err)
	}
	if image.ID == "" {
		return "", fmt.Errorf("builder image %q has no image ID", imageName)
	}
	stepLog.Line("stdout", "Using prepared builder image "+imageName+" ("+image.ID+")")
	return image.ID, nil
}

// hardening задаёт ограничения ресурсов, привилегий и файловой системы контейнера.
func hardening(volumeName, user string) *container.HostConfig {
	return &container.HostConfig{ReadonlyRootfs: true, CapDrop: []string{"ALL"}, SecurityOpt: []string{"no-new-privileges:true"}, Resources: container.Resources{Memory: 2 * 1024 * 1024 * 1024, NanoCPUs: 2e9, PidsLimit: ptr(int64(256))}, Tmpfs: map[string]string{"/tmp": "rw,nosuid,nodev,size=256m"}, Mounts: []mount.Mount{{Type: mount.TypeVolume, Source: volumeName, Target: "/src"}, {Type: mount.TypeVolume, Source: volumeName + "-artifacts", Target: "/artifacts"}}}
}

// ptr возвращает указатель на переданное значение.
func ptr[T any](value T) *T { return &value }

// create запускает ограниченный контейнер с временными томами и при необходимости кэшем проекта.
func (docker *Docker) create(ctx context.Context, imageName, volumeName, user string, buildEnvironment bool, moduleEnvironment []string, cacheVolume string) (string, error) {
	hostConfig := hardening(volumeName, user)
	environment := []string{"HOME=/tmp", "GIT_TERMINAL_PROMPT=0"}
	if buildEnvironment {
		environment = append(environment, moduleEnvironment...)
		if docker.Config.Builder.GitCAFile != "" {
			environment = append(environment, gitCAEnvironment)
		}
		// При лимите контейнера 2 ГиБ автоматического heap Node.js (~1 ГиБ)
		// может не хватить Vue/Vite; оставляем запас для памяти вне heap.
		// Команда проекта может переопределить NODE_OPTIONS.
		environment = append(environment, "NODE_OPTIONS=--max-old-space-size=1536")
		// Модули, кеш и рабочие файлы Go могут превышать 1 GiB; отдельный дисковый
		// том не расходует tmpfs и не попадает в поиск артефактов в /src.
		hostConfig.Mounts = append(hostConfig.Mounts, mount.Mount{Type: mount.TypeVolume, Source: volumeName + "-go", Target: "/go"})
		environment = append(environment, "GOPATH=/go", "GOTMPDIR=/go", "TMPDIR=/go", "XDG_CACHE_HOME=/go/cache", "npm_config_cache=/go/cache/npm")
		if cacheVolume != "" {
			hostConfig.Mounts = append(hostConfig.Mounts, mount.Mount{Type: mount.TypeVolume, Source: cacheVolume, Target: "/go/cache"})
			environment = append(environment, "GOMODCACHE=/go/cache/go-mod", "GOCACHE=/go/cache/go-build")
		} else {
			environment = append(environment, "GOCACHE=/go/cache")
		}
	}
	info, err := docker.Client.Info(ctx, client.InfoOptions{})
	if err != nil {
		return "", fmt.Errorf("Docker resources: %w", err)
	}
	if info.Info.NCPU > 0 && info.Info.NCPU < 2 {
		hostConfig.NanoCPUs = int64(info.Info.NCPU) * 1e9
	}
	if docker.Config.Builder.Network != "" {
		hostConfig.NetworkMode = container.NetworkMode(docker.Config.Builder.Network)
	}
	response, operationErr := docker.Client.ContainerCreate(ctx, client.ContainerCreateOptions{Config: &container.Config{Image: imageName, User: user, WorkingDir: "/src", Entrypoint: []string{"/bin/sh", "-c"}, Cmd: []string{"exec sleep infinity"}, Env: environment, Labels: map[string]string{"gitea-builder": "true"}}, HostConfig: hostConfig})
	if operationErr != nil {
		return "", operationErr
	}
	if _, operationErr = docker.Client.ContainerStart(ctx, response.ID, client.ContainerStartOptions{}); operationErr != nil {
		docker.remove(response.ID)
		return "", operationErr
	}
	return response.ID, nil
}

// remove принудительно удаляет контейнер с отдельным таймаутом очистки.
func (docker *Docker) remove(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	docker.Client.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
}

// exec выполняет команду, разделяет потоки журнала и удаляет контейнер при отмене.
func (docker *Docker) exec(ctx context.Context, id, command string, stepLog *Log) error {
	stdout, stderr := stepLog.Writer("stdout"), stepLog.Writer("stderr")
	defer stdout.Close()
	defer stderr.Close()
	return docker.execOutput(ctx, id, command, nil, stdout, stderr)
}

// execOutput передаёт stdin без аргументов/окружения, разделяет вывод и удаляет контейнер при отмене.
func (docker *Docker) execOutput(ctx context.Context, id, command string, input io.Reader, stdout, stderr io.Writer) (resultErr error) {
	response, operationErr := docker.Client.ExecCreate(ctx, id, client.ExecCreateOptions{Cmd: []string{"/bin/sh", "-ec", command}, AttachStdin: input != nil, AttachStdout: true, AttachStderr: true})
	if operationErr != nil {
		return operationErr
	}
	conn, operationErr := docker.Client.ExecAttach(ctx, response.ID, client.ExecAttachOptions{})
	if operationErr != nil {
		return operationErr
	}
	defer conn.Close()
	cleanupDone := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(cleanupDone)
		conn.Close()
		docker.remove(id)
	})
	// Итог задания нельзя публиковать, пока параллельная очистка ещё удаляет контейнер с credentials.
	defer func() {
		if !stop() {
			<-cleanupDone
		}
	}()
	var inputResult chan error
	if input != nil {
		inputResult = make(chan error, 1)
		// Одновременное чтение вывода предотвращает блокировку при ошибке tar; закрытие соединения прерывает запись.
		go func() {
			_, writeErr := io.Copy(conn.Conn, input)
			if closeErr := conn.CloseWrite(); writeErr == nil {
				writeErr = closeErr
			}
			if writeErr != nil {
				conn.Close()
			}
			inputResult <- writeErr
		}()
		defer func() {
			conn.Close()
			if writeErr := <-inputResult; resultErr == nil {
				resultErr = writeErr
			}
		}()
	}
	if _, operationErr = stdcopy.StdCopy(stdout, stderr, conn.Reader); operationErr != nil {
		return operationErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	state, operationErr := docker.Client.ExecInspect(ctx, response.ID, client.ExecInspectOptions{})
	if operationErr != nil {
		return operationErr
	}
	if state.ExitCode != 0 {
		return ExitError{state.ExitCode}
	}
	return nil
}

// ExtractArtifacts извлекает исполняемые артефакты, отклоняя ссылки, выход за каталог и превышение лимитов.
func ExtractArtifacts(reader io.Reader, dir, glob string) error {
	return extractArtifacts(reader, dir, glob, true)
}

// extractArtifacts извлекает подходящие обычные файлы с проверкой путей и лимитов.
func extractArtifacts(reader io.Reader, dir, glob string, executableOnly bool, required ...string) error {
	if _, operationErr := path.Match(glob, "test"); operationErr != nil {
		return operationErr
	}
	archiveReader := tar.NewReader(reader)
	var total int64
	count := 0
	for {
		header, operationErr := archiveReader.Next()
		if operationErr == io.EOF {
			break
		}
		if operationErr != nil {
			return operationErr
		}
		clean := path.Clean(header.Name)
		if path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
			return errors.New("unsafe artifact path")
		}
		parts := strings.SplitN(clean, "/", 2)
		if len(parts) < 2 {
			continue
		}
		rel := parts[1]
		if header.Typeflag == tar.TypeDir {
			continue
		}
		if header.Typeflag != tar.TypeReg {
			return errors.New("artifact links and special files are forbidden")
		}
		match, _ := path.Match(glob, rel)
		base, _ := path.Match(glob, path.Base(rel))
		selected := slices.Contains(required, rel)
		if !match && !base && !selected {
			continue
		}
		if executableOnly && header.Mode&0o111 == 0 && !selected {
			continue
		}
		total += header.Size
		count++
		if total > 512*1024*1024 || count > 10000 {
			return errors.New("artifact limit exceeded")
		}
		dest := filepath.Join(dir, filepath.FromSlash(rel))
		if operationErr = os.MkdirAll(filepath.Dir(dest), 0o700); operationErr != nil {
			return operationErr
		}
		artifactFile, operationErr := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
		if operationErr != nil {
			return operationErr
		}
		_, copyErr := io.Copy(artifactFile, archiveReader)
		closeErr := artifactFile.Close()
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

// collectArtifacts сохраняет единый манифест после извлечения файлов для SSH, S3 и сборок без деплоя.
func (docker *Docker) collectArtifacts(ctx context.Context, buildID uint, reader io.Reader, dir, glob string, executableOnly bool) error {
	var settings storage.UpdatePublication
	var required []string
	var build storage.Build
	if err := docker.DB.First(&build, buildID).Error; err != nil {
		return err
	}
	if err := docker.DB.Omit("private_key").Where("project_id = ? AND enabled = ? AND environment = ?", build.ProjectID, true, build.Environment).Find(&settings).Error; err != nil {
		return err
	}
	if settings.Enabled {
		required = []string{settings.LinuxBinary, settings.LinuxMetadata, settings.WindowsBinary, settings.WindowsMetadata}
	}
	if err := extractArtifacts(reader, dir, glob, executableOnly, required...); err != nil {
		return err
	}
	_, err := storage.BuildArtifacts(ctx, docker.DB, buildID, func() ([]storage.Artifact, error) {
		return storage.ArtifactManifestContext(ctx, dir)
	})
	return err
}

// Run выполняет шаги сборки и деплоя, сохраняя статусы и освобождая Docker-ресурсы.
func (docker *Docker) Run(ctx context.Context, build storage.Build) error {
	volumeName := "gb-" + itoa(build.ID) + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	containerIDs := []string{}
	var releaseCache func()
	defer func() {
		if build.SourceReleaseID != nil {
			return
		}
		for _, id := range containerIDs {
			docker.remove(id)
		}
		cleanupContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		docker.Client.VolumeRemove(cleanupContext, volumeName, client.VolumeRemoveOptions{Force: true})
		docker.Client.VolumeRemove(cleanupContext, volumeName+"-artifacts", client.VolumeRemoveOptions{Force: true})
		docker.Client.VolumeRemove(cleanupContext, volumeName+"-go", client.VolumeRemoveOptions{Force: true})
		if releaseCache != nil {
			releaseCache()
		}
	}()
	project, environmentErr := storage.ProjectForEnvironment(build.Project, build.Environment)
	if environmentErr != nil {
		return environmentErr
	}
	if build.SourceReleaseID == nil {
		if err := storage.ValidateReleaseOperation(build, nil); err != nil {
			return err
		}
	}
	if err := storage.ResolveDeployServer(docker.DB, &project); err != nil {
		return err
	}
	targets, err := storage.ResolveDeployTargets(docker.DB, project)
	if err != nil {
		return err
	}
	targets = releaseTargets(project, targets)
	source, err := docker.loadSourceRelease(build, targets)
	if err != nil {
		return err
	}
	artifactDir := docker.releaseArtifactDir(build, source)
	if source != nil {
		if err := storage.VerifyArtifacts(artifactDir, source.Artifacts); err != nil {
			return err
		}
	}
	var cloneContainerID, buildContainerID string
	var steps []storage.Step
	if operationErr := docker.DB.Where("build_id = ?", build.ID).Order("position").Find(&steps).Error; operationErr != nil {
		return operationErr
	}
	for _, step := range steps {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		now := time.Now()
		if operationErr := docker.DB.Model(&step).Updates(map[string]any{"status": "running", "started_at": now}).Error; operationErr != nil {
			return operationErr
		}
		if docker.Changed != nil {
			docker.Changed(build.ID)
		}
		stepLog, operationErr := NewLog(docker.DB, docker.Config.Logging.Dir, step)
		if operationErr != nil {
			return operationErr
		}
		stepLog.Line("stdout", "Starting "+step.Name)
		slog.Info("step started", "build_id", build.ID, "step_id", step.ID, "step", step.Name)
		operationErr = func() error {
			if source != nil && (step.Name == "clone" || step.Name == "prepare" || step.Name == "build" || step.Name == "collect") {
				stepLog.Line("stdout", "Skipped: deploying verified artifacts from source release")
				return nil
			}
			switch step.Name {
			case "clone":
				if _, operationErr := docker.Client.VolumeCreate(ctx, client.VolumeCreateOptions{Name: volumeName}); operationErr != nil {
					return operationErr
				}
				if _, operationErr := docker.Client.VolumeCreate(ctx, client.VolumeCreateOptions{Name: volumeName + "-artifacts"}); operationErr != nil {
					return operationErr
				}
				if operationErr := docker.pull(ctx, "alpine/git:2.47.2", stepLog); operationErr != nil {
					return operationErr
				}
				var operationErr error
				cloneContainerID, operationErr = docker.create(ctx, "alpine/git:2.47.2", volumeName, "root", false, nil, "")
				if operationErr != nil {
					return operationErr
				}
				containerIDs = append(containerIDs, cloneContainerID)
				// Удаление tmpfs с credentials завершается до запуска кода репозитория.
				defer docker.remove(cloneContainerID)
				ref := build.CommitSHA
				if ref == "" {
					ref = build.Ref
				}
				cmd := gitCheckoutCommand(project.RepoURL, ref) + "\nchmod -R a+rwX /src /artifacts"
				if operationErr := docker.checkout(ctx, cloneContainerID, cmd, project, stepLog); operationErr != nil {
					return operationErr
				}
				response, operationErr := docker.Client.CopyFromContainer(ctx, cloneContainerID, client.CopyFromContainerOptions{SourcePath: "/src/.git/HEAD"})
				if operationErr != nil {
					return operationErr
				}
				defer response.Content.Close()
				archiveReader := tar.NewReader(response.Content)
				if _, operationErr = archiveReader.Next(); operationErr != nil {
					return operationErr
				}
				raw, operationErr := io.ReadAll(io.LimitReader(archiveReader, 128))
				if operationErr != nil {
					return operationErr
				}
				sha := strings.TrimSpace(string(raw))
				if len(sha) != 40 && len(sha) != 64 {
					return errors.New("invalid resolved commit")
				}
				return docker.DB.Model(&storage.Build{}).Where("id = ?", build.ID).Update("commit_sha", sha).Error
			case "prepare":
				imageName, operationErr := docker.toolImage(ctx, stepLog)
				if operationErr != nil {
					return operationErr
				}
				// Ветка берётся из задания: настройки проекта могли измениться после его создания.
				environment := append(docker.goModuleEnvironment(project), "GIT_BRANCH="+build.Ref)
				if project.AllowGitCredentialsInBuild {
					environment = append(environment, gitCredentialEnvironment()...)
				}
				cacheVolume := ""
				if docker.Config.Builder.EnableCache && docker.Cache != nil {
					cacheVolume, releaseCache, operationErr = docker.Cache.Acquire(ctx, project.ID, func(initializeContext context.Context, name string) error {
						return docker.initializeCache(initializeContext, imageName, name)
					})
					if operationErr != nil {
						stepLog.Line("stderr", "Warning: persistent cache unavailable; using temporary cache")
						slog.Warn("persistent build cache unavailable", "project_id", project.ID, "error", operationErr)
					}
				}
				buildContainerID, operationErr = docker.create(ctx, imageName, volumeName, docker.Config.Builder.ContainerUser, true, environment, cacheVolume)
				// Если монтирование постоянного тома недоступно, повторяем с временным кэшем.
				if operationErr != nil && cacheVolume != "" && ctx.Err() == nil {
					stepLog.Line("stderr", "Warning: persistent cache mount failed; using temporary cache")
					releaseCache()
					releaseCache = nil
					buildContainerID, operationErr = docker.create(ctx, imageName, volumeName, docker.Config.Builder.ContainerUser, true, environment, "")
				}
				if operationErr == nil {
					containerIDs = append(containerIDs, buildContainerID)
					if err := docker.installGitCA(ctx, buildContainerID); err != nil {
						return err
					}
					if project.AllowGitCredentialsInBuild {
						return docker.installGitCredentials(ctx, buildContainerID, project)
					}
				}
				return operationErr
			case "build":
				return docker.exec(ctx, buildContainerID, project.BuildCommand, stepLog)
			case "collect":
				// If a project does not explicitly populate /artifacts, copy executable build outputs (excluding .git).
				if project.S3Target == nil {
					if operationErr := docker.exec(ctx, buildContainerID, "if ! find /artifacts -type f -print -quit | grep -q .; then find /src -path /src/.git -prune -o -type f -perm /111 -exec sh -c 'for f do r=${f#/src/}; mkdir -p \"/artifacts/$(dirname \"$r\")\"; cp \"$f\" \"/artifacts/$r\"; done' sh {} +; fi", stepLog); operationErr != nil {
						return operationErr
					}
				}
				response, operationErr := docker.Client.CopyFromContainer(ctx, buildContainerID, client.CopyFromContainerOptions{SourcePath: "/artifacts"})
				if operationErr != nil {
					return operationErr
				}
				defer response.Content.Close()
				return docker.collectArtifacts(ctx, build.ID, response.Content, artifactDir, project.ArtifactGlob, project.S3Target == nil)
			case "stop_service", "start_service", "healthcheck":
				if len(targets) > 0 {
					stepLog.Line("stdout", "Service lifecycle and HAProxy checks run sequentially in deploy")
					return nil
				}
				if project.S3Target != nil {
					stepLog.Line("stdout", "Skipped: S3 deployment has no systemd service")
					return nil
				}
				if project.DeployHost == "" {
					stepLog.Line("stdout", "Deployment disabled for this project")
					return nil
				}
				return errors.New("SSH lifecycle requires resolved deployment targets")
			case "deploy":
				if len(targets) > 0 {
					stdout, stderr := stepLog.Writer("stdout"), stepLog.Writer("stderr")
					defer stdout.Close()
					defer stderr.Close()
					return docker.deployRelease(ctx, build, project, targets, artifactDir, source, stdout, stderr)
				}
				if project.S3Target != nil {
					stdout := stepLog.Writer("stdout")
					defer stdout.Close()
					fmt.Fprintln(stdout, "Waiting for deployment destination")
					release, err := docker.locks.Acquire(ctx, deployer.S3Resources(project))
					if err != nil {
						return err
					}
					defer release()
					return docker.Deployer.UploadS3(ctx, project, artifactDir, stdout)
				}
				if project.DeployHost == "" {
					return nil
				}
				return errors.New("SSH deployment requires resolved targets")
			}
			return errors.New("unknown pipeline step")
		}()
		status, exitCode := "success", 0
		if source != nil && (step.Name == "clone" || step.Name == "prepare" || step.Name == "build" || step.Name == "collect") {
			status = "skipped"
		}
		if (project.S3Target != nil || len(targets) > 0) && (step.Name == "stop_service" || step.Name == "start_service" || step.Name == "healthcheck") {
			status = "skipped"
		}
		if operationErr != nil {
			status = "failed"
			exitCode = -1
			var exit ExitError
			if errors.As(operationErr, &exit) {
				exitCode = exit.Code
			}
			stepLog.Line("stderr", operationErr.Error())
			if errors.Is(ctx.Err(), context.Canceled) {
				status = "cancelled"
			}
		}
		if closeErr := stepLog.Close(); operationErr == nil && closeErr != nil {
			operationErr = closeErr
			status = "failed"
			exitCode = -1
		}
		slog.Info("step finished", "build_id", build.ID, "step_id", step.ID, "status", status, "exit_code", exitCode)
		dbErr := docker.DB.Model(&step).Updates(map[string]any{"status": status, "exit_code": exitCode, "finished_at": time.Now()}).Error
		if docker.Changed != nil {
			docker.Changed(build.ID)
		}
		if operationErr != nil {
			return operationErr
		}
		if dbErr != nil {
			return dbErr
		}
	}
	return nil
}
