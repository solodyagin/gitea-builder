package api

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"gorm.io/gorm"

	"gitea-builder/internal/auth"
	"gitea-builder/internal/config"
	"gitea-builder/internal/queue"
	"gitea-builder/internal/storage"
)

type API struct {
	DB        *gorm.DB
	Config    *config.Config
	Auth      *auth.Service
	Queue     *queue.Queue
	Ping      func(context.Context) error
	Hub       *Hub
	streams   sync.Map
	metrics   *prometheus.CounterVec
	usersMu   sync.Mutex
	serversMu sync.Mutex
}

func New(db *gorm.DB, c *config.Config, q *queue.Queue, ping func(context.Context) error) *API {
	return &API{DB: db, Config: c, Auth: &auth.Service{DB: db, Config: c}, Queue: q, Ping: ping, Hub: NewHub()}
}
func fail(c *gin.Context, code int, msg string) { c.AbortWithStatusJSON(code, gin.H{"error": msg}) }
func id(c *gin.Context, key string) (uint, bool) {
	v, e := strconv.ParseUint(c.Param(key), 10, 32)
	if e != nil || v == 0 {
		fail(c, 400, "invalid ID")
		return 0, false
	}
	return uint(v), true
}

func (a *API) Router(web fs.FS) *gin.Engine {
	r := gin.New()
	r.SetTrustedProxies(nil)
	r.Use(gin.Recovery(), func(c *gin.Context) {
		start := time.Now()
		rid := auth.Random()[:24]
		c.Header("X-Request-ID", rid)
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Referrer-Policy", "no-referrer")
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2*1024*1024)
		c.Next()
		slog.Info("http", "request_id", rid, "method", c.Request.Method, "path", c.Request.URL.Path, "status", c.Writer.Status(), "duration", time.Since(start))
	}, a.cors())
	registry := prometheus.NewRegistry()
	a.metrics = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "webhook_requests_total", Help: "Webhook requests by result"}, []string{"result"})
	registry.MustRegister(a.metrics)
	for _, status := range []string{"pending", "running", "success", "failed", "cancelled", "cancel_requested"} {
		status := status
		registry.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{Name: "builds_total", Help: "Build transitions by status", ConstLabels: prometheus.Labels{"status": status}}, func() float64 {
			var n int64
			kind := status
			if status == "pending" {
				kind = "queued"
			}
			a.DB.Model(&storage.BuildEvent{}).Where("event_type = ?", kind).Count(&n)
			return float64(n)
		}))
	}
	for name, status := range map[string]string{"queue_length": "pending", "active_workers": "running"} {
		status := status
		registry.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: name, Help: name}, func() float64 {
			var n int64
			a.DB.Model(&storage.Build{}).Where("status = ?", status).Count(&n)
			return float64(n)
		}))
	}
	registry.MustRegister(&durationCollector{DB: a.DB})
	r.GET("/metrics", gin.WrapH(promhttp.HandlerFor(registry, promhttp.HandlerOpts{})))
	r.GET("/healthz", func(c *gin.Context) { c.JSON(200, gin.H{"status": "ok"}) })
	r.GET("/readyz", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		db, e := a.DB.DB()
		if e == nil {
			e = db.PingContext(ctx)
		}
		if e == nil && a.Ping != nil {
			e = a.Ping(ctx)
		}
		if e != nil {
			fail(c, 503, "dependency unavailable")
			return
		}
		c.JSON(200, gin.H{"status": "ready"})
	})
	r.POST("/api/auth/login", rateLimit(5), a.login)
	r.POST("/api/auth/refresh", a.sameOrigin, a.refresh)
	r.POST("/api/webhook/:project_id", rateLimit(10), a.webhook)
	api := r.Group("/api", a.jwt)
	api.POST("/auth/logout", a.logout)
	api.GET("/me", func(c *gin.Context) { c.JSON(200, c.MustGet("user")) })
	api.POST("/me/password", a.password)
	api.GET("/users", role("admin"), a.users)
	api.POST("/users", role("admin"), a.createUser)
	api.PATCH("/users/:id", role("admin"), a.updateUser)
	api.GET("/deploy-servers", a.deployServers)
	api.POST("/deploy-servers", role("admin"), a.saveDeployServer)
	api.PATCH("/deploy-servers/:id", role("admin"), a.saveDeployServer)
	api.DELETE("/deploy-servers/:id", role("admin"), a.deleteDeployServer)
	api.GET("/projects", a.projects)
	api.POST("/projects", a.saveProject)
	api.PATCH("/projects/:id", a.saveProject)
	api.DELETE("/projects/:id", a.deleteProject)
	api.GET("/builds", a.builds)
	api.POST("/builds", a.trigger)
	api.GET("/builds/stream", a.buildStream)
	api.GET("/builds/:id", a.build)
	api.POST("/builds/:id/cancel", a.cancel)
	api.POST("/builds/:id/retry", a.retry)
	api.GET("/builds/:id/steps/:step_id/logs", a.logs)
	api.GET("/builds/:id/steps/:step_id/logs/stream", a.logStream)
	api.GET("/queue", a.queueList)
	api.DELETE("/queue", a.queueClear)
	if web != nil {
		server := http.FileServer(http.FS(web))
		r.NoRoute(func(c *gin.Context) {
			if strings.HasPrefix(c.Request.URL.Path, "/api/") {
				fail(c, 404, "not found")
				return
			}
			if c.Request.Method != "GET" && c.Request.Method != "HEAD" {
				fail(c, 405, "method not allowed")
				return
			}
			p := strings.TrimPrefix(c.Request.URL.Path, "/")
			if p == "" {
				p = "index.html"
			}
			if _, e := fs.Stat(web, p); e != nil {
				b, e := fs.ReadFile(web, "index.html")
				if e != nil {
					fail(c, 503, "build frontend first")
					return
				}
				c.Data(200, "text/html; charset=utf-8", b)
				return
			}
			server.ServeHTTP(c.Writer, c.Request)
		})
	}
	return r
}

