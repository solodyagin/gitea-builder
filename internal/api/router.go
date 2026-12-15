package api

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"gorm.io/gorm"

	"gitea-builder/internal/auth"
	"gitea-builder/internal/buildinfo"
	"gitea-builder/internal/config"
	"gitea-builder/internal/queue"
	"gitea-builder/internal/retention"
	"gitea-builder/internal/storage"
	"gitea-builder/internal/updates"
)

type API struct {
	Cache interface {
		Clear(context.Context, uint) error
	}
	Storage    *retention.Manager
	DB         *gorm.DB
	Config     *config.Config
	DeviceFlow *auth.DeviceFlow
	Auth       *auth.Service
	Queue      *queue.Queue
	Ping       func(context.Context) error
	Hub        *Hub
	streams    sync.Map
	metrics    *prometheus.CounterVec
	usersMu    sync.Mutex
	serversMu  sync.Mutex
}

// New связывает API, очередь, обслуживание файлов и канал уведомлений о сборках.
func New(db *gorm.DB, configuration *config.Config, buildQueue *queue.Queue, ping func(context.Context) error) *API {
	serverAPI := &API{Storage: retention.New(db, configuration, buildQueue.Assets), DeviceFlow: auth.NewDeviceFlow(configuration.Zitadel), DB: db, Config: configuration, Auth: &auth.Service{DB: db, Config: configuration}, Queue: buildQueue, Ping: ping, Hub: NewHub()}
	buildQueue.Updates = &updates.Service{DB: db, Config: configuration}
	serverAPI.Storage.Changed = serverAPI.Hub.Publish
	return serverAPI
}

// fail прерывает запрос и возвращает ошибку в едином JSON-формате.
func fail(requestContext *gin.Context, code int, msg string) {
	requestContext.AbortWithStatusJSON(code, gin.H{"error": msg})
}

// id читает положительный числовой идентификатор из параметра маршрута.
func id(requestContext *gin.Context, key string) (uint, bool) {
	parsedID, err := strconv.ParseUint(requestContext.Param(key), 10, 32)
	if err != nil || parsedID == 0 {
		fail(requestContext, 400, "invalid ID")
		return 0, false
	}
	return uint(parsedID), true
}

