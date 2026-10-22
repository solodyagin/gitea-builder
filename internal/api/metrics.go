package api

import (
	"github.com/prometheus/client_golang/prometheus"
	"gorm.io/gorm"

	"gitea-builder/internal/storage"
)

var durationDesc = prometheus.NewDesc("build_duration_seconds", "Duration of completed builds", nil, nil)

type durationCollector struct{ DB *gorm.DB }

func (c *durationCollector) Describe(ch chan<- *prometheus.Desc) { ch <- durationDesc }
func (c *durationCollector) Collect(ch chan<- prometheus.Metric) {
	rows, e := c.DB.Model(&storage.Build{}).Select("started_at, finished_at").Where("started_at IS NOT NULL AND finished_at IS NOT NULL").Rows()
	if e != nil {
		return
	}
	defer rows.Close()
	buckets := map[float64]uint64{1: 0, 5: 0, 10: 0, 30: 0, 60: 0, 300: 0, 600: 0, 1800: 0, 3600: 0}
	var count uint64
	var sum float64
	for rows.Next() {
		var b storage.Build
		if c.DB.ScanRows(rows, &b) != nil {
			continue
		}
		v := b.FinishedAt.Sub(*b.StartedAt).Seconds()
		if v < 0 {
			v = 0
		}
		count++
		sum += v
		for bound := range buckets {
			if v <= bound {
				buckets[bound]++
			}
		}
	}
	ch <- prometheus.MustNewConstHistogram(durationDesc, count, sum, buckets)
}