func (a *API) allowedOrigin(c *gin.Context) bool {
	o := c.GetHeader("Origin")
	if o == "" {
		return true
	}
	u, e := url.Parse(o)
	if e == nil && u.Host == c.Request.Host {
		return true
	}
	for _, v := range a.Config.Server.CORSOrigins {
		if o == v {
			return true
		}
	}
	return false
}

func (a *API) sameOrigin(c *gin.Context) {
	if !a.allowedOrigin(c) {
		fail(c, 403, "origin denied")
		return
	}
	c.Next()
}

func (a *API) cors() gin.HandlerFunc {
	return func(c *gin.Context) {
		o := c.GetHeader("Origin")
		if o != "" && a.allowedOrigin(c) {
			c.Header("Access-Control-Allow-Origin", o)
			c.Header("Vary", "Origin")
			c.Header("Access-Control-Allow-Credentials", "true")
			c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type")
			c.Header("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
		}
		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(204)
			return
		}
		c.Next()
	}
}

func (a *API) jwt(c *gin.Context) {
	raw := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
	if raw == "" && strings.HasSuffix(c.Request.URL.Path, "/stream") {
		raw = c.Query("token")
	}
	cl, e := a.Auth.Parse(raw, "access")
	if e != nil {
		fail(c, 401, "unauthorized")
		return
	}
	var user storage.User
	if a.DB.First(&user, cl.UserID).Error != nil {
		fail(c, 401, "unknown user")
		return
	}
	c.Set("claims", cl)
	c.Set("user", user)
	c.Next()
}

func role(roles ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		u := c.MustGet("user").(storage.User)
		for _, r := range roles {
			if u.Role == r {
				c.Next()
				return
			}
		}
		fail(c, 403, "insufficient role")
	}
}

type rateEntry struct {
	at time.Time
	n  int
}

func rateLimit(max int) gin.HandlerFunc {
	var mu sync.Mutex
	entries := map[string]rateEntry{}
	return func(c *gin.Context) {
		mu.Lock()
		now := time.Now()
		ip := c.ClientIP()
		v := entries[ip]
		if now.Sub(v.at) > time.Minute {
			v = rateEntry{at: now}
		}
		v.n++
		entries[ip] = v
		if len(entries) > 10000 {
			for k, v := range entries {
				if now.Sub(v.at) > time.Minute {
					delete(entries, k)
				}
			}
		}
		mu.Unlock()
		if v.n > max {
			c.Header("Retry-After", "60")
			fail(c, 429, "rate limit exceeded")
			return
		}
		c.Next()
	}
}

func dbError(c *gin.Context, e error) {
	if errors.Is(e, gorm.ErrRecordNotFound) {
		fail(c, 404, "not found")
	} else {
		slog.Error("database operation failed", "error", e)
		fail(c, 500, "database operation failed")
	}
}

func parseLimit(c *gin.Context, def, max int) int {
	n, e := strconv.Atoi(c.Query("limit"))
	if e != nil || n < 1 {
		return def
	}
	if n > max {
		return max
	}
	return n
}