// Router настраивает маршруты, доверенные прокси, защитные middleware, метрики и раздачу SPA;
// некорректный список прокси, переданный в обход config.Load, прерывает запуск.
func (serverAPI *API) Router(web fs.FS) *gin.Engine {
	router := gin.New()
	if err := router.SetTrustedProxies(serverAPI.Config.Server.TrustedProxies); err != nil {
		panic("invalid server.trusted_proxies: expected IP addresses or CIDR networks")
	}
	metricsHandler, metricsMiddleware := serverAPI.setupMetrics()
	// Метрики оборачивают Recovery, чтобы учитывать HTTP 500 после перехваченной паники.
	router.Use(metricsMiddleware, gin.Recovery(), func(requestContext *gin.Context) {
		start := time.Now()
		requestID := auth.Random()[:24]
		requestContext.Header("X-Request-ID", requestID)
		requestContext.Header("X-Content-Type-Options", "nosniff")
		requestContext.Header("Referrer-Policy", "no-referrer")
		requestContext.Request.Body = http.MaxBytesReader(requestContext.Writer, requestContext.Request.Body, 2*1024*1024)
		requestContext.Next()
		slog.Info("http", "request_id", requestID, "method", requestContext.Request.Method, "path", requestContext.Request.URL.Path, "status", requestContext.Writer.Status(), "duration", time.Since(start))
	}, serverAPI.cors())
	router.GET("/metrics", gin.WrapH(metricsHandler))
	router.GET("/healthz", func(requestContext *gin.Context) { requestContext.JSON(200, gin.H{"status": "ok"}) })
	router.GET("/readyz", func(requestContext *gin.Context) {
		ctx, cancel := context.WithTimeout(requestContext.Request.Context(), 2*time.Second)
		defer cancel()
		db, operationErr := serverAPI.DB.DB()
		if operationErr == nil {
			operationErr = db.PingContext(ctx)
		}
		if operationErr == nil && serverAPI.Ping != nil {
			operationErr = serverAPI.Ping(ctx)
		}
		if operationErr != nil {
			fail(requestContext, 503, "dependency unavailable")
			return
		}
		requestContext.JSON(200, gin.H{"status": "ready"})
	})
	router.GET("/api/auth/providers", serverAPI.authProviders)
	router.POST("/api/auth/zitadel/device", serverAPI.sameOrigin, serverAPI.authRateLimit(5, "zitadel"), serverAPI.deviceStart)
	router.POST("/api/auth/zitadel/token", serverAPI.sameOrigin, serverAPI.authRateLimit(60, "zitadel"), serverAPI.devicePoll)
	router.POST("/api/auth/login", serverAPI.authRateLimit(5, "password"), serverAPI.login)
	router.POST("/api/auth/refresh", serverAPI.sameOrigin, serverAPI.refresh)
	router.POST("/api/webhook/:project_id", rateLimit(10), serverAPI.webhook)
	router.POST("/api/email/confirm", serverAPI.sameOrigin, serverAPI.publicEmailAudit(), rateLimit(10), serverAPI.confirmEmail)
	router.POST("/api/email/unsubscribe", serverAPI.sameOrigin, serverAPI.publicEmailAudit(), rateLimit(10), serverAPI.unsubscribeEmail)
	router.GET("/api/projects/:id/artifacts/latest", serverAPI.latestArtifact)
	router.HEAD("/api/projects/:id/artifacts/latest", serverAPI.latestArtifact)
	for _, method := range []string{"GET", "HEAD"} {
		router.Handle(method, "/api/projects/:id/updates/:platform/latest.manifest.json", serverAPI.publicUpdate)
		router.Handle(method, "/api/projects/:id/updates/:platform/latest.manifest.json.ed25519", serverAPI.publicUpdate)
		router.Handle(method, "/api/projects/:id/updates/:platform/binaries/:sha256", serverAPI.publicUpdate)
	}
	api := router.Group("/api", serverAPI.jwt, serverAPI.auditActions())
	api.GET("/version", func(requestContext *gin.Context) {
		requestContext.Header("Cache-Control", "no-store")
		requestContext.JSON(http.StatusOK, gin.H{"version": buildinfo.Version()})
	})
	api.POST("/auth/logout", serverAPI.logout)
	api.GET("/me", func(requestContext *gin.Context) { requestContext.JSON(200, requestContext.MustGet("user")) })
	api.POST("/me/password", serverAPI.password)
	api.PUT("/me/theme", serverAPI.saveTheme)
	api.GET("/me/notifications", serverAPI.personalProfile)
	api.PUT("/me/notifications", serverAPI.savePersonalProfile)
	api.POST("/me/email", rateLimit(5), serverAPI.requestEmail)
	api.GET("/projects/:id/email-subscription", serverAPI.projectEmail)
	api.PUT("/projects/:id/email-subscription", serverAPI.saveProjectEmail)
	api.GET("/storage", role("admin"), serverAPI.storageUsage)
	api.POST("/storage/cleanup", role("admin"), serverAPI.cleanupStorage)
	api.PATCH("/releases/:id", serverAPI.pinRelease)
	api.GET("/auth-events", role("admin"), serverAPI.authEvents)
	api.GET("/audit-events", role("admin"), serverAPI.auditEvents)
	api.GET("/users", role("admin"), serverAPI.users)
	api.POST("/users", role("admin"), serverAPI.createUser)
	api.PATCH("/users/:id", role("admin"), serverAPI.updateUser)
	api.DELETE("/users/:id", role("admin"), serverAPI.deleteUser)
	api.GET("/deploy-servers", serverAPI.deployServers)
	api.POST("/deploy-servers/test", role("admin"), serverAPI.testDeployServer)
	api.POST("/deploy-servers/:id/test", role("admin"), serverAPI.testDeployServer)
	api.POST("/deploy-servers", role("admin"), serverAPI.saveDeployServer)
	api.PATCH("/deploy-servers/:id", role("admin"), serverAPI.saveDeployServer)
	api.DELETE("/deploy-servers/:id", role("admin"), serverAPI.deleteDeployServer)
	api.GET("/projects/:id/update-publication", serverAPI.updatePublication)
	api.PUT("/projects/:id/update-publication", serverAPI.saveUpdatePublication)
	api.POST("/projects/:id/update-publication/key", role("admin"), serverAPI.updatePublicationKey)
	api.GET("/projects/:id/update-publication/public-key", serverAPI.updatePublicKey)
	api.GET("/projects/:id/publication", serverAPI.publication)
	api.PUT("/projects/:id/publication", serverAPI.savePublication)
	api.POST("/projects/:id/publication/token", serverAPI.publicationToken)
	api.DELETE("/projects/:id/publication/token", serverAPI.publicationToken)
	api.GET("/projects/:id/releases", serverAPI.releases)
	api.GET("/projects/:id/notifications", serverAPI.notificationRules)
	api.PUT("/projects/:id/notifications", serverAPI.saveNotificationRules)
	api.POST("/projects/:id/notifications/test", rateLimit(5), serverAPI.testNotification)
	api.GET("/projects/:id/notifications/deliveries", serverAPI.notificationDeliveries)
	api.POST("/releases/:id/rollback", serverAPI.rollbackRelease)
	api.POST("/releases/:id/promote", serverAPI.promoteRelease)
	api.GET("/projects", serverAPI.projects)
	api.POST("/projects", serverAPI.saveProject)
	api.PATCH("/projects/:id", serverAPI.saveProject)
	api.DELETE("/projects/:id", serverAPI.deleteProject)
	api.DELETE("/projects/:id/cache", serverAPI.clearProjectCache)
	api.GET("/builds", serverAPI.builds)
	api.POST("/builds", serverAPI.trigger)
	api.GET("/builds/stream", serverAPI.buildStream)
	api.GET("/builds/:id", serverAPI.build)
	api.GET("/builds/:id/artifacts", serverAPI.buildArtifacts)
	api.GET("/builds/:id/artifacts/download", serverAPI.buildArtifacts)
	api.GET("/builds/:id/artifacts/archive", serverAPI.buildArtifacts)
	api.POST("/builds/:id/cancel", serverAPI.cancel)
	api.POST("/builds/:id/retry", serverAPI.retry)
	api.GET("/builds/:id/steps/:step_id/logs", serverAPI.logs)
	api.GET("/builds/:id/steps/:step_id/logs/stream", serverAPI.logStream)
	api.GET("/queue", serverAPI.queueList)
	api.DELETE("/queue", serverAPI.queueClear)
	if web != nil {
		server := http.FileServer(http.FS(web))
		router.NoRoute(func(requestContext *gin.Context) {
			if strings.HasPrefix(requestContext.Request.URL.Path, "/api/") {
				fail(requestContext, 404, "not found")
				return
			}
			if requestContext.Request.Method != "GET" && requestContext.Request.Method != "HEAD" {
				fail(requestContext, 405, "method not allowed")
				return
			}
			assetPath := strings.TrimPrefix(requestContext.Request.URL.Path, "/")
			if assetPath == "" {
				assetPath = "index.html"
			}
			if assetPath == "sw.js" || assetPath == "manifest.webmanifest" || strings.HasSuffix(assetPath, ".html") {
				requestContext.Header("Cache-Control", "no-cache")
			}
			if _, operationErr := fs.Stat(web, assetPath); operationErr != nil {
				if assetPath == "sw.js" || assetPath == "manifest.webmanifest" || strings.HasPrefix(assetPath, "icons/") {
					fail(requestContext, http.StatusNotFound, "not found")
					return
				}
				requestContext.Header("Cache-Control", "no-cache")
				indexHTML, operationErr := fs.ReadFile(web, "index.html")
				if operationErr != nil {
					fail(requestContext, 503, "build frontend first")
					return
				}
				requestContext.Data(200, "text/html; charset=utf-8", indexHTML)
				return
			}
			switch path.Ext(assetPath) {
			case ".webmanifest":
				requestContext.Header("Content-Type", "application/manifest+json")
			case ".js":
				requestContext.Header("Content-Type", "text/javascript; charset=utf-8")
			}
			server.ServeHTTP(requestContext.Writer, requestContext.Request)
		})
	}
	return router
}

