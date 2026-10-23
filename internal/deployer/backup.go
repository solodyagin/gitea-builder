package deployer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"gitea-builder/internal/storage"
)

type backupFile struct {
	remote string
	local  string
	mode   os.FileMode
	exists bool
}

type Backup struct {
	Directory string
	Restore   func(context.Context) error
	Close     func() error
}

// BackupFiles сохраняет заменяемые обычные файлы в приватном временном каталоге.
// Отсутствующие файлы отмечаются для удаления при откате; ссылки и объём свыше 512 МиБ отклоняются.
func (deployer *Client) BackupFiles(ctx context.Context, project storage.Project, dir, artifact string) (*Backup, error) {
	parent := ""
	if deployer.Config.Builder.ArtifactsDir != "" {
		parent = filepath.Join(deployer.Config.Builder.ArtifactsDir, ".backups")
		if err := os.MkdirAll(parent, 0o700); err != nil {
			return nil, err
		}
	}
	backupDir, err := os.MkdirTemp(parent, "gb-backup-")
	if err != nil {
		return nil, err
	}
	var files []backupFile
	err = filepath.WalkDir(dir, func(local string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(dir, local)
		if err != nil {
			return err
		}
		if artifact != "" && filepath.ToSlash(relative) != artifact {
			return nil
		}
		remote := path.Join(project.DeployPath, filepath.ToSlash(relative))
		if artifact != "" {
			remote = project.DeployPath
		}
		files = append(files, backupFile{remote: remote, local: filepath.Join(backupDir, fmt.Sprint(len(files)))})
		return nil
	})
	if err == nil {
		timeout, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		// Повтор всей загрузки перезаписывает локальные копии и не меняет удалённые файлы.
		err = deployer.With(timeout, project, func(client *ssh.Client) error {
			connection, err := sftp.NewClient(client)
			if err != nil {
				return err
			}
			defer connection.Close()
			var total int64
			for index := range files {
				file := &files[index]
				info, err := connection.Lstat(file.remote)
				if os.IsNotExist(err) {
					file.exists = false
					continue
				}
				if err != nil {
					return err
				}
				if !info.Mode().IsRegular() {
					return errors.New("backup requires regular remote files")
				}
				total += info.Size()
				if total > 512*1024*1024 {
					return errors.New("backup limit exceeded")
				}
				remote, err := connection.Open(file.remote)
				if err != nil {
					return err
				}
				local, err := os.OpenFile(file.local, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
				if err != nil {
					remote.Close()
					return err
				}
				written, copyErr := io.Copy(local, io.LimitReader(remote, info.Size()+1))
				closeErr := local.Close()
				remote.Close()
				if copyErr != nil {
					return copyErr
				}
				if closeErr != nil {
					return closeErr
				}
				if written != info.Size() {
					return errors.New("remote file changed during backup")
				}
				file.exists = true
				file.mode = info.Mode().Perm()
			}
			return nil
		})
	}
	if err != nil {
		os.RemoveAll(backupDir)
		return nil, err
	}
	// Манифест позволяет вручную восстановить сохранённые файлы после неудачного SSH-восстановления.
	manifest := make([]map[string]any, 0, len(files))
	for _, file := range files {
		manifest = append(manifest, map[string]any{"remote": file.remote, "file": filepath.Base(file.local), "mode": uint32(file.mode), "exists": file.exists})
	}
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		os.RemoveAll(backupDir)
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(backupDir, "manifest.json"), encoded, 0o600); err != nil {
		os.RemoveAll(backupDir)
		return nil, err
	}
	return &Backup{Directory: backupDir, Close: func() error { return os.RemoveAll(backupDir) }, Restore: func(ctx context.Context) error {
		timeout, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		return deployer.With(timeout, project, func(client *ssh.Client) error {
			connection, err := sftp.NewClient(client)
			if err != nil {
				return err
			}
			defer connection.Close()
			for _, file := range files {
				if !file.exists {
					if err := connection.Remove(file.remote); err != nil && !os.IsNotExist(err) {
						return err
					}
					continue
				}
				if err := restoreFile(connection, file); err != nil {
					return err
				}
			}
			return nil
		})
	}}, nil
}

// restoreFile восстанавливает содержимое и права через эксклюзивный файл и атомарный rename.
func restoreFile(connection *sftp.Client, file backupFile) error {
	temporary := file.remote + fmt.Sprintf(".gb-restore-%d", time.Now().UnixNano())
	remote, err := connection.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
	if err != nil {
		return err
	}
	defer connection.Remove(temporary)
	local, err := os.Open(file.local)
	if err != nil {
		remote.Close()
		return err
	}
	defer local.Close()
	_, copyErr := io.Copy(remote, local)
	closeErr := remote.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := connection.Chmod(temporary, file.mode); err != nil {
		return err
	}
	return connection.PosixRename(temporary, file.remote)
}
