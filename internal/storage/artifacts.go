package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
)

// ArtifactManifest вычисляет контрольные суммы обычных файлов без ссылок и ограничивает объём релиза.
func ArtifactManifest(dir string) ([]Artifact, error) {
	var artifacts []Artifact
	var total int64
	root, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !root.IsDir() || root.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid artifact directory")
	}
	err = filepath.WalkDir(dir, func(filename string, entry os.DirEntry, walkErr error) error {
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
		if !info.Mode().IsRegular() {
			return errors.New("artifact links and special files forbidden")
		}
		relative, err := filepath.Rel(dir, filename)
		if err != nil {
			return err
		}
		total += info.Size()
		if total > 512*1024*1024 || len(artifacts) >= 10000 {
			return errors.New("artifact limit exceeded")
		}
		file, err := os.Open(filename)
		if err != nil {
			return err
		}
		digest := sha256.New()
		size, copyErr := io.Copy(digest, io.LimitReader(file, info.Size()+1))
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
		artifacts = append(artifacts, Artifact{Path: filepath.ToSlash(relative), SHA256: hex.EncodeToString(digest.Sum(nil)), Size: size})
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
