package builder

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gitea-builder/internal/config"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/testutil"
)

func archive(name string, mode int64, kind byte, data string) []byte {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	w.WriteHeader(&tar.Header{Name: name, Mode: mode, Typeflag: kind, Size: int64(len(data))})
	w.Write([]byte(data))
	w.Close()
	return b.Bytes()
}

func TestExtractArtifacts(t *testing.T) {
	dir := t.TempDir()
	if e := ExtractArtifacts(bytes.NewReader(archive("artifacts/bin/app", 0o755, tar.TypeReg, "binary")), dir, "*"); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(dir, "bin/app"))
	if e != nil || string(b) != "binary" {
		t.Fatal(e)
	}
	for _, tt := range []struct {
		name string
		mode int64
		kind byte
		glob string
	}{{"../escape", 0o755, tar.TypeReg, "*"}, {"artifacts/link", 0o755, tar.TypeSymlink, "*"}, {"artifacts/app", 0o755, tar.TypeReg, "["}, {"artifacts/site/index.html", 0o644, tar.TypeReg, "other"}} {
		if ExtractArtifacts(bytes.NewReader(archive(tt.name, tt.mode, tt.kind, "")), t.TempDir(), tt.glob) == nil {
			t.Fatal("accepted", tt)
		}
	}
}

func TestLogs(t *testing.T) {
	db := testutil.DB(t)
	p := testutil.Project(t, db)
	b := storage.Build{ProjectID: p.ID, Status: "running", Priority: "normal"}
	db.Create(&b)
	s := storage.Step{BuildID: b.ID, Status: "running"}
	db.Create(&s)
	l, e := NewLog(db, t.TempDir(), s)
	if e != nil {
		t.Fatal(e)
	}
	out := l.Writer("stdout")
	for i := 0; i < 510; i++ {
		fmt.Fprintln(out, "line", i)
	}
	time.Sleep(300 * time.Millisecond)
	var live storage.Step
	db.First(&live, s.ID)
	if live.Tail == "" {
		t.Fatal("database tail not updated during step")
	}
	out.Write([]byte("partial"))
	out.Close()
	l.Line("stderr", strings.Repeat("x", 9000))
	if e = l.Close(); e != nil {
		t.Fatal(e)
	}
	db.First(&s, s.ID)
	var tail []string
	json.Unmarshal([]byte(s.Tail), &tail)
	if len(tail) != 500 || s.LogSize == 0 {
		t.Fatal("tail not bounded")
	}
	s2 := storage.Step{BuildID: b.ID, Status: "running"}
	db.Create(&s2)
	l, _ = NewLog(db, t.TempDir(), s2)
	l.size = MaxLogSize
	l.Line("stdout", "drop")
	l.Close()
	db.First(&s2, s2.ID)
	if !s2.Truncated {
		t.Fatal("missing truncation")
	}
}

func TestDockerMessages(t *testing.T) {
	db := testutil.DB(t)
	p := testutil.Project(t, db)
	b := storage.Build{ProjectID: p.ID, Status: "running", Priority: "normal"}
	db.Create(&b)
	s := storage.Step{BuildID: b.ID, Status: "running"}
	db.Create(&s)
	l, _ := NewLog(db, t.TempDir(), s)
	defer l.Close()
	if e := dockerMessages(strings.NewReader("{\"stream\":\"hello\"}\n{\"status\":\"done\"}"), l); e != nil {
		t.Fatal(e)
	}
	if dockerMessages(strings.NewReader(`{"error":"failed"}`), l) == nil {
		t.Fatal("ignored error")
	}
	if dockerMessages(strings.NewReader("bad"), l) == nil {
		t.Fatal("ignored invalid json")
	}
}

