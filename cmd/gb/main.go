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
		Zitadel  bool   `help:"Sign in using Zitadel Device Flow"`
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
			TargetBranch  string `default:"main"`
			BuildCommand  string `default:"make clean && make all"`
			ArtifactGlob  string `default:"*"`
			DeployTargets string `default:"[]" help:"SSH deployment targets as a JSON array"`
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

// sessionPath возвращает путь к файлу локальной CLI-сессии.
func sessionPath() string {
	configDir, operationErr := os.UserConfigDir()
	if operationErr != nil {
		return ".gb-session.json"
	}
	return filepath.Join(configDir, "gitea-builder", "session.json")
}

// save сохраняет CLI-сессию в файл, доступный только владельцу.
func save() error {
	filePath := sessionPath()
	if operationErr := os.MkdirAll(filepath.Dir(filePath), 0o700); operationErr != nil {
		return operationErr
	}
	sessionData, _ := json.Marshal(sess)
	return os.WriteFile(filePath, sessionData, 0o600)
}

var client = &http.Client{Timeout: 30 * time.Second}

// request отправляет API-запрос и при необходимости один раз обновляет токены.
func request(method, path string, body any, refresh bool) (*http.Response, error) {
	var data []byte
	var operationErr error
	if body != nil {
		data, operationErr = json.Marshal(body)
		if operationErr != nil {
			return nil, operationErr
		}
	}
	req, operationErr := http.NewRequest(method, strings.TrimRight(cli.URL, "/")+"/api"+path, bytes.NewReader(data))
	if operationErr != nil {
		return nil, operationErr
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
	response, operationErr := transport.Do(req)
	if operationErr != nil {
		return nil, operationErr
	}
	if response.StatusCode == 401 && refresh && sess.Refresh != "" {
		response.Body.Close()
		response, operationErr = request("POST", "/auth/refresh", nil, false)
		if operationErr != nil {
			return nil, operationErr
		}
		if operationErr = storeTokens(response); operationErr != nil {
			return nil, operationErr
		}
		return request(method, path, body, false)
	}
	if response.StatusCode >= 300 {
		errorBody, _ := io.ReadAll(io.LimitReader(response.Body, 8192))
		response.Body.Close()
		return nil, fmt.Errorf("HTTP %d: %s", response.StatusCode, errorBody)
	}
	return response, nil
}

// storeTokens сохраняет access-токен и refresh-cookie из ответа входа или обновления.
func storeTokens(response *http.Response) error {
	defer response.Body.Close()
	if operationErr := json.NewDecoder(response.Body).Decode(&sess); operationErr != nil {
		return operationErr
	}
	for _, cookie := range response.Cookies() {
		if cookie.Name == "gb_refresh" {
			sess.Refresh = cookie.Value
		}
	}
	sess.URL = cli.URL
	return save()
}

// call выполняет JSON-запрос и декодирует ответ либо печатает его в stdout.
func call(method, path string, body, out any) error {
	response, operationErr := request(method, path, body, true)
	if operationErr != nil {
		return operationErr
	}
	defer response.Body.Close()
	if response.StatusCode == 204 {
		return nil
	}
	if out != nil {
		return json.NewDecoder(response.Body).Decode(out)
	}
	var value any
	if operationErr = json.NewDecoder(response.Body).Decode(&value); operationErr != nil {
		return operationErr
	}
	return printJSON(value)
}

// printJSON печатает значение в читаемом JSON-формате.
func printJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

// promptPassword возвращает переданный пароль или запрашивает его без эха в терминале.
func promptPassword(password string) (string, error) {
	if password != "" {
		return password, nil
	}
	fmt.Fprint(os.Stderr, "Password: ")
	passwordBytes, operationErr := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	return string(passwordBytes), operationErr
}

// list выводит сборки в виде таблицы или JSON.
func list(path string) error {
	var out struct {
		Items []storage.Build `json:"items"`
	}
	if operationErr := call("GET", path, nil, &out); operationErr != nil {
		return operationErr
	}
	if cli.JSON {
		return printJSON(out)
	}
	table := tablewriter.NewTable(os.Stdout, tablewriter.WithRendition(tw.Rendition{
		Borders: tw.BorderNone,
	}))
	table.Header("ID", "PROJECT", "REF", "STATUS", "COMMIT")
	for _, build := range out.Items {
		sha := build.CommitSHA
		if len(sha) > 10 {
			sha = sha[:10]
		}
		status := build.Status
		if term.IsTerminal(int(os.Stdout.Fd())) {
			attr := color.FgYellow
			if build.Status == "success" {
				attr = color.FgGreen
			}
			if build.Status == "failed" {
				attr = color.FgRed
			}
			status = color.New(attr).Sprint(status)
		}
		if err := table.Append([]string{fmt.Sprint(build.ID), build.Project.Name, build.Ref, status, sha}); err != nil {
			return err
		}
	}
	return table.Render()
}

// logs читает SSE-журналы шагов до завершения сборки, сохраняя смещения при переподключении.
func logs(id uint, step string) error {
	seen := map[uint]bool{}
	offsets := map[uint]string{}
	for {
		var build storage.Build
		if operationErr := call("GET", fmt.Sprintf("/builds/%d", id), nil, &build); operationErr != nil {
			return operationErr
		}
		for _, buildStep := range build.Steps {
			if seen[buildStep.ID] || buildStep.Status == "pending" || (step != "" && step != buildStep.Name) {
				continue
			}
			response, operationErr := request("GET", fmt.Sprintf("/builds/%d/steps/%d/logs/stream?cursor=%s", id, buildStep.ID, offsets[buildStep.ID]), nil, true)
			if operationErr != nil {
				return operationErr
			}
			scanner := bufio.NewScanner(response.Body)
			scanner.Buffer(make([]byte, 65536), 1024*1024)
			done := false
			for scanner.Scan() {
				line := scanner.Text()
				if strings.HasPrefix(line, "id: ") {
					offsets[buildStep.ID] = strings.TrimPrefix(line, "id: ")
				}
				if line == "event: done" {
					done = true
				}
				if strings.HasPrefix(line, "data: ") {
					raw := strings.TrimPrefix(line, "data: ")
					if cli.JSON {
						fmt.Println(raw)
					} else {
						var logLine struct {
							Line string `json:"line"`
						}
						if json.Unmarshal([]byte(raw), &logLine) == nil && logLine.Line != "" {
							fmt.Println(logLine.Line)
						}
					}
				}
			}
			operationErr = scanner.Err()
			response.Body.Close()
			if operationErr != nil {
				return operationErr
			}
			if done {
				seen[buildStep.ID] = true
			}
		}
		if storage.Terminal(build.Status) {
			if step != "" {
				found := false
				for _, buildStep := range build.Steps {
					found = found || buildStep.Name == step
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

// run загружает CLI-сессию и выполняет выбранную команду.
func run(command string) error {
	sessionData, _ := os.ReadFile(sessionPath())
	_ = json.Unmarshal(sessionData, &sess)
	if sess.URL != cli.URL {
		sess = session{}
	}
	if cli.Token != "" {
		sess.Access = cli.Token
	}
	switch command {
	case "health":
		response, operationErr := client.Get(strings.TrimRight(cli.URL, "/") + "/readyz")
		if operationErr != nil {
			return operationErr
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			return fmt.Errorf("server not ready: HTTP %d", response.StatusCode)
		}
		fmt.Println("ready")
		return nil
	case "server":
		return app.Run(cli.Config, cli.Server.Port)
	case "migrate up":
		_, db, operationErr := app.Open(cli.Config)
		if db != nil {
			sqlDB, _ := db.DB()
			sqlDB.Close()
		}
		return operationErr
	case "login":
		if cli.Login.Zitadel {
			return deviceLogin()
		}
		password, operationErr := promptPassword(cli.Login.Password)
		if operationErr != nil {
			return operationErr
		}
		response, operationErr := request("POST", "/auth/login", map[string]string{"username": cli.Login.Username, "password": password}, false)
		if operationErr != nil {
			return operationErr
		}
		if operationErr = storeTokens(response); operationErr != nil {
			return operationErr
		}
		fmt.Println("Logged in")
		return nil
	case "user create":
		options := cli.User.Create
		if options.Username == "" {
			fmt.Fprint(os.Stderr, "Username: ")
			fmt.Fscanln(os.Stdin, &options.Username)
		}
		password, operationErr := promptPassword(options.Password)
		if operationErr != nil {
			return operationErr
		}
		configuration, db, operationErr := app.Open(cli.Config)
		if operationErr != nil {
			return operationErr
		}
		sqlDB, _ := db.DB()
		defer sqlDB.Close()
		if options.Admin {
			options.Role = "admin"
		}
		return (&auth.Service{DB: db, Config: configuration}).CreateUser(options.Username, password, options.Role)
	case "project add":
		project := cli.Project.Add
		var targets []storage.DeployTarget
		if err := json.Unmarshal([]byte(project.DeployTargets), &targets); err != nil {
			return fmt.Errorf("invalid deployment targets: %w", err)
		}
		return call("POST", "/projects", map[string]any{"name": project.Name, "repo_url": project.RepoURL, "webhook_secret": project.WebhookSecret, "target_branch": project.TargetBranch, "deploy_targets": targets, "build_command": project.BuildCommand, "artifact_glob": project.ArtifactGlob}, nil)
	case "build trigger":
		options := cli.Build.Trigger
		return call("POST", "/builds", map[string]string{"project": options.Project, "ref": options.Ref, "priority": options.Priority}, nil)
	case "build list":
		options := cli.Build.List
		query := url.Values{"status": {options.Status}, "limit": {fmt.Sprint(options.Limit)}}
		if options.Project != "" {
			var out struct{ Items []storage.Project }
			if operationErr := call("GET", "/projects", nil, &out); operationErr != nil {
				return operationErr
			}
			found := false
			for _, project := range out.Items {
				if project.Name == options.Project {
					query.Set("project_id", fmt.Sprint(project.ID))
					found = true
				}
			}
			if !found {
				return errors.New("project not found")
			}
		}
		return list("/builds?" + query.Encode())
	case "build cancel <id>":
		return call("POST", fmt.Sprintf("/builds/%d/cancel", cli.Build.Cancel.ID), nil, nil)
	case "build logs <id>", "build logs <id> <step>":
		return logs(cli.Build.Logs.ID, cli.Build.Logs.Step)
	case "build watch <id>":
		for {
			var build storage.Build
			if operationErr := call("GET", fmt.Sprintf("/builds/%d", cli.Build.Watch.ID), nil, &build); operationErr != nil {
				return operationErr
			}
			if cli.JSON {
				printJSON(build)
			} else {
				if term.IsTerminal(int(os.Stdout.Fd())) {
					fmt.Print("\033[H\033[2J")
				}
				fmt.Printf("Build #%d %s — %s\n", build.ID, build.Project.Name, build.Status)
				for _, step := range build.Steps {
					fmt.Printf("  %-16s %s\n", step.Name, step.Status)
				}
			}
			if storage.Terminal(build.Status) {
				if build.Status != "success" {
					return fmt.Errorf("build %s: %s", build.Status, build.CancelReason)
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

// main разбирает аргументы CLI и устанавливает обработку сигналов.
func main() {
	ctx := kong.Parse(&cli)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	if ctx.Command() != "server" {
		go func() { <-signals; os.Exit(130) }()
	}
	if operationErr := run(ctx.Command()); operationErr != nil {
		fmt.Fprintln(os.Stderr, operationErr)
		os.Exit(1)
	}
}
