package api

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"gitea-builder/internal/storage"
)

type buildArtifact struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	mode fs.FileMode
}

// artifactSource проверяет завершение сбора и выбирает исходный комплект в пределах проекта.
func (serverAPI *API) artifactSource(requestContext *gin.Context, build storage.Build) (uint, bool) {
	if !storage.Terminal(build.Status) {
		fail(requestContext, 409, "build is not finished")
		return 0, false
	}
	if build.ArtifactsExpiredAt != nil {
		fail(requestContext, 410, "artifacts expired")
		return 0, false
	}
	if build.SourceReleaseID != nil {
		var release storage.Release
		if err := serverAPI.DB.Where("id = ? AND project_id = ?", *build.SourceReleaseID, build.ProjectID).First(&release).Error; err != nil {
			dbError(requestContext, err)
			return 0, false
		}
		if release.ArtifactsExpiredAt != nil {
			fail(requestContext, 410, "artifacts expired")
			return 0, false
		}
		var source storage.Build
		if err := serverAPI.DB.Where("id = ? AND project_id = ?", release.ArtifactBuildID, build.ProjectID).First(&source).Error; err != nil {
			dbError(requestContext, err)
			return 0, false
		}
		if source.ArtifactsExpiredAt != nil {
			fail(requestContext, 410, "artifacts expired")
			return 0, false
		}
		return source.ID, true
	}
	for _, step := range build.Steps {
		if step.Name == "collect" && step.Status == "success" {
			return build.ID, true
		}
	}
	fail(requestContext, 404, "artifacts unavailable")
	return 0, false
}

// openArtifactRoot открывает числовой каталог без перехода по ссылке вместо корня комплекта.
func openArtifactRoot(directory string, buildID uint) (*os.Root, error) {
	if directory == "" {
		return nil, fs.ErrNotExist
	}
	info, err := os.Lstat(directory)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid artifact root")
	}
	parent, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	opened, err := parent.Stat(".")
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, errors.New("artifact root changed")
	}
	name := strconv.FormatUint(uint64(buildID), 10)
	info, err = parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid artifact directory")
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err = root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, errors.New("artifact directory changed")
	}
	return root, nil
}

// listBuildArtifacts обходит только обычные файлы, проверяя отмену, безопасные имена и лимиты сборщика.
func listBuildArtifacts(ctx context.Context, root *os.Root) ([]buildArtifact, error) {
	items := []buildArtifact{}
	var total int64
	err := fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || !safeArtifactPath(name) {
			return errors.New("unsafe artifact")
		}
		total += info.Size()
		if total > 512*1024*1024 || len(items) >= 10000 {
			return errors.New("artifact limit exceeded")
		}
		items = append(items, buildArtifact{Path: name, Size: info.Size(), mode: info.Mode()})
		return nil
	})
	return items, err
}

// safeArtifactPath отклоняет неоднозначные имена и выход за каталог, включая разделители Windows.
func safeArtifactPath(name string) bool {
	return fs.ValidPath(name) && name != "." && !strings.ContainsAny(name, "\\\x00\r\n")
}