func TestPipelineWithDockerAPI(t *testing.T) {
	for _, scenario := range []string{"success", "failure", "s3", "private", "private-failure", "missing-image", "branch-with-sha", "branch-without-sha", "cache", "cache-unavailable", "cache-mount-failure", "cache-build-failure", "ca", "ca-nonroot", "ca-install-failure", "private-ca", "private-build", "private-build-nonroot", "private-build-install-failure", "private-build-ca"} {
		failExec := scenario == "failure" || scenario == "private-failure" || scenario == "cache-build-failure"
		private := strings.HasPrefix(scenario, "private")
		useS3 := scenario == "s3"
		buildCredentials := strings.HasPrefix(scenario, "private-build")
		useCA := scenario == "ca" || strings.HasPrefix(scenario, "ca-") || strings.HasSuffix(scenario, "-ca")
		t.Run(scenario, func(t *testing.T) {
			branch := "main"
			if strings.HasPrefix(scenario, "branch-") {
				branch = "feature/my-app"
			}
			var certificate []byte
			if useCA {
				tlsServer := httptest.NewTLSServer(http.NotFoundHandler())
				certificate = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsServer.Certificate().Raw})
				tlsServer.Close()
			}
			var caInstalled atomic.Int32
			var removed atomic.Int32
			var goVolumeRemoved atomic.Bool
			var credentialsInstalled atomic.Bool
			var credentialInstallCount atomic.Int32
			var cacheMounts atomic.Int32
			var persistentRemoved atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				p := r.URL.Path
				if !strings.HasSuffix(p, "/_ping") && !strings.HasPrefix(p, "/v1.47/") {
					t.Errorf("expected negotiated API 1.47, got %s", p)
				}
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.HasSuffix(p, "/_ping"):
					w.Header().Set("API-Version", "1.47")
					fmt.Fprint(w, "OK")
				case strings.HasSuffix(p, "/images/create"):
					if r.URL.Query().Get("fromImage") != "docker.io/alpine/git" {
						t.Errorf("unexpected image pull: %s", r.URL.RawQuery)
					}
					fmt.Fprintln(w, `{"status":"pulled"}`)
				case strings.Contains(p, "/images/") && strings.HasSuffix(p, "/json"):
					if scenario == "missing-image" {
						w.WriteHeader(http.StatusNotFound)
						fmt.Fprint(w, `{"message":"not found"}`)
						return
					}
					fmt.Fprint(w, `{"Id":"sha256:prepared"}`)
				case strings.HasSuffix(p, "/volumes/create"):
					body, _ := io.ReadAll(r.Body)
					if scenario == "cache-unavailable" && strings.Contains(string(body), "builder-cache-") {
						w.WriteHeader(500)
						fmt.Fprint(w, `{"message":"cache unavailable"}`)
						return
					}
					fmt.Fprint(w, `{"Name":"volume"}`)
				case strings.HasSuffix(p, "/info"):
					fmt.Fprint(w, `{"NCPU":1}`)
				case strings.HasSuffix(p, "/containers/create"):
					var request struct {
						Image      string
						User       string
						Env        []string
						HostConfig struct {
							NanoCPUs int64
							Mounts   []struct{ Source, Target string }
						}
					}
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.HostConfig.NanoCPUs != 1e9 {
						t.Errorf("CPU limit must respect the daemon: %+v, %v", request, err)
					}
					if len(request.Env) == 0 {
						fmt.Fprint(w, `{"Id":"cache-init"}`)
						return
					}
					for _, volume := range request.HostConfig.Mounts {
						if volume.Target == "/go/cache" {
							cacheMounts.Add(1)
							if !strings.HasPrefix(volume.Source, "builder-cache-") {
								t.Error("unexpected cache volume", volume.Source)
							}
							if scenario == "cache-mount-failure" {
								w.WriteHeader(500)
								fmt.Fprint(w, `{"message":"mount unavailable"}`)
								return
							}
						}
					}
					if request.Image != "alpine/git:2.47.2" && request.Image != "sha256:prepared" {
						t.Errorf("unexpected container image: %s", request.Image)
					}
					credentialEnvironment := false
					for _, value := range request.Env {
						if strings.Contains(value, "private-test-token") || strings.Contains(value, "private-test-user") {
							t.Error("credentials leaked into container environment")
						}
						if value == "GIT_ASKPASS=/bin/false" {
							credentialEnvironment = true
						}
					}
					if credentialEnvironment != (buildCredentials && request.Image == "sha256:prepared") {
						t.Errorf("unexpected credential helper environment in %s", request.Image)
					}
					workspaceTrusted := slices.Contains(request.Env, "GIT_CONFIG_KEY_0=safe.directory") && slices.Contains(request.Env, "GIT_CONFIG_VALUE_0=/src")
					if workspaceTrusted != (request.Image == "sha256:prepared") {
						t.Errorf("unexpected Git workspace configuration in %s", request.Image)
					}
					if credentialEnvironment && (!slices.Contains(request.Env, "GIT_CONFIG_COUNT=5") ||
						!slices.Contains(request.Env, "GIT_CONFIG_VALUE_2=/bin/sh /tmp/gb-git/helper")) {
						t.Error("Git credential helper must work alongside the trusted workspace")
					}
					caEnvironment := false
					for _, value := range request.Env {
						if strings.HasPrefix(value, "GIT_SSL_CAINFO=") {
							if value != gitCAEnvironment {
								t.Errorf("unexpected Git CA environment: %s", value)
							}
							caEnvironment = true
						}
					}
					if caEnvironment != (useCA && request.Image == "sha256:prepared") {
						t.Errorf("unexpected Git CA environment for %s: %v", request.Image, request.Env)
					}
					if (scenario == "ca-nonroot" || scenario == "private-build-nonroot") && request.Image == "sha256:prepared" && request.User != "1001:1001" {
						t.Errorf("unexpected build user: %s", request.User)
					}
					var branchValues []string
					var nodeOptionsValues []string
					for _, value := range request.Env {
						if strings.HasPrefix(value, "GIT_BRANCH=") {
							branchValues = append(branchValues, value)
						}
						if strings.HasPrefix(value, "NODE_OPTIONS=") {
							nodeOptionsValues = append(nodeOptionsValues, value)
						}
					}
					if request.Image == "sha256:prepared" {
						if len(branchValues) != 1 || branchValues[0] != "GIT_BRANCH="+branch {
							t.Errorf("unexpected build branch: %v, want %s", branchValues, branch)
						}
						if len(nodeOptionsValues) != 1 || nodeOptionsValues[0] != "NODE_OPTIONS=--max-old-space-size=1536" {
							t.Errorf("unexpected Node.js heap options: %v", nodeOptionsValues)
						}
					} else if len(branchValues) != 0 {
						t.Errorf("branch passed to clone container: %v", branchValues)
					}
					if request.Image != "sha256:prepared" && len(nodeOptionsValues) != 0 {
						t.Errorf("Node.js options passed to clone container: %v", nodeOptionsValues)
					}
					for _, name := range []string{"GOPROXY=", "GONOPROXY=", "GONOSUMDB="} {
						found := false
						for _, value := range request.Env {
							if strings.HasPrefix(value, name) {
								found = true
							}
						}
						if found != (request.Image == "sha256:prepared") {
							t.Errorf("unexpected %s in %s: %v", name, request.Image, request.Env)
						}
					}
					fmt.Fprint(w, `{"Id":"container"}`)
				case strings.HasSuffix(p, "/exec") && r.Method == "POST":
					body, _ := io.ReadAll(r.Body)
					if strings.Contains(string(body), "private-test-token") || strings.Contains(string(body), "private-test-user") {
						t.Error("credentials leaked in exec command")
					}
					if strings.Contains(string(body), "make clean") && buildCredentials {
						if credentialInstallCount.Load() != 2 || scenario == "private-build-install-failure" {
							t.Error("build started without installed credentials")
						}
					}
					if strings.Contains(string(body), "make clean") && useCA {
						if caInstalled.Load() != 2 || scenario == "ca-install-failure" {
							t.Error("build started without successfully installing CA in both containers")
						}
					}
					if strings.Contains(string(body), "tar -x -f - -C /tmp") && strings.Contains(string(body), "gb-git-ca-bundle.pem") {
						fmt.Fprint(w, `{"Id":"exec-install-ca"}`)
						return
					}
					if scenario == "cache-build-failure" && strings.Contains(string(body), "make clean") {
						fmt.Fprint(w, `{"Id":"exec-build"}`)
						return
					}
					if strings.Contains(string(body), "tar -x -f - -C /tmp") {
						fmt.Fprint(w, `{"Id":"exec-install"}`)
						return
					}
					if private && (!credentialsInstalled.Load() || !strings.Contains(string(body), "GIT_ASKPASS")) && removed.Load() == 0 {
						t.Error("private checkout started before credentials were installed")
					}
					fmt.Fprint(w, `{"Id":"exec"}`)
				case strings.Contains(p, "/exec/") && strings.HasSuffix(p, "/start"):
					io.Copy(io.Discard, r.Body)
					conn, rw, e := w.(http.Hijacker).Hijack()
					if e != nil {
						t.Error(e)
						return
					}
					defer conn.Close()
					fmt.Fprint(rw, "HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
					if strings.Contains(p, "exec-install") {
						rw.Flush()
						reader := tar.NewReader(rw)
						found := map[string]string{}
						for {
							header, err := reader.Next()
							if err == io.EOF {
								break
							}
							if err != nil {
								t.Error(err)
								break
							}
							content, _ := io.ReadAll(reader)
							found[header.Name] = string(content)
							if header.Mode&0o077 != 0 {
								t.Error("credential files readable by other users")
							}
						}
						// Дожидаемся EOF stdin, прежде чем закрывать attach-соединение.
						// Иначе mock может прервать успешный CloseWrite клиента.
						io.Copy(io.Discard, rw)
						if strings.Contains(p, "exec-install-ca") {
							if len(found) != 1 || found["gb-git-ca.pem"] != string(certificate)+"\n" {
								t.Error("CA archive does not contain only supplied certificates")
							}
							caInstalled.Add(1)
							return
						}
						if found["gb-git/username"] != "private-test-user\n" || found["gb-git/token"] != "private-test-token\n" || found["gb-git/helper"] != gitCredentialHelper {
							t.Error("credential files incomplete")
						}
						credentialsInstalled.Store(true)
						credentialInstallCount.Add(1)
						return
					}
					msg := []byte("test output\n")
					if private && removed.Load() == 0 {
						msg = []byte("private-test-token\nprivate-test-user\n")
					}
					h := make([]byte, 8)
					h[0] = 1
					binary.BigEndian.PutUint32(h[4:], uint32(len(msg)))
					rw.Write(h)
					rw.Write(msg)
					rw.Flush()
				case strings.Contains(p, "/exec/") && strings.HasSuffix(p, "/json"):
					code := 0
					if failExec && !strings.Contains(p, "exec-install") && (scenario != "cache-build-failure" || strings.Contains(p, "exec-build")) {
						code = 7
					}
					if scenario == "ca-install-failure" && strings.Contains(p, "exec-install-ca") && caInstalled.Load() == 2 {
						code = 1
					}
					if scenario == "private-build-install-failure" && strings.Contains(p, "exec-install") && credentialInstallCount.Load() == 2 {
						code = 1
					}
					fmt.Fprintf(w, `{"ExitCode":%d,"Running":false}`, code)
				case strings.HasSuffix(p, "/archive"):
					stat, _ := json.Marshal(map[string]any{"name": "artifacts", "size": 1024, "mode": 0o755, "mtime": time.Now()})
					w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString(stat))
					if r.URL.Query().Get("path") == "/src/.git/HEAD" {
						w.Write(archive("HEAD", 0o644, tar.TypeReg, strings.Repeat("a", 40)+"\n"))
					} else if scenario == "success" {
						w.Write(archive("artifacts/site/index.html", 0o644, tar.TypeReg, "<html>site</html>"))
					} else if useS3 {
						w.Write(archive("artifacts/app", 0o644, tar.TypeReg, "data"))
					} else {
						w.Write(archive("artifacts/app", 0o755, tar.TypeReg, "test binary"))
					}
				case r.Method == "DELETE":
					if strings.Contains(p, "/volumes/builder-cache-") {
						persistentRemoved.Store(true)
					}
					if strings.Contains(p, "/volumes/") && strings.HasSuffix(p, "-go") {
						goVolumeRemoved.Store(true)
					}
					removed.Add(1)
					w.WriteHeader(204)
				case strings.HasSuffix(p, "/start"):
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected Docker API %s %s", r.Method, p)
					w.WriteHeader(500)
				}
			}))
			defer server.Close()
			db := testutil.DB(t)
			p := testutil.Project(t, db)
			b := storage.Build{ProjectID: p.ID, Project: p, CommitSHA: strings.Repeat("a", 40), Ref: branch, Status: "running", Priority: "normal"}
			if scenario == "branch-without-sha" {
				b.CommitSHA = ""
			}
			db.Omit("Project").Create(&b)
			for i, name := range storage.StepNames {
				db.Create(&storage.Step{BuildID: b.ID, Name: name, Position: i, Status: "pending"})
			}
			c := new(config.Config)
			c.Builder.EnableCache = strings.HasPrefix(scenario, "cache")
			c.Builder.DockerHost = strings.Replace(server.URL, "http://", "tcp://", 1)
			c.Builder.Image = "gitea-builder:test"
			c.Builder.GoProxy = "https://proxy.example.org,direct"
			c.Builder.GoNoProxy = "none"
			c.Builder.GoNoSumDB = "private.example.org/*"
			c.Builder.ContainerUser = "root"
			if scenario == "ca-nonroot" || scenario == "private-build-nonroot" {
				c.Builder.ContainerUser = "1001:1001"
			}
			if useCA {
				c.Builder.GitCAFile = filepath.Join(t.TempDir(), "ca.pem")
				if err := os.WriteFile(c.Builder.GitCAFile, certificate, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			c.Builder.ArtifactsDir = t.TempDir()
			c.Logging.Dir = t.TempDir()
			b.Project.AllowGitCredentialsInBuild = buildCredentials
			if private {
				c.SecretKey = bytes.Repeat([]byte{1}, 32)
				b.Project.GitCredentials, _ = storage.SealGitCredentials(c.SecretKey, b.Project.RepoURL, "private-test-user", "private-test-token")
			}

			var uploaded atomic.Int32
			if useS3 {
				c.SecretKey = bytes.Repeat([]byte{1}, 32)
				s3Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					io.Copy(io.Discard, r.Body)
					if r.Method != "PUT" || r.URL.Path != "/test-bucket/site/app" {
						t.Errorf("unexpected S3 request %s %s", r.Method, r.URL.Path)
					}
					uploaded.Add(1)
				}))
				defer s3Server.Close()
				key, _ := storage.Encrypt(c.SecretKey, "test-key")
				target := storage.DeployServer{Name: "S3", Kind: "s3", Port: 22, S3Bucket: "test-bucket", S3Region: "us-east-1", S3Endpoint: s3Server.URL, S3PathStyle: true, S3AccessKey: key, S3SecretKey: key}
				if err := db.Create(&target).Error; err != nil {
					t.Fatal(err)
				}
				b.Project.DeployServerID = &target.ID
				b.Project.DeployPath = "site/"
			}
			d, e := New(db, c)
			if e != nil {
				t.Fatal(e)
			}
			defer d.Client.Close()
			if e = d.Ping(context.Background()); e != nil {
				t.Fatal(e)
			}
			err := d.Run(context.Background(), b)
			if failExec || scenario == "missing-image" || scenario == "ca-install-failure" || scenario == "private-build-install-failure" {
				if err == nil {
					t.Fatal("expected command failure")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				var n int64
				db.Model(&storage.Step{}).Where("status = ?", "success").Count(&n)
				expected := int64(8)
				if useS3 {
					expected = 5
					var skipped int64
					db.Model(&storage.Step{}).Where("status = ?", "skipped").Count(&skipped)
					if skipped != 3 || uploaded.Load() != 1 {
						t.Fatalf("S3 upload/skipped steps: %d/%d", uploaded.Load(), skipped)
					}
				}
				if n != expected {
					t.Fatal(n)
				}
			}
			if private {
				wantInstalls := int32(1)
				if buildCredentials {
					wantInstalls = 2
				}
				if credentialInstallCount.Load() != wantInstalls {
					t.Fatalf("credential installations = %d, want %d", credentialInstallCount.Load(), wantInstalls)
				}
			}
			if useCA && caInstalled.Load() != 2 {
				t.Fatalf("CA installed in %d containers, want 2", caInstalled.Load())
			}
			if scenario == "missing-image" || scenario == "ca-install-failure" || scenario == "private-build-install-failure" {
				var step storage.Step
				db.Where("build_id = ? AND name = ?", b.ID, "prepare").First(&step)
				if step.Status != "failed" {
					t.Fatalf("prepare status = %s", step.Status)
				}
			}
			if private {
				var steps []storage.Step
				db.Where("build_id = ?", b.ID).Find(&steps)
				for _, step := range steps {
					content, _ := os.ReadFile(step.LogFilePath)
					if strings.Contains(string(content)+step.Tail, "private-test-token") || strings.Contains(string(content)+step.Tail, "private-test-user") {
						t.Fatal("private Git output leaked into logs")
					}
				}
			}
			if removed.Load() < 3 {
				t.Fatal("cleanup not called")
			}
			if persistentRemoved.Load() {
				t.Fatal("persistent cache removed after build")
			}
			var cacheCount int64
			if err := db.Model(&storage.BuildCache{}).Count(&cacheCount).Error; err != nil {
				t.Fatal(err)
			}
			if c.Builder.EnableCache != (cacheCount == 1) {
				t.Fatal("unexpected cache registry", cacheCount)
			}
			expectedMounts := int32(0)
			if scenario == "cache" || scenario == "cache-mount-failure" || scenario == "cache-build-failure" {
				expectedMounts = 1
			}
			if cacheMounts.Load() != expectedMounts {
				t.Fatal("unexpected cache mounts", cacheMounts.Load())
			}
			if err := d.Cache.Clear(context.Background(), p.ID); err != nil {
				t.Fatal("cache lease not released", err)
			}
			if !goVolumeRemoved.Load() {
				t.Fatal("Go workspace volume was not removed")
			}
		})
	}
}

