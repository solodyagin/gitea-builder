package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/alecthomas/kong"
	"github.com/fatih/color"
	"github.com/olekukonko/tablewriter"
	"github.com/olekukonko/tablewriter/tw"
	"golang.org/x/term"

	"gitea-builder/internal/app"
	"gitea-builder/internal/auth"
	"gitea-builder/internal/storage"
)

var cli struct {
	Health  struct{}           `cmd:"" help:"Check server readiness"`
	Config  string             `default:"./config.yaml" type:"path"`
	URL     string             `default:"http://localhost:8080" env:"GB_URL"`
	Token   string             `env:"GB_TOKEN"`
	JSON    bool               `name:"json"`
	Server  struct{ Port int } `cmd:"" help:"Start server"`
	Migrate struct {
		Up struct{} `cmd:""`
	} `cmd:""`
	Login struct {
		Username string `default:"admin"`
		Password string `env:"GB_PASSWORD"`
	} `cmd:""`
	User struct {
		Create struct {
			Username string
			Password string `env:"GB_PASSWORD"`
			Admin    bool
			Role     string `default:"viewer"`
		} `cmd:""`
	} `cmd:""`
	Project struct {
		Add struct {
			Name          string `required:""`
			RepoURL       string `required:""`
			WebhookSecret string `required:""`
			DeployHost    string
			DeployUser    string
			DeployPath    string
			Service       string
			TargetBranch  string `default:"main"`
			BuildCommand  string `default:"make clean && make all"`
			ArtifactGlob  string `default:"*"`
		} `cmd:""`
	} `cmd:""`
	Build struct {
		Trigger struct {
			Project  string `required:""`
			Ref      string `default:"main"`
			Priority string `default:"normal"`
		} `cmd:""`
		List struct {
			Project string
			Status  string
			Limit   int `default:"20"`
		} `cmd:""`
		Cancel struct {
			ID uint `arg:""`
		} `cmd:""`
		Logs struct {
			ID   uint   `arg:""`
			Step string `arg:"" optional:""`
		} `cmd:""`
		Watch struct {
			ID uint `arg:""`
		} `cmd:""`
	} `cmd:""`
	Queue struct {
		List  struct{} `cmd:""`
		Clear struct{} `cmd:""`
	} `cmd:""`
}

type session struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh"`
	URL     string `json:"url"`
}

var sess session

func sessionPath() string {
	d, e := os.UserConfigDir()
	if e != nil {
		return ".gb-session.json"
	}
	return filepath.Join(d, "gitea-builder", "session.json")
}

func save() error {
	p := sessionPath()
	if e := os.MkdirAll(filepath.Dir(p), 0o700); e != nil {
		return e
	}
	b, _ := json.Marshal(sess)
	return os.WriteFile(p, b, 0o600)
}

var client = &http.Client{Timeout: 30 * time.Second}

func request(method, path string, body any, refresh bool) (*http.Response, error) {
	var data []byte
	var e error
	if body != nil {
		data, e = json.Marshal(body)
		if e != nil {
			return nil, e
		}
	}
	req, e := http.NewRequest(method, strings.TrimRight(cli.URL, "/")+"/api"+path, bytes.NewReader(data))
	if e != nil {
		return nil, e
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+sess.Access)
	if path == "/auth/refresh" {
		req.AddCookie(&http.Cookie{Name: "gb_refresh", Value: sess.Refresh})
	}
	transport := client
	if strings.Contains(path, "/logs/stream") {
		transport = &http.Client{}
	}
	r, e := transport.Do(req)
	if e != nil {
		return nil, e
	}
	if r.StatusCode == 401 && refresh && sess.Refresh != "" {
		r.Body.Close()
		r, e = request("POST", "/auth/refresh", nil, false)
		if e != nil {
			return nil, e
		}
		if e = storeTokens(r); e != nil {
			return nil, e
		}
		return request(method, path, body, false)
	}
	if r.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 8192))
		r.Body.Close()
		return nil, fmt.Errorf("HTTP %d: %s", r.StatusCode, b)
	}
	return r, nil
}

