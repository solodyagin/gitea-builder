package deployer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"gitea-builder/internal/storage"
)

// targetProxyState переключает все прокси; ошибки обрабатываются по индивидуальной политике каждого.
// Паузы отсчитываются от подтверждённого MAINT, восстановление не требует пауз.
func targetProxyState(ctx context.Context, client RollingClient, target storage.ResolvedTarget, state string, drain bool, stdout, stderr io.Writer) error {
	var failures error
	var deadline time.Time
	for _, proxy := range target.HAProxies() {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := client.HAProxyState(ctx, proxy.Project, proxy.Target, state, stdout)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			failure := fmt.Errorf("HAProxy %s:%d %s/%s %s: %w", proxy.Project.DeployHost, proxy.Project.DeployPort, proxy.Target.Backend, proxy.Target.Server, state, err)
			if !proxy.Target.IgnoreErrorsEnabled(target.Project.IgnoreHAProxyErrors) {
				failures = errors.Join(failures, failure)
				// Для восстановления MAINT пытаемся обработать весь список.
				if state == "ready" || drain {
					return failures
				}
				continue
			}
			fmt.Fprintln(stderr, "Warning:", failure)
			if state == "ready" {
				cleanup, cancel := context.WithTimeout(context.Background(), 60*time.Second)
				resetErr := client.HAProxyState(cleanup, proxy.Project, proxy.Target, "maint", stdout)
				cancel()
				if resetErr != nil {
					fmt.Fprintf(stderr, "Warning: HAProxy %s %s/%s recovery MAINT: %v\n", proxy.Project.DeployHost, proxy.Target.Backend, proxy.Target.Server, resetErr)
				}
			}
			continue
		}
		if drain {
			until := time.Now().Add(time.Duration(proxy.Target.WaitSeconds) * time.Second)
			if until.After(deadline) {
				deadline = until
			}
		}
	}
	if drain && time.Until(deadline) > 0 {
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	return errors.Join(failures, ctx.Err())
}
