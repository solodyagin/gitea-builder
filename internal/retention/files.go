package retention

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

type disk struct {
	Device     uint64 `json:"device"`
	TotalBytes uint64 `json:"total_bytes"`
	FreeBytes  uint64 `json:"free_bytes"`
}

type asset struct {
	buildID uint
	kind    string
	root    string
	size    int64
	device  uint64
}

// directorySize считает обычные файлы без перехода по ссылкам, учитывая отмену обхода.
func directorySize(ctx context.Context, root string) (int64, error) {
	var size int64
	err := filepath.WalkDir(root, func(filename string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if entry.Type().IsRegular() {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			size += info.Size()
		}
		return nil
	})
	return size, err
}

// diskSpace читает свободное место ближайшего существующего родителя, не создавая каталоги.
func diskSpace(root string) (disk, error) {
	filename, err := filepath.Abs(root)
	if err != nil {
		return disk{}, err
	}
	for {
		var status syscall.Statfs_t
		if err := syscall.Statfs(filename, &status); err == nil {
			var metadata syscall.Stat_t
			if err := syscall.Stat(filename, &metadata); err != nil {
				return disk{}, err
			}
			return disk{Device: uint64(metadata.Dev), TotalBytes: status.Blocks * uint64(status.Bsize), FreeBytes: status.Bavail * uint64(status.Bsize)}, nil
		} else if !os.IsNotExist(err) {
			return disk{}, err
		}
		parent := filepath.Dir(filename)
		if parent == filename {
			return disk{}, errors.New("storage filesystem unavailable")
		}
		filename = parent
	}
}

// scanAssets учитывает размер всех файлов корня, но кандидатами делает только числовые каталоги сборок.
// Неизвестные файлы и копии .backups входят в отчёт и никогда не удаляются автоматически.
func scanAssets(ctx context.Context, root, kind string) ([]asset, int64, int64, disk, error) {
	if root == "" {
		return nil, 0, 0, disk{}, nil
	}
	space, err := diskSpace(root)
	if err != nil {
		return nil, 0, 0, disk{}, err
	}
	info, err := os.Lstat(root)
	if os.IsNotExist(err) {
		return nil, 0, 0, space, nil
	}
	if err != nil {
		return nil, 0, 0, space, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, 0, 0, space, errors.New("storage root must be a real directory")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, 0, 0, space, err
	}
	var assets []asset
	var total, backups int64
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, 0, 0, space, err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		filename := filepath.Join(root, entry.Name())
		size, err := directorySize(ctx, filename)
		if err != nil {
			return nil, 0, 0, space, err
		}
		total += size
		if kind == "artifacts" && entry.Name() == ".backups" {
			backups += size
		}
		identifier, parseErr := strconv.ParseUint(entry.Name(), 10, 32)
		if parseErr == nil && identifier > 0 && entry.IsDir() && strconv.FormatUint(identifier, 10) == entry.Name() {
			assets = append(assets, asset{buildID: uint(identifier), kind: kind, root: root, size: size, device: space.Device})
		}
	}
	return assets, total, backups, space, nil
}

// removeAsset удаляет каталог только внутри открытого корня; ссылки не дают выйти за его пределы.
func removeAsset(entry asset) error {
	root, err := os.OpenRoot(entry.root)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(strconv.FormatUint(uint64(entry.buildID), 10))
}

// validateRoots исключает совпадение и вложенность корней, в том числе через симлинки родителей.
func validateRoots(artifactRoot, logRoot string) error {
	roots := make([]string, 0, 2)
	for _, root := range []string{artifactRoot, logRoot} {
		if root == "" {
			continue
		}
		absolute, err := filepath.Abs(root)
		if err != nil {
			return err
		}
		current := absolute
		var suffix []string
		for {
			resolved, err := filepath.EvalSymlinks(current)
			if err == nil {
				for index := len(suffix) - 1; index >= 0; index-- {
					resolved = filepath.Join(resolved, suffix[index])
				}
				roots = append(roots, resolved)
				break
			}
			if !os.IsNotExist(err) {
				return err
			}
			parent := filepath.Dir(current)
			if parent == current {
				return errors.New("invalid storage root")
			}
			suffix = append(suffix, filepath.Base(current))
			current = parent
		}
	}
	for _, root := range roots {
		if filepath.Dir(root) == root {
			return errors.New("filesystem root cannot be cleaned")
		}
	}
	if len(roots) == 2 {
		relative, err := filepath.Rel(roots[0], roots[1])
		if err != nil {
			return err
		}
		reverse, err := filepath.Rel(roots[1], roots[0])
		if err != nil {
			return err
		}
		inside := func(value string) bool {
			return value == "." || (value != ".." && !strings.HasPrefix(value, ".."+string(filepath.Separator)))
		}
		if inside(relative) || inside(reverse) {
			return errors.New("artifact and log directories must not overlap")
		}
	}
	return nil
}