func storeTokens(r *http.Response) error {
	defer r.Body.Close()
	if e := json.NewDecoder(r.Body).Decode(&sess); e != nil {
		return e
	}
	for _, c := range r.Cookies() {
		if c.Name == "gb_refresh" {
			sess.Refresh = c.Value
		}
	}
	sess.URL = cli.URL
	return save()
}

func call(method, path string, body, out any) error {
	r, e := request(method, path, body, true)
	if e != nil {
		return e
	}
	defer r.Body.Close()
	if r.StatusCode == 204 {
		return nil
	}
	if out != nil {
		return json.NewDecoder(r.Body).Decode(out)
	}
	var v any
	if e = json.NewDecoder(r.Body).Decode(&v); e != nil {
		return e
	}
	return printJSON(v)
}

func printJSON(v any) error {
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

func promptPassword(s string) (string, error) {
	if s != "" {
		return s, nil
	}
	fmt.Fprint(os.Stderr, "Password: ")
	b, e := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	return string(b), e
}

func list(path string) error {
	var out struct {
		Items []storage.Build `json:"items"`
	}
	if e := call("GET", path, nil, &out); e != nil {
		return e
	}
	if cli.JSON {
		return printJSON(out)
	}
	table := tablewriter.NewTable(os.Stdout, tablewriter.WithRendition(tw.Rendition{
		Borders: tw.BorderNone,
	}))
	table.Header("ID", "PROJECT", "REF", "STATUS", "COMMIT")
	for _, b := range out.Items {
		sha := b.CommitSHA
		if len(sha) > 10 {
			sha = sha[:10]
		}
		status := b.Status
		if term.IsTerminal(int(os.Stdout.Fd())) {
			attr := color.FgYellow
			if b.Status == "success" {
				attr = color.FgGreen
			}
			if b.Status == "failed" {
				attr = color.FgRed
			}
			status = color.New(attr).Sprint(status)
		}
		if err := table.Append([]string{fmt.Sprint(b.ID), b.Project.Name, b.Ref, status, sha}); err != nil {
			return err
		}
	}
	return table.Render()
}

func logs(id uint, step string) error {
	seen := map[uint]bool{}
	offsets := map[uint]string{}
	for {
		var b storage.Build
		if e := call("GET", fmt.Sprintf("/builds/%d", id), nil, &b); e != nil {
			return e
		}
		for _, s := range b.Steps {
			if seen[s.ID] || s.Status == "pending" || (step != "" && step != s.Name) {
				continue
			}
			r, e := request("GET", fmt.Sprintf("/builds/%d/steps/%d/logs/stream?cursor=%s", id, s.ID, offsets[s.ID]), nil, true)
			if e != nil {
				return e
			}
			scanner := bufio.NewScanner(r.Body)
			scanner.Buffer(make([]byte, 65536), 1024*1024)
			done := false
			for scanner.Scan() {
				line := scanner.Text()
				if strings.HasPrefix(line, "id: ") {
					offsets[s.ID] = strings.TrimPrefix(line, "id: ")
				}
				if line == "event: done" {
					done = true
				}
				if strings.HasPrefix(line, "data: ") {
					raw := strings.TrimPrefix(line, "data: ")
					if cli.JSON {
						fmt.Println(raw)
					} else {
						var l struct {
							Line string `json:"line"`
						}
						if json.Unmarshal([]byte(raw), &l) == nil && l.Line != "" {
							fmt.Println(l.Line)
						}
					}
				}
			}
			e = scanner.Err()
			r.Body.Close()
			if e != nil {
				return e
			}
			if done {
				seen[s.ID] = true
			}
		}
		if storage.Terminal(b.Status) {
			if step != "" {
				found := false
				for _, s := range b.Steps {
					found = found || s.Name == step
				}
				if !found {
					return errors.New("unknown step")
				}
			}
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func run(command string) error {
	b, _ := os.ReadFile(sessionPath())
	_ = json.Unmarshal(b, &sess)
	if sess.URL != cli.URL {
		sess = session{}
	}
	if cli.Token != "" {
		sess.Access = cli.Token
	}
	switch command {
	case "health":
		r, e := client.Get(strings.TrimRight(cli.URL, "/") + "/readyz")
		if e != nil {
			return e
		}
		defer r.Body.Close()
		if r.StatusCode != 200 {
			return fmt.Errorf("server not ready: HTTP %d", r.StatusCode)
		}
		fmt.Println("ready")
		return nil
	case "server":
		return app.Run(cli.Config, cli.Server.Port)
	case "migrate up":
		_, db, e := app.Open(cli.Config)
		if db != nil {
			s, _ := db.DB()
			s.Close()
		}
		return e
	case "login":
		p, e := promptPassword(cli.Login.Password)
		if e != nil {
			return e
		}
		r, e := request("POST", "/auth/login", map[string]string{"username": cli.Login.Username, "password": p}, false)
		if e != nil {
			return e
		}
		if e = storeTokens(r); e != nil {
			return e
		}
		fmt.Println("Logged in")
		return nil
	case "user create":
		v := cli.User.Create
		if v.Username == "" {
			fmt.Fprint(os.Stderr, "Username: ")
			fmt.Fscanln(os.Stdin, &v.Username)
		}
		p, e := promptPassword(v.Password)
		if e != nil {
			return e
		}
		c, db, e := app.Open(cli.Config)
		if e != nil {
			return e
		}
		sql, _ := db.DB()
		defer sql.Close()
		if v.Admin {
			v.Role = "admin"
		}
		return (&auth.Service{DB: db, Config: c}).CreateUser(v.Username, p, v.Role)
	case "project add":
		p := cli.Project.Add
		return call("POST", "/projects", map[string]any{"name": p.Name, "repo_url": p.RepoURL, "webhook_secret": p.WebhookSecret, "target_branch": p.TargetBranch, "deploy_host": p.DeployHost, "deploy_user": p.DeployUser, "deploy_path": p.DeployPath, "service_name": p.Service, "build_command": p.BuildCommand, "artifact_glob": p.ArtifactGlob}, nil)
	case "build trigger":
		v := cli.Build.Trigger
		return call("POST", "/builds", map[string]string{"project": v.Project, "ref": v.Ref, "priority": v.Priority}, nil)
	case "build list":
		v := cli.Build.List
		q := url.Values{"status": {v.Status}, "limit": {fmt.Sprint(v.Limit)}}
		if v.Project != "" {
			var out struct{ Items []storage.Project }
			if e := call("GET", "/projects", nil, &out); e != nil {
				return e
			}
			found := false
			for _, p := range out.Items {
				if p.Name == v.Project {
					q.Set("project_id", fmt.Sprint(p.ID))
					found = true
				}
			}
			if !found {
				return errors.New("project not found")
			}
		}
		return list("/builds?" + q.Encode())
	case "build cancel <id>":
		return call("POST", fmt.Sprintf("/builds/%d/cancel", cli.Build.Cancel.ID), nil, nil)
	case "build logs <id>", "build logs <id> <step>":
		return logs(cli.Build.Logs.ID, cli.Build.Logs.Step)
	case "build watch <id>":
		for {
			var b storage.Build
			if e := call("GET", fmt.Sprintf("/builds/%d", cli.Build.Watch.ID), nil, &b); e != nil {
				return e
			}
			if cli.JSON {
				printJSON(b)
			} else {
				if term.IsTerminal(int(os.Stdout.Fd())) {
					fmt.Print("\033[H\033[2J")
				}
				fmt.Printf("Build #%d %s — %s\n", b.ID, b.Project.Name, b.Status)
				for _, s := range b.Steps {
					fmt.Printf("  %-16s %s\n", s.Name, s.Status)
				}
			}
			if storage.Terminal(b.Status) {
				if b.Status != "success" {
					return fmt.Errorf("build %s: %s", b.Status, b.CancelReason)
				}
				return nil
			}
			time.Sleep(time.Second)
		}
	case "queue list":
		return list("/queue")
	case "queue clear":
		return call("DELETE", "/queue", nil, nil)
	}
	return fmt.Errorf("unknown command: %s", command)
}

func main() {
	ctx := kong.Parse(&cli)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	if ctx.Command() != "server" {
		go func() { <-signals; os.Exit(130) }()
	}
	if e := run(ctx.Command()); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
