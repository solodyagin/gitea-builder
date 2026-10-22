package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gorm.io/gorm"

	"gitea-builder/internal/api"
	"gitea-builder/internal/auth"
	"gitea-builder/internal/builder"
	"gitea-builder/internal/config"
	logging "gitea-builder/internal/log"
	"gitea-builder/internal/migrations"
	"gitea-builder/internal/queue"
	"gitea-builder/internal/storage"
	"gitea-builder/web"
)

func Open(path string) (*config.Config, *gorm.DB, error) {
	c, e := config.Load(path)
	if e != nil {
		return nil, nil, e
	}
	logging.Setup(c.Logging.Level, c.Logging.Format)
	db, e := storage.Open(c.Database.Driver, c.Database.DSN)
	if e != nil {
		return nil, nil, e
	}
	if e = migrations.Up(db, c.Database.Driver); e != nil {
		return nil, nil, e
	}
	return c, db, nil
}

func Run(path string, port int) error {
	c, db, e := Open(path)
	if e != nil {
		return e
	}
	sql, _ := db.DB()
	defer sql.Close()
	if port != 0 {
		c.Server.Port = port
	}
	a := &auth.Service{DB: db, Config: c}
	if e = a.Bootstrap(); e != nil {
		return e
	}
	runner, e := builder.New(db, c)
	if e != nil {
		return e
	}
	defer runner.Client.Close()
	q := queue.New(db, runner, c.Queue.MaxConcurrent, c.Queue.TaskTimeout, c.Queue.DedupeStrategy)
	serverAPI := api.New(db, c, q, runner.Ping)
	q.OnChange = serverAPI.Hub.Publish
	runner.Changed = serverAPI.Hub.Publish
	if e = q.Recover(); e != nil {
		return e
	}
	q.Start()
	srv := &http.Server{Addr: fmt.Sprintf("%s:%d", c.Server.Host, c.Server.Port), Handler: serverAPI.Router(web.Files()), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 64 * 1024}
	errs := make(chan error, 1)
	go func() { slog.Info("server listening", "address", srv.Addr); errs <- srv.ListenAndServe() }()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case <-ctx.Done():
	case e = <-errs:
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	q.Shutdown(shutdown)
	httpCtx, httpCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer httpCancel()
	srv.Shutdown(httpCtx)
	srv.Close()
	if e == http.ErrServerClosed {
		return nil
	}
	return e
}
