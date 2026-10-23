package deployer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"gitea-builder/internal/storage"
)

type ReleaseClient interface {
	RollingClient
	Upload(context.Context, storage.Project, string, io.Writer) error
	BackupFiles(context.Context, storage.Project, string, string) (*Backup, error)
}

// DeployRelease обновляет цели по порядку и сохраняет результат каждой; при сбое следующие цели не трогает.
// Автоматический откат восстанавливает только текущую цель, включая отмену, с отдельным таймаутом.
func DeployRelease(ctx context.Context, client ReleaseClient, targets []storage.ResolvedTarget, dir string, autoRollback bool, report func(int, string) error, stdout, stderr io.Writer) error {
	for index, target := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := report(index, "deploying"); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Target %d/%d: %s\n", index+1, len(targets), target.Target.ServiceName)
		status, err := deployReleaseTarget(ctx, client, target, dir, autoRollback, stdout, stderr)
		if reportErr := report(index, status); reportErr != nil {
			return errors.Join(err, reportErr)
		}
		if err != nil {
			return fmt.Errorf("target %d: %w", index+1, err)
		}
	}
	return nil
}

// deployReleaseTarget сохраняет предыдущие файлы после остановки и возвращает трафик лишь после проверок.
func deployReleaseTarget(ctx context.Context, client ReleaseClient, target storage.ResolvedTarget, dir string, autoRollback bool, stdout, stderr io.Writer) (status string, resultErr error) {
	status = "failed"
	proxy := target.Target.HAProxy
	if proxy != nil {
		if err := client.HAProxyState(ctx, target.Proxy, *proxy, "maint", stdout); err != nil {
			return status, err
		}
		timer := time.NewTimer(time.Duration(proxy.WaitSeconds) * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return status, ctx.Err()
		case <-timer.C:
		}
	}
	var backup *Backup
	stopped, mutated := false, false
	// Восстановление не использует отменённый контекст и завершается до перехода очереди к следующей сборке.
	defer func() {
		if backup != nil {
			defer func() {
				if resultErr != nil && mutated && status != "rolled_back" {
					fmt.Fprintln(stderr, "Recovery backup retained at", backup.Directory)
					return
				}
				if err := backup.Close(); err != nil {
					fmt.Fprintln(stderr, "Backup cleanup failed:", err)
				}
			}()
		}
		if resultErr == nil {
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		if proxy != nil {
			if err := client.HAProxyState(cleanup, target.Proxy, *proxy, "maint", stdout); err != nil {
				resultErr = errors.Join(resultErr, fmt.Errorf("recovery MAINT failed: %w", err))
				return
			}
		}
		if autoRollback && backup != nil && mutated {
			status = "rollback_failed"
			if err := client.Service(cleanup, target.Project, "stop", stdout, stderr); err != nil {
				resultErr = errors.Join(resultErr, fmt.Errorf("rollback stop failed: %w", err))
				return
			}
			if err := backup.Restore(cleanup); err != nil {
				resultErr = errors.Join(resultErr, fmt.Errorf("rollback files failed: %w", err))
				return
			}
			if err := client.Service(cleanup, target.Project, "start", stdout, stderr); err != nil {
				resultErr = errors.Join(resultErr, fmt.Errorf("rollback start failed: %w", err))
				return
			}
			if err := client.Service(cleanup, target.Project, "is-active --quiet", stdout, stderr); err != nil {
				resultErr = errors.Join(resultErr, fmt.Errorf("rollback service check failed: %w", err))
				return
			}
			if err := CheckHealth(cleanup, target.Target.HealthCheck); err != nil {
				resultErr = errors.Join(resultErr, err)
				return
			}
			if proxy != nil {
				if err := client.HAProxyState(cleanup, target.Proxy, *proxy, "ready", stdout); err != nil {
					resetErr := client.HAProxyState(cleanup, target.Proxy, *proxy, "maint", stdout)
					resultErr = errors.Join(resultErr, fmt.Errorf("rollback READY failed: %w", err), resetErr)
					return
				}
			}
			status = "rolled_back"
			fmt.Fprintln(stdout, "Previous files restored and checked")
		} else if stopped {
			if err := client.Service(cleanup, target.Project, "start", stdout, stderr); err != nil {
				resultErr = errors.Join(resultErr, fmt.Errorf("recovery start failed: %w", err))
			}
		}
	}()
	stopped = true // Потерянный ответ SSH не исключает выполненную остановку.
	if err := client.Service(ctx, target.Project, "stop", stdout, stderr); err != nil {
		return status, err
	}
	if autoRollback {
		var err error
		backup, err = client.BackupFiles(ctx, target.Project, dir, target.Target.Artifact)
		if err != nil {
			return status, fmt.Errorf("backup failed: %w", err)
		}
	}
	mutated = true
	if target.Target.Artifact == "" {
		resultErr = client.Upload(ctx, target.Project, dir, stdout)
	} else {
		resultErr = client.UploadFile(ctx, target.Project, dir, target.Target.Artifact, stdout)
	}
	if resultErr != nil {
		return status, resultErr
	}
	if err := client.Service(ctx, target.Project, "start", stdout, stderr); err != nil {
		return status, err
	}
	stopped = false
	if err := client.Service(ctx, target.Project, "is-active --quiet", stdout, stderr); err != nil {
		return status, err
	}
	if err := CheckHealth(ctx, target.Target.HealthCheck); err != nil {
		return status, err
	}
	if proxy != nil {
		if err := client.HAProxyState(ctx, target.Proxy, *proxy, "ready", stdout); err != nil {
			return status, err
		}
	}
	return "success", nil
}