func TestCancelledAndMissingLogDir(t *testing.T) {
	db := testutil.DB(t)
	c := new(config.Config)
	c.Builder.DockerHost = "unix:///no/docker"
	d, e := New(db, c)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Client.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e = d.Ping(ctx); e == nil {
		t.Fatal("expected failed ping")
	}
	h := hardening("src", "root")
	if !h.ReadonlyRootfs || h.Resources.Memory == 0 || h.CapDrop[0] != "ALL" {
		t.Fatal("unsafe defaults")
	}
}

func TestExtractArtifactsMatchesOrdinaryFiles(t *testing.T) {
	data := archive("artifacts/site/index.html", 0o644, tar.TypeReg, "<html>site</html>")
	for _, glob := range []string{"*.html", "site/*.html"} {
		dir := t.TempDir()
		if err := ExtractArtifacts(bytes.NewReader(data), dir, glob); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, "site", "index.html")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPreparedImage(t *testing.T) {
	for _, scenario := range []struct {
		name, response, want string
		status               int
	}{
		{"ready", `{"Id":"sha256:fixed"}`, "sha256:fixed", 200},
		{"missing", `{"message":"not found"}`, "", 404},
		{"daemon failure", `{"message":"unavailable"}`, "", 500},
		{"empty ID", `{}`, "", 200},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if strings.HasSuffix(request.URL.Path, "/_ping") {
					writer.Header().Set("API-Version", "1.47")
					return
				}
				if request.Method != http.MethodGet || !strings.HasSuffix(request.URL.Path, "/images/gitea-builder:test/json") {
					t.Errorf("unexpected Docker call: %s %s", request.Method, request.URL.Path)
				}
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(scenario.status)
				fmt.Fprint(writer, scenario.response)
			}))
			defer server.Close()
			configuration := new(config.Config)
			configuration.Builder.DockerHost = strings.Replace(server.URL, "http://", "tcp://", 1)
			configuration.Builder.Image = "gitea-builder:test"
			docker, err := New(nil, configuration)
			if err != nil {
				t.Fatal(err)
			}
			defer docker.Client.Close()
			db := testutil.DB(t)
			project := testutil.Project(t, db)
			build := storage.Build{ProjectID: project.ID, Status: "running", Priority: "normal"}
			db.Create(&build)
			step := storage.Step{BuildID: build.ID, Name: "prepare", Status: "running"}
			db.Create(&step)
			stepLog, err := NewLog(db, t.TempDir(), step)
			if err != nil {
				t.Fatal(err)
			}
			defer stepLog.Close()
			// Повторная подготовка не должна собирать или скачивать образ при любом enable_cache.
			for _, enableCache := range []bool{false, true} {
				configuration.Builder.EnableCache = enableCache
				imageID, err := docker.toolImage(context.Background(), stepLog)
				if imageID != scenario.want || (err != nil) != (scenario.want == "") {
					t.Fatalf("image = %q, error = %v", imageID, err)
				}
				if scenario.status == 404 && !strings.Contains(err.Error(), "manually build, pull or load") {
					t.Fatalf("missing actionable error: %v", err)
				}
			}
		})
	}
}

