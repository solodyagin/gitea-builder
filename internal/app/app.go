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
	"gitea-builder/internal/gitea"
	logging "gitea-builder/internal/log"
	"gitea-builder/internal/migrations"
	"gitea-builder/internal/notifications"
	"gitea-builder/internal/queue"
	"gitea-builder/internal/storage"
	"gitea-builder/web"
)

// Open загружает конфигурацию, настраивает логирование и применяет миграции базы данных.
func Open(path string) (*config.Config, *gorm.DB, error) {
	configuration, err := config.Load(path)
	if err != nil {
		return nil, nil, err
	}

	logging.Setup(configuration.Logging.Level, configuration.Logging.Format)

	db, err := storage.Open(configuration.Database.Driver, configuration.Database.DSN)
	if err != nil {
		return nil, nil, err
	}

	if err := auth.CheckLocalAdministrator(db); err != nil {
		connection, _ := db.DB()
		_ = connection.Close()
		return nil, nil, err
	}

	if err := migrations.Up(db, configuration.Database.Driver); err != nil {
		return nil, nil, err
	}

	return configuration, db, nil
}

// Run запускает API, очередь и обслуживание файлов; при остановке завершает обслуживание до закрытия БД.
func Run(path string, port int) error {
	configuration, db, err := Open(path)
	if err != nil {
		return err
	}

	sqlDB, _ := db.DB()
	defer sqlDB.Close()

	if port != 0 {
		configuration.Server.Port = port
	}

	authService := &auth.Service{
		DB:     db,
		Config: configuration,
	}
	if err := authService.Bootstrap(); err != nil {
		return err
	}

	if err := authService.PrepareIdentities(); err != nil {
		return err
	}

	runner, err := builder.New(db, configuration)
	if err != nil {
		return err
	}
	defer runner.Client.Close()

	buildQueue := queue.New(db, runner, configuration.Queue.MaxConcurrent, configuration.Queue.TaskTimeout, configuration.Queue.DedupeStrategy)
	serverAPI := api.New(db, configuration, buildQueue, runner.Ping)
	serverAPI.Cache = runner.Cache
	buildQueue.OnChange = serverAPI.Hub.Publish
	runner.Changed = serverAPI.Hub.Publish
	if err := buildQueue.Recover(); err != nil {
		return err
	}
	buildQueue.Start()
	statusContext, stopStatuses := context.WithCancel(context.Background())
	statusDone := make(chan struct{})
	go func() { defer close(statusDone); gitea.New(db, configuration.Gitea).Run(statusContext) }()
	defer func() { stopStatuses(); <-statusDone }()
	notificationContext, stopNotifications := context.WithCancel(context.Background())
	notificationDone := make(chan struct{})
	go func() {
		defer close(notificationDone)
		notifications.New(db, configuration.Notifications, configuration.SecretKey).Run(notificationContext)
	}()
	defer func() { stopNotifications(); <-notificationDone }()
	maintenanceContext, stopMaintenance := context.WithCancel(context.Background())
	cacheDone := make(chan struct{})
	go func() { defer close(cacheDone); runner.Cache.Run(maintenanceContext) }()
	defer func() { stopMaintenance(); <-cacheDone }()
	maintenanceDone := make(chan struct{})
	go func() { defer close(maintenanceDone); serverAPI.Storage.Run(maintenanceContext) }()
	defer func() { stopMaintenance(); <-maintenanceDone }()

	httpServer := &http.Server{
		Addr:              fmt.Sprintf("%s:%d", configuration.Server.Host, configuration.Server.Port),
		Handler:           serverAPI.Router(web.Files()),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 * 1024,
	}

	serverErrors := make(chan error, 1)

	go func() {
		slog.Info("server listening", "address", httpServer.Addr)
		serverErrors <- httpServer.ListenAndServe()
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	select {
	case <-ctx.Done():
	case err = <-serverErrors:
	}

	shutdown, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stopMaintenance()
	<-maintenanceDone
	buildQueue.Shutdown(shutdown)

	httpCtx, httpCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer httpCancel()

	httpServer.Shutdown(httpCtx)

	httpServer.Close()

	if err == http.ErrServerClosed {
		return nil
	}

	return err
}
