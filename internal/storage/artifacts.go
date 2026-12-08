package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"reflect"
	"strings"
	"syscall"
)

// ArtifactManifest вычисляет контрольные суммы обычных файлов для проверки целостности релиза.
func ArtifactManifest(dir string) ([]Artifact, error) {
	return ArtifactManifestContext(context.Background(), dir)
}

// ArtifactManifestContext открывает каталог без подмены корня и вычисляет манифест с поддержкой отмены.
func ArtifactManifestContext(ctx context.Context, dir string) ([]Artifact, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid artifact directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, errors.New("artifact directory changed")
	}
	return ArtifactManifestAt(ctx, root)
}

// ArtifactManifestAt читает ограниченный комплект через открытый корень, запрещая ссылки и небезопасные имена.
func ArtifactManifestAt(ctx context.Context, root *os.Root) ([]Artifact, error) {
	artifacts := []Artifact{}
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
		if !info.Mode().IsRegular() || !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00\r\n") {
			return errors.New("unsafe artifact")
		}
		total += info.Size()
		if total > 512*1024*1024 || len(artifacts) >= 10000 {
			return errors.New("artifact limit exceeded")
		}
		file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		opened, statErr := file.Stat()
		if statErr != nil || !opened.Mode().IsRegular() || opened.Size() != info.Size() {
			file.Close()
			return errors.New("artifact changed while opening")
		}
		digest := sha256.New()
		size, copyErr := io.Copy(digest, io.LimitReader(&artifactReader{ctx: ctx, source: file}, info.Size()+1))
		closeErr := file.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if size != info.Size() {
			return errors.New("artifact changed while hashing")
		}
		artifacts = append(artifacts, Artifact{Path: name, SHA256: hex.EncodeToString(digest.Sum(nil)), Size: size})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(artifacts) == 0 {
		return nil, errors.New("release artifacts unavailable")
	}
	return artifacts, nil
}

type artifactReader struct {
	ctx    context.Context
	source io.Reader
}

// Read прерывает чтение файла между блоками при отмене операции.
func (reader *artifactReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.source.Read(buffer)
}

// VerifyArtifacts отвергает повреждённые, добавленные и отсутствующие файлы до изменения назначения.
func VerifyArtifacts(dir string, expected []Artifact) error {
	actual, err := ArtifactManifest(dir)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(actual, expected) {
		return errors.New("release artifacts do not match checksums")
	}
	return nil
}

// ValidateReleaseArtifacts проверяет наличие каждого выбранного артефакта до остановки первой службы.
func ValidateReleaseArtifacts(artifacts []Artifact, targets []ResolvedTarget) error {
	paths := map[string]bool{}
	for _, artifact := range artifacts {
		if path.IsAbs(artifact.Path) || path.Clean(artifact.Path) != artifact.Path || strings.HasPrefix(artifact.Path, "../") {
			return errors.New("unsafe artifact path")
		}
		paths[artifact.Path] = true
	}
	for _, target := range targets {
		if target.Target.Artifact != "" && !paths[target.Target.Artifact] {
			return errors.New("deployment artifact missing")
		}
	}
	return nil
}
