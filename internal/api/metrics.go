package api

import (
	"github.com/prometheus/client_golang/prometheus"
	"gorm.io/gorm"

	"gitea-builder/internal/storage"
)

var durationDesc = prometheus.NewDesc("build_duration_seconds", "Duration of completed builds", nil, nil)

type durationCollector struct{ DB *gorm.DB }

// Describe передаёт Prometheus описание гистограммы длительности сборок.
func (collector *durationCollector) Describe(ch chan<- *prometheus.Desc) { ch <- durationDesc }

// Collect вычисляет гистограмму по сборкам с известным временем начала и завершения.
func (collector *durationCollector) Collect(ch chan<- prometheus.Metric) {
	rows, err := collector.DB.Model(&storage.Build{}).Select("started_at, finished_at").Where("started_at IS NOT NULL AND finished_at IS NOT NULL").Rows()
	if err != nil {
		return
	}
	defer rows.Close()
	buckets := map[float64]uint64{1: 0, 5: 0, 10: 0, 30: 0, 60: 0, 300: 0, 600: 0, 1800: 0, 3600: 0}
	var count uint64
	var sum float64
	for rows.Next() {
		var build storage.Build
		if collector.DB.ScanRows(rows, &build) != nil {
			continue
		}
		durationSeconds := build.FinishedAt.Sub(*build.StartedAt).Seconds()
		if durationSeconds < 0 {
			durationSeconds = 0
		}
		count++
		sum += durationSeconds
		for bound := range buckets {
			if durationSeconds <= bound {
				buckets[bound]++
			}
		}
	}
	ch <- prometheus.MustNewConstHistogram(durationDesc, count, sum, buckets)
}
