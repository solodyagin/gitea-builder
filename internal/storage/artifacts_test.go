package storage

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestReleaseArtifactIntegrity(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "app")
	os.WriteFile(file, []byte("binary"), 0o755)
	manifest, err := ArtifactManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest) != 1 || len(manifest[0].SHA256) != 64 || manifest[0].Size != 6 {
		t.Fatal(manifest)
	}
	if err := VerifyArtifacts(dir, manifest); err != nil {
		t.Fatal(err)
	}
	if err := ValidateReleaseArtifacts(manifest, []ResolvedTarget{{Target: DeployTarget{Artifact: "missing"}}}); err == nil {
		t.Fatal("missing artifact accepted")
	}
	os.WriteFile(file, []byte("changed"), 0o755)
	if VerifyArtifacts(dir, manifest) == nil {
		t.Fatal("changed content accepted")
	}
	os.Remove(file)
	os.Symlink("outside", file)
	if _, err := ArtifactManifest(dir); err == nil {
		t.Fatal("symlink accepted")
	}
	os.Remove(file)
	if _, err := ArtifactManifest(dir); err == nil {
		t.Fatal("empty release accepted")
	}
	if err := ValidateHealthCheck(&HealthCheck{URL: "http://localhost/health?secret=x", ExpectedStatus: 200, TimeoutSeconds: 10, Successes: 1}); err == nil {
		t.Fatal("query accepted")
	}
}

func TestArtifactManifestCancellationAndPaths(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nested", "empty"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ArtifactManifestContext(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	items, err := ArtifactManifestContext(context.Background(), dir)
	if err != nil || len(items) != 1 || items[0].Path != "nested/empty" || items[0].Size != 0 || items[0].SHA256 != fmt.Sprintf("%x", sha256.Sum256(nil)) {
		t.Fatal(items, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad\\name"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ArtifactManifest(dir); err == nil {
		t.Fatal("unsafe name accepted")
	}
	link := filepath.Join(t.TempDir(), "root")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if _, err := ArtifactManifest(link); err == nil {
		t.Fatal("symlink root accepted")
	}
}
