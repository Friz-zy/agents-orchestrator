package httpapi

import (
	"sync"
	"sync/atomic"
	"time"
)

// metrics holds simple in-process counters for the /metrics endpoint.
type metrics struct {
	requests  atomic.Int64
	errors    atomic.Int64
	startTime time.Time
}

var globalMetrics = &metrics{startTime: time.Now()}
var metricsMu sync.Mutex

func (s *Server) metricsSnapshot() map[string]interface{} {
	uptime := time.Since(globalMetrics.startTime).Seconds()
	return map[string]interface{}{
		"requests_total": globalMetrics.requests.Load(),
		"errors_total":   globalMetrics.errors.Load(),
		"uptime_seconds": uptime,
		"timestamp":      time.Now().UTC().Format(time.RFC3339),
	}
}