// allowedOrigin разрешает запросы без Origin, с текущего хоста или из списка CORS.
func (serverAPI *API) allowedOrigin(requestContext *gin.Context) bool {
	origin := requestContext.GetHeader("Origin")
	if origin == "" {
		return true
	}
	originURL, err := url.Parse(origin)
	if err == nil && originURL.Host == requestContext.Request.Host {
		return true
	}
	for _, allowedOrigin := range serverAPI.Config.Server.CORSOrigins {
		if origin == allowedOrigin {
			return true
		}
	}
	return false
}

// sameOrigin отклоняет запросы с недопустимым Origin.
func (serverAPI *API) sameOrigin(requestContext *gin.Context) {
	if !serverAPI.allowedOrigin(requestContext) {
		fail(requestContext, 403, "origin denied")
		return
	}
	requestContext.Next()
}

// cors добавляет CORS-заголовки для разрешённых источников и обрабатывает preflight.
func (serverAPI *API) cors() gin.HandlerFunc {
	return func(requestContext *gin.Context) {
		origin := requestContext.GetHeader("Origin")
		if origin != "" && serverAPI.allowedOrigin(requestContext) {
			requestContext.Header("Access-Control-Allow-Origin", origin)
			requestContext.Header("Vary", "Origin")
			requestContext.Header("Access-Control-Allow-Credentials", "true")
			requestContext.Header("Access-Control-Allow-Headers", "Authorization, Content-Type")
			requestContext.Header("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
		}
		if requestContext.Request.Method == "OPTIONS" {
			requestContext.AbortWithStatus(204)
			return
		}
		requestContext.Next()
	}
}

// jwt проверяет access-токен и помещает пользователя и claims в контекст запроса.
func (serverAPI *API) jwt(requestContext *gin.Context) {
	raw := strings.TrimPrefix(requestContext.GetHeader("Authorization"), "Bearer ")
	if raw == "" && strings.HasSuffix(requestContext.Request.URL.Path, "/stream") {
		raw = requestContext.Query("token")
	}
	claims, err := serverAPI.Auth.Parse(raw, "access")
	if err != nil {
		fail(requestContext, 401, "unauthorized")
		return
	}
	var user storage.User
	if serverAPI.DB.First(&user, claims.UserID).Error != nil {
		fail(requestContext, 401, "unknown user")
		return
	}
	requestContext.Set("claims", claims)
	requestContext.Set("user", user)
	requestContext.Next()
}

// role создаёт middleware проверки допустимых ролей пользователя.
func role(roles ...string) gin.HandlerFunc {
	return func(requestContext *gin.Context) {
		user := requestContext.MustGet("user").(storage.User)
		for _, allowedRole := range roles {
			if user.Role == allowedRole {
				requestContext.Next()
				return
			}
		}
		fail(requestContext, 403, "insufficient role")
	}
}

type rateEntry struct {
	windowStart  time.Time
	requestCount int
}

// rateLimit ограничивает число запросов с одного IP за минуту.
func rateLimit(maxRequests int) gin.HandlerFunc {
	var mu sync.Mutex
	entries := map[string]rateEntry{}
	return func(requestContext *gin.Context) {
		mu.Lock()
		now := time.Now()
		ip := requestContext.ClientIP()
		entry := entries[ip]
		if now.Sub(entry.windowStart) > time.Minute {
			entry = rateEntry{windowStart: now}
		}
		entry.requestCount++
		entries[ip] = entry
		if len(entries) > 10000 {
			for clientIP, entry := range entries {
				if now.Sub(entry.windowStart) > time.Minute {
					delete(entries, clientIP)
				}
			}
		}
		mu.Unlock()
		if entry.requestCount > maxRequests {
			requestContext.Header("Retry-After", "60")
			fail(requestContext, 429, "rate limit exceeded")
			return
		}
		requestContext.Next()
	}
}

// dbError возвращает безопасный HTTP-ответ для ошибки базы данных.
func dbError(requestContext *gin.Context, err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		fail(requestContext, 404, "not found")
	} else {
		slog.Error("database operation failed", "error", err)
		fail(requestContext, 500, "database operation failed")
	}
}

// parseLimit читает размер страницы, применяя значение по умолчанию и верхнюю границу.
func parseLimit(requestContext *gin.Context, defaultLimit, maxLimit int) int {
	limit, err := strconv.Atoi(requestContext.Query("limit"))
	if err != nil || limit < 1 {
		return defaultLimit
	}
	if limit > maxLimit {
		return maxLimit
	}
	return limit
}