func TestCollectArtifactsPersistsManifest(t *testing.T) {
	for _, scenario := range []struct {
		name, path, contents string
		mode                 int64
		wantMode             os.FileMode
	}{
		{"ordinary file", "nested/status.json", `{"status":"ok"}`, 0o644, 0o600},
		{"executable", "nested/app", "binary", 0o755, 0o700},
		{"linux release metadata", "linux/release.json", `{"os":"linux"}`, 0o600, 0o600},
		{"windows release metadata", "windows/release.json", `{"os":"windows"}`, 0o600, 0o600},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			db := testutil.DB(t)
			project := testutil.Project(t, db)
			build := storage.Build{ProjectID: project.ID, Ref: "main", Status: "running", Priority: "normal"}
			if err := db.Create(&build).Error; err != nil {
				t.Fatal(err)
			}
			runner := &Docker{DB: db}
			dir := t.TempDir()
			data := archive("artifacts/"+scenario.path, scenario.mode, tar.TypeReg, scenario.contents)
			if err := runner.collectArtifacts(context.Background(), build.ID, bytes.NewReader(data), dir, "*"); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(filepath.Join(dir, scenario.path))
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != scenario.wantMode {
				t.Fatalf("artifact mode = %o, want %o", got, scenario.wantMode)
			}
			var manifest storage.BuildArtifactManifest
			if err := db.First(&manifest, "build_id = ?", build.ID).Error; err != nil {
				t.Fatal(err)
			}
			if len(manifest.Artifacts) != 1 || manifest.Artifacts[0].Path != scenario.path || manifest.Artifacts[0].Size != int64(len(scenario.contents)) || manifest.Artifacts[0].SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(scenario.contents))) {
				t.Fatal(manifest)
			}
		})
	}
}

func TestFailedCollectionDoesNotPersistManifest(t *testing.T) {
	db := testutil.DB(t)
	project := testutil.Project(t, db)
	build := storage.Build{ProjectID: project.ID, Ref: "main", Status: "running", Priority: "normal"}
	if err := db.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	runner := &Docker{DB: db}
	if err := runner.collectArtifacts(context.Background(), build.ID, bytes.NewReader(archive("artifacts/link", 0o755, tar.TypeSymlink, "")), t.TempDir(), "*"); err == nil {
		t.Fatal("invalid collection accepted")
	}
	var count int64
	if err := db.Model(&storage.BuildArtifactManifest{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestExtractRequiredUpdateFiles(t *testing.T) {
	directory := t.TempDir()
	data := archive("artifacts/linux/release.json", 0o600, tar.TypeReg, `{"version":"1"}`)
	if err := extractArtifacts(bytes.NewReader(data), directory, "*.exe", "linux/release.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(directory, "linux/release.json")); err != nil {
		t.Fatal("required non-executable metadata was skipped", err)
	}
	if err := ExtractArtifacts(bytes.NewReader(data), t.TempDir(), "*.exe"); err == nil {
		t.Fatal("unconfigured extraction behavior changed")
	}
}
