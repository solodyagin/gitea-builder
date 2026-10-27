package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionWithoutDependencies(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "server")
	build := exec.Command("go", "build", "-ldflags=-X gitea-builder/internal/buildinfo.version=test-build", "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	command := exec.Command(binary, "--version", "--config="+filepath.Join(t.TempDir(), "missing.yaml"))
	command.Env = append(os.Environ(), "DOCKER_HOST=unix:///nonexistent/docker.sock")
	output, err := command.CombinedOutput()
	if err != nil || strings.TrimSpace(string(output)) != "test-build" {
		t.Fatalf("version: %v\n%s", err, output)
	}
	command = exec.Command(binary, "--config="+filepath.Join(t.TempDir(), "missing.yaml"))
	output, err = command.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "version=test-build") {
		t.Fatalf("startup must log version before config failure: %v\n%s", err, output)
	}
}