// copyArtifact копирует файл ограниченного размера с проверкой отмены и изменения размера.
func copyArtifact(ctx context.Context, destination io.Writer, source io.Reader, size int64) error {
	buffer := make([]byte, 32*1024)
	var copied int64
	reader := io.LimitReader(source, size+1)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		count, readErr := reader.Read(buffer)
		if count > 0 {
			written, err := destination.Write(buffer[:count])
			copied += int64(written)
			if err != nil {
				return err
			}
			if written != count {
				return io.ErrShortWrite
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if copied != size {
		return errors.New("artifact changed while copying")
	}
	return nil
}

// prepareArtifactDownload создаёт снимок под барьером очистки; временный файл принадлежит вызывающему коду.
func prepareArtifactDownload(ctx context.Context, root *os.Root, items []buildArtifact, filename string, archive bool) (*os.File, error) {
	temporary, err := os.CreateTemp("", "builder-artifacts-*")
	if err != nil {
		return nil, err
	}
	complete := false
	defer func() {
		if !complete {
			temporary.Close()
			os.Remove(temporary.Name())
		}
	}()
	var archiveWriter *zip.Writer
	if archive {
		archiveWriter = zip.NewWriter(temporary)
	}
	found := false
	for _, item := range items {
		if !archive && item.Path != filename {
			continue
		}
		found = true
		source, err := root.OpenFile(item.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return nil, err
		}
		info, statErr := source.Stat()
		if statErr != nil || !info.Mode().IsRegular() || info.Size() != item.Size {
			source.Close()
			return nil, errors.New("artifact changed while opening")
		}
		destination := io.Writer(temporary)
		if archive {
			header := &zip.FileHeader{Name: item.Path, Method: zip.Deflate}
			header.SetMode(item.mode)
			destination, err = archiveWriter.CreateHeader(header)
		}
		if err == nil {
			err = copyArtifact(ctx, destination, source, item.Size)
		}
		closeErr := source.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
	}
	if !found {
		return nil, fs.ErrNotExist
	}
	if archive {
		if err := archiveWriter.Close(); err != nil {
			return nil, err
		}
	}
	if _, err := temporary.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	complete = true
	return temporary, nil
}

// buildArtifacts возвращает список либо снимок файлов после повторной проверки прав под барьером очистки.
func (serverAPI *API) buildArtifacts(requestContext *gin.Context) {
	buildID, ok := id(requestContext, "id")
	if !ok {
		return
	}
	archive := strings.HasSuffix(requestContext.FullPath(), "/archive")
	download := archive || strings.HasSuffix(requestContext.FullPath(), "/download")
	filename := requestContext.Query("path")
	if download && !archive && !safeArtifactPath(filename) {
		fail(requestContext, 400, "invalid artifact path")
		return
	}
	serverAPI.serveArtifacts(requestContext, download, archive, func() (storage.Build, string, bool) {
		build, allowed := serverAPI.accessibleBuild(requestContext, buildID)
		return build, filename, allowed
	})
}

// serveArtifacts проверяет доступ и готовит снимок под барьером, освобождая его до передачи по сети.
func (serverAPI *API) serveArtifacts(requestContext *gin.Context, download, archive bool, resolve func() (storage.Build, string, bool)) {
	var temporary *os.File
	var name string
	func() {
		serverAPI.Queue.Assets.Lock()
		defer serverAPI.Queue.Assets.Unlock()
		build, filename, allowed := resolve()
		if !allowed {
			return
		}
		name = path.Base(filename)
		if archive {
			name = fmt.Sprintf("build-%d-artifacts.zip", build.ID)
		}
		sourceID, available := serverAPI.artifactSource(requestContext, build)
		if !available {
			return
		}
		root, err := openArtifactRoot(serverAPI.Config.Builder.ArtifactsDir, sourceID)
		if err != nil {
			artifactError(requestContext, err)
			return
		}
		defer root.Close()
		items, err := listBuildArtifacts(requestContext.Request.Context(), root)
		if err != nil {
			artifactError(requestContext, err)
			return
		}
		if len(items) == 0 {
			fail(requestContext, 404, "artifacts unavailable")
			return
		}
		if !download {
			manifest, err := storage.BuildArtifacts(requestContext.Request.Context(), serverAPI.DB, sourceID, func() ([]storage.Artifact, error) {
				return storage.ArtifactManifestAt(requestContext.Request.Context(), root)
			})
			if err != nil {
				artifactError(requestContext, err)
				return
			}
			requestContext.JSON(200, gin.H{"items": manifest})
			return
		}
		temporary, err = prepareArtifactDownload(requestContext.Request.Context(), root, items, filename, archive)
		if err != nil {
			artifactError(requestContext, err)
		}
	}()
	if temporary == nil {
		return
	}
	defer os.Remove(temporary.Name())
	defer temporary.Close()
	contentType := "application/octet-stream"
	if archive {
		contentType = "application/zip"
	}
	requestContext.Header("Content-Type", contentType)
	requestContext.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	requestContext.Header("Cache-Control", "no-store")
	requestContext.Header("X-Content-Type-Options", "nosniff")
	http.ServeContent(requestContext.Writer, requestContext.Request, name, time.Time{}, temporary)
}

// artifactError возвращает обезличенную ошибку без путей сервера и содержимого файлов.
func artifactError(requestContext *gin.Context, err error) {
	if errors.Is(err, fs.ErrNotExist) {
		fail(requestContext, 404, "artifacts unavailable")
		return
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		fail(requestContext, 408, "download cancelled")
		return
	}
	fail(requestContext, 409, "artifacts unavailable or unsafe")
}
