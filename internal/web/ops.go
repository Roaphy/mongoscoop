// Copyright 2026 Ahmed Habeeb
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package web

import (
	"crypto/subtle"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// exportDurationBuckets are the histogram upper bounds in seconds. They cover
// a small query as well as a long export without making the output large.
var exportDurationBuckets = []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300}

// metricsState keeps the counters behind /metrics. It is separate from the
// browser API: the public UI handler never mounts the operations routes.
type metricsState struct {
	mu                    sync.Mutex
	exportRuns            uint64
	exportRows            uint64
	exportDurationSum     float64
	exportDurationCount   uint64
	exportDurationBuckets []uint64
	retryAttempts         uint64
}

func newMetricsState() *metricsState {
	return &metricsState{exportDurationBuckets: make([]uint64, len(exportDurationBuckets))}
}

// recordExportRun adds one finished export attempt, its row count and how long
// it took. A run that fails before saving rows still counts as a run and its
// duration is included; rows stays at zero for that attempt.
func (m *metricsState) recordExportRun(duration time.Duration, rows int) {
	if m == nil {
		return
	}
	seconds := duration.Seconds()
	if seconds < 0 {
		seconds = 0
	}
	if rows < 0 {
		rows = 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.exportRuns++
	m.exportRows += uint64(rows)
	m.exportDurationSum += seconds
	m.exportDurationCount++
	for i, bound := range exportDurationBuckets {
		if seconds <= bound {
			m.exportDurationBuckets[i]++
			break
		}
	}
}

// recordRetryAttempt increments app_retry_attempts_total. The retry path calls
// it for each attempt it makes after a transient failure.
func (m *metricsState) recordRetryAttempt() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.retryAttempts++
	m.mu.Unlock()
}

// RecordRetryAttempt is the hook for the retry path (#36): one call for each
// retry after a transient failure.
func (s *Server) RecordRetryAttempt() {
	if s != nil {
		s.metrics.recordRetryAttempt()
	}
}

func formatMetricFloat(value float64) string {
	return strconv.FormatFloat(value, 'g', -1, 64)
}

// render returns the Prometheus text format for the five app metrics.
func (m *metricsState) render(activeJobs int) string {
	if activeJobs < 0 {
		activeJobs = 0
	}
	m.mu.Lock()
	runs := m.exportRuns
	rows := m.exportRows
	sum := m.exportDurationSum
	count := m.exportDurationCount
	buckets := append([]uint64(nil), m.exportDurationBuckets...)
	retries := m.retryAttempts
	m.mu.Unlock()

	var b strings.Builder
	fmt.Fprintf(&b, "# HELP app_export_runs_total Total export runs that started execution.\n")
	fmt.Fprintf(&b, "# TYPE app_export_runs_total counter\n")
	fmt.Fprintf(&b, "app_export_runs_total %d\n", runs)

	fmt.Fprintf(&b, "# HELP app_export_duration_seconds Export run duration in seconds.\n")
	fmt.Fprintf(&b, "# TYPE app_export_duration_seconds histogram\n")
	var cumulative uint64
	for i, bound := range exportDurationBuckets {
		if i < len(buckets) {
			cumulative += buckets[i]
		}
		fmt.Fprintf(&b, "app_export_duration_seconds_bucket{le=%q} %d\n", formatMetricFloat(bound), cumulative)
	}
	fmt.Fprintf(&b, "app_export_duration_seconds_bucket{le=\"+Inf\"} %d\n", count)
	fmt.Fprintf(&b, "app_export_duration_seconds_sum %s\n", formatMetricFloat(sum))
	fmt.Fprintf(&b, "app_export_duration_seconds_count %d\n", count)

	fmt.Fprintf(&b, "# HELP app_export_rows_total Total rows exported by finished runs.\n")
	fmt.Fprintf(&b, "# TYPE app_export_rows_total counter\n")
	fmt.Fprintf(&b, "app_export_rows_total %d\n", rows)

	fmt.Fprintf(&b, "# HELP app_retry_attempts_total Total export retry attempts.\n")
	fmt.Fprintf(&b, "# TYPE app_retry_attempts_total counter\n")
	fmt.Fprintf(&b, "app_retry_attempts_total %d\n", retries)

	fmt.Fprintf(&b, "# HELP app_active_jobs Jobs queued or running now.\n")
	fmt.Fprintf(&b, "# TYPE app_active_jobs gauge\n")
	fmt.Fprintf(&b, "app_active_jobs %d\n", activeJobs)
	return b.String()
}

func (s *Server) metricsText() string {
	active := 0
	if s.jobs != nil {
		stats := s.jobs.stats()
		active = stats.Running + stats.Queued
	}
	return s.metrics.render(active)
}

// readyProblem says why /readyz cannot report ready. The empty string means
// ready. The web server is not useful when its data folder is missing or
// cannot be written, because runs and settings cannot be saved.
func (s *Server) readyProblem() string {
	if s == nil || s.cfg == nil || s.jobs == nil || s.runs == nil || s.metrics == nil {
		return "the server is not initialized"
	}
	dir := strings.TrimSpace(s.dataDir)
	if dir == "" {
		return "the data folder is not set"
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "the data folder is not available"
	}
	if !info.IsDir() {
		return "the data folder is not a directory"
	}
	probe, err := os.CreateTemp(dir, ".ready-*")
	if err != nil {
		return "the data folder is not writable"
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return ""
}

func opsMethodAllowed(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", "GET, HEAD")
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	return false
}

func writeOpsText(w http.ResponseWriter, r *http.Request, status int, body string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, body)
	}
}

func bearerMatches(header, want string) bool {
	if want == "" {
		return false
	}
	fields := strings.Fields(header)
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(fields[1]), []byte(want)) == 1
}

// OpsHandler is the loopback-only operations surface: /healthz for liveness,
// /readyz for readiness and the bearer-token-protected /metrics. It is a
// different listener from Handler(), so none of these routes are on the UI
// port. An empty metricsToken leaves /metrics closed to every caller.
func (s *Server) OpsHandler(metricsToken string) http.Handler {
	token := strings.TrimSpace(metricsToken)
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if !opsMethodAllowed(w, r) {
			return
		}
		status, body := s.healthPreflight().HealthText()
		writeOpsText(w, r, status, body)
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if !opsMethodAllowed(w, r) {
			return
		}
		if problem := s.readyProblem(); problem != "" {
			writeOpsText(w, r, http.StatusServiceUnavailable, "not ready: "+problem+"\n")
			return
		}
		writeOpsText(w, r, http.StatusOK, "ready\n")
	})
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		if !opsMethodAllowed(w, r) {
			return
		}
		if !bearerMatches(r.Header.Get("Authorization"), token) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="mongoscoop metrics"`)
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		body := s.metricsText()
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, body)
		}
	})
	return mux
}
