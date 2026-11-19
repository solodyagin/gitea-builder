package deployer

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gitea-builder/internal/storage"
)

type RollingClient interface {
	Service(context.Context, storage.Project, string, io.Writer, io.Writer) error
	UploadFile(context.Context, storage.Project, string, string, io.Writer) error
	HAProxyState(context.Context, storage.Project, storage.HAProxyTarget, string, io.Writer) error
}

// HAProxyState проверяет ответ HAProxy CLI: успешный код socat не гарантирует успех команды.
func (deployer *Client) HAProxyState(ctx context.Context, proxy storage.Project, proxyTarget storage.HAProxyTarget, state string, stdout io.Writer) error {
	return setHAProxyState(ctx, deployer, proxy, proxyTarget, state, stdout)
}

type commandClient interface {
	Command(context.Context, storage.Project, string, io.Writer, io.Writer) error
}

// setHAProxyState переключает состояние HAProxy и при включении ожидает готовности сервера.
func setHAProxyState(ctx context.Context, deployer commandClient, proxy storage.Project, proxyTarget storage.HAProxyTarget, state string, stdout io.Writer) error {
	if state != "maint" && state != "ready" {
		return errors.New("invalid HAProxy state")
	}
	command := "printf '%s\\n' " + Quote("set server "+proxyTarget.Backend+"/"+proxyTarget.Server+" state "+state) + " | sudo -n socat -T 10 stdio " + Quote("UNIX-CONNECT:"+proxyTarget.Socket)
	logSSHCommand(stdout, proxy, command)
	var response bytes.Buffer
	if err := deployer.Command(ctx, proxy, command, &response, stdout); err != nil {
		return err
	}
	if strings.TrimSpace(response.String()) != "" {
		return errors.New("HAProxy rejected state change: " + strings.TrimSpace(response.String()))
	}
	fmt.Fprintf(stdout, "HAProxy %s/%s → %s\n", proxyTarget.Backend, proxyTarget.Server, state)
	if state == "ready" {
		checkCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		command = "printf '%s\\n' " + Quote("show stat "+proxyTarget.Backend+" 4 -1") + " | sudo -n socat -T 10 stdio " + Quote("UNIX-CONNECT:"+proxyTarget.Socket)
		logSSHCommand(stdout, proxy, command)
		for {
			response.Reset()
			if err := deployer.Command(checkCtx, proxy, command, &response, stdout); err != nil {
				return err
			}
			up, err := haproxyUp(response.String(), proxyTarget)
			if err != nil {
				return err
			}
			if up {
				return nil
			}
			timer := time.NewTimer(time.Second)
			select {
			case <-checkCtx.Done():
				timer.Stop()
				return checkCtx.Err()
			case <-timer.C:
			}
		}
	}
	return nil
}

// haproxyUp проверяет готовность сервера, находя столбцы CSV по именам для совместимости версий.
func haproxyUp(raw string, proxyTarget storage.HAProxyTarget) (bool, error) {
	reader := csv.NewReader(strings.NewReader(strings.TrimSpace(raw)))
	reader.FieldsPerRecord = -1
	rows, err := reader.ReadAll()
	if err != nil || len(rows) < 2 {
		return false, errors.New("invalid HAProxy statistics response")
	}
	columns := map[string]int{}
	for index, name := range rows[0] {
		columns[strings.TrimSpace(strings.TrimPrefix(name, "#"))] = index
	}
	for _, name := range []string{"pxname", "svname", "status"} {
		if _, ok := columns[name]; !ok {
			return false, errors.New("missing HAProxy statistics columns")
		}
	}
	for _, row := range rows[1:] {
		value := func(name string) string {
			index := columns[name]
			if index >= len(row) {
				return ""
			}
			return row[index]
		}
		if value("pxname") == proxyTarget.Backend && value("svname") == proxyTarget.Server {
			return value("status") == "UP" || value("status") == "no check", nil
		}
	}
	return false, errors.New("HAProxy server missing from statistics")
}

// RollingDeploy проверяет все артефакты и последовательно развёртывает целевые экземпляры.
func RollingDeploy(ctx context.Context, deployer RollingClient, targets []storage.ResolvedTarget, dir string, stdout, stderr io.Writer) error {
	// Preflight every artifact before taking any instance out of traffic.
	for _, target := range targets {
		local := filepath.Join(dir, filepath.FromSlash(target.Target.Artifact))
		resolved, err := filepath.EvalSymlinks(local)
		base, baseErr := filepath.EvalSymlinks(dir)
		rel, relErr := filepath.Rel(base, resolved)
		if err != nil || baseErr != nil || relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("artifact %q is missing or outside artifact directory", target.Target.Artifact)
		}
		info, err := os.Lstat(local)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("artifact %q must be a regular file", target.Target.Artifact)
		}
	}
	for index, target := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Target %d/%d: %s:%s (%s)\n", index+1, len(targets), target.Project.DeployHost, target.Target.DeployPath, target.Target.ServiceName)
		if err := deployInstance(ctx, deployer, target, dir, stdout, stderr); err != nil {
			return fmt.Errorf("target %d (%s): %w", index+1, target.Target.ServiceName, err)
		}
	}
	return nil
}

// deployInstance выводит экземпляр из трафика, обновляет сервис и возвращает его после проверки.
func deployInstance(ctx context.Context, deployer RollingClient, target storage.ResolvedTarget, dir string, stdout, stderr io.Writer) error {
	proxyTarget := target.Target.HAProxy
	if proxyTarget != nil {
		if err := deployer.HAProxyState(ctx, target.Proxy, *proxyTarget, "maint", stdout); err != nil {
			return err
		}
		timer := time.NewTimer(time.Duration(proxyTarget.WaitSeconds) * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	stopped := true // A lost SSH reply may mean stop already executed.
	defer func() {
		if stopped {
			cleanup, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if err := deployer.Service(cleanup, target.Project, "start", stdout, stderr); err != nil {
				fmt.Fprintln(stderr, "Recovery start failed:", err)
			}
		}
	}()
	if err := deployer.Service(ctx, target.Project, "stop", stdout, stderr); err != nil {
		return err
	}
	if err := deployer.UploadFile(ctx, target.Project, dir, target.Target.Artifact, stdout); err != nil {
		return err
	}
	if err := deployer.Service(ctx, target.Project, "start", stdout, stderr); err != nil {
		return err
	}
	stopped = false
	if err := deployer.Service(ctx, target.Project, "is-active --quiet", stdout, stderr); err != nil {
		return err
	}
	if proxyTarget != nil {
		if err := deployer.HAProxyState(ctx, target.Proxy, *proxyTarget, "ready", stdout); err != nil {
			cleanup, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if resetErr := deployer.HAProxyState(cleanup, target.Proxy, *proxyTarget, "maint", stdout); resetErr != nil {
				fmt.Fprintln(stderr, "Could not restore HAProxy MAINT; check proxy state manually:", resetErr)
			}
			return err
		}
	}
	return nil
}
