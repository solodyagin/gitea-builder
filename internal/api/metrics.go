package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"gorm.io/gorm"

	"gitea-builder/internal/storage"
)

var (
	buildsDesc   = prometheus.NewDesc("builds_total", "Persisted build transitions by status", []string{"status"}, nil)
	queueDesc    = prometheus.NewDesc("queue_length", "Builds waiting to run", nil, nil)
	workersDesc  = prometheus.NewDesc("active_workers", "Running builds including cancellation in progress", nil, nil)
	durationDesc = prometheus.NewDesc("build_duration_seconds", "Duration of builds with start and finish timestamps", nil, nil)
)

type buildCollector struct{ DB *gorm.DB }

type metricStatusCount struct {
	Status string
	Total  int64
}

// Describe передаёт Prometheus описания метрик, вычисляемых из сохранённых сборок.
func (collector *buildCollector) Describe(descriptions chan<- *prometheus.Desc) {
	for _, description := range []*prometheus.Desc{buildsDesc, queueDesc, workersDesc, durationDesc} {
		descriptions <- description
	}
}

// Collect ограничивает чтение БД пятью секундами; при ошибке отклоняет scrape без выдачи ложных нулей.
func (collector *buildCollector) Collect(metrics chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	db := collector.DB.WithContext(ctx)
	var events, builds []metricStatusCount
	if err := db.Model(&storage.BuildEvent{}).Select("event_type AS status, COUNT(*) AS total").Group("event_type").Scan(&events).Error; err != nil {
		metrics <- prometheus.NewInvalidMetric(buildsDesc, errors.New("build metrics database query failed"))
		return
	}
	if err := db.Model(&storage.Build{}).Select("status, COUNT(*) AS total").Group("status").Scan(&builds).Error; err != nil {
		metrics <- prometheus.NewInvalidMetric(queueDesc, errors.New("build metrics database query failed"))
		return
	}
	rows, err := db.Model(&storage.Build{}).Select("started_at, finished_at").Where("started_at IS NOT NULL AND finished_at IS NOT NULL").Rows()
	if err != nil {
		metrics <- prometheus.NewInvalidMetric(durationDesc, errors.New("build duration database query failed"))
		return
	}
	defer rows.Close()
	buckets := map[float64]uint64{1: 0, 5: 0, 10: 0, 30: 0, 60: 0, 300: 0, 600: 0, 1800: 0, 3600: 0}
	var count uint64
	var sum float64
	for rows.Next() {
		var build storage.Build
		if err := db.ScanRows(rows, &build); err != nil || build.StartedAt == nil || build.FinishedAt == nil {
			metrics <- prometheus.NewInvalidMetric(durationDesc, errors.New("build duration database row invalid"))
			return
		}
		durationSeconds := max(0, build.FinishedAt.Sub(*build.StartedAt).Seconds())
		count++
		sum += durationSeconds
		for bound := range buckets {
			if durationSeconds <= bound {
				buckets[bound]++
			}
		}
	}
	if rows.Err() != nil {
		metrics <- prometheus.NewInvalidMetric(durationDesc, errors.New("build duration database iteration failed"))
		return
	}
	eventCounts := make(map[string]int64, len(events))
	for _, event := range events {
		eventCounts[event.Status] = event.Total
	}
	for _, status := range []string{"pending", "running", "success", "failed", "cancelled", "cancel_requested"} {
		eventType := status
		if status == "pending" {
			eventType = "queued"
		}
		metrics <- prometheus.MustNewConstMetric(buildsDesc, prometheus.CounterValue, float64(eventCounts[eventType]), status)
	}
	buildCounts := make(map[string]int64, len(builds))
	for _, build := range builds {
		buildCounts[build.Status] = build.Total
	}
	metrics <- prometheus.MustNewConstMetric(queueDesc, prometheus.GaugeValue, float64(buildCounts["pending"]))
	metrics <- prometheus.MustNewConstMetric(workersDesc, prometheus.GaugeValue, float64(buildCounts["running"]+buildCounts["cancel_requested"]))
	metrics <- prometheus.MustNewConstHistogram(durationDesc, count, sum, buckets)
}

// setupMetrics создаёт отдельный реестр API и HTTP middleware с ограниченным набором меток без URL и секретов.
func (serverAPI *API) setupMetrics() (http.Handler, gin.HandlerFunc) {
	registry := prometheus.NewRegistry()
	serverAPI.metrics = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "webhook_requests_total", Help: "Webhook requests by result"}, []string{"result"})
	for _, result := range []string{"accepted", "duplicate", "ignored", "rejected"} {
		serverAPI.metrics.WithLabelValues(result)
	}
	requests := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "http_requests_total", Help: "Completed HTTP requests by method, route and status"}, []string{"method", "route", "status"})
	durations := prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "http_request_duration_seconds", Help: "HTTP request duration including streaming responses", Buckets: prometheus.DefBuckets}, []string{"method", "route"})
	registry.MustRegister(serverAPI.metrics, requests, durations, &buildCollector{DB: serverAPI.DB}, collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	// Шаблон маршрута читается после обработчика; произвольные пути и методы не создают новые серии.
	return promhttp.HandlerFor(registry, promhttp.HandlerOpts{}), func(requestContext *gin.Context) {
		started := time.Now()
		requestContext.Next()
		route := requestContext.FullPath()
		if route == "/metrics" {
			return
		}
		if route == "" {
			route = "unmatched"
		}
		method := requestContext.Request.Method
		switch method {
		case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions, http.MethodConnect, http.MethodTrace:
		default:
			method = "OTHER"
		}
		requests.WithLabelValues(method, route, strconv.Itoa(requestContext.Writer.Status())).Inc()
		durations.WithLabelValues(method, route).Observe(time.Since(started).Seconds())
	}
}
