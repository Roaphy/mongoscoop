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
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testMetricsToken = "metrics-test-token-1"

func opsDo(handler http.Handler, method, path, authorization string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, nil)
	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestOpsHealthAndReadiness(t *testing.T) {
	server, _ := newTestServer(t, "")
	ops := server.OpsHandler(testMetricsToken)

	health := opsDo(ops, http.MethodGet, "/healthz", "")
	if health.Code != http.StatusOK || !strings.HasPrefix(health.Body.String(), "ok\n") {
		t.Fatalf("GET /healthz = %d %q", health.Code, health.Body)
	}
	if body := health.Body.String(); !strings.Contains(body, "mongosh: 2.5.0") || !strings.Contains(body, "data_dir: ok") {
		t.Fatalf("GET /healthz does not report mongosh and data dir: %q", body)
	}
	if ct := health.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("GET /healthz Content-Type = %q", ct)
	}
	if head := opsDo(ops, http.MethodHead, "/healthz", ""); head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Errorf("HEAD /healthz = %d %q", head.Code, head.Body)
	}
	if post := opsDo(ops, http.MethodPost, "/healthz", ""); post.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /healthz = %d, want 405", post.Code)
	}

	ready := opsDo(ops, http.MethodGet, "/readyz", "")
	if ready.Code != http.StatusOK || ready.Body.String() != "ready\n" {
		t.Fatalf("GET /readyz = %d %q", ready.Code, ready.Body)
	}
	if missing := opsDo(ops, http.MethodGet, "/nope", ""); missing.Code != http.StatusNotFound {
		t.Errorf("GET /nope = %d, want 404", missing.Code)
	}

	// A data folder that is a file cannot be written: readiness must fail.
	blocked := filepath.Join(testDir(t), "not-a-folder")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldDir := server.dataDir
	server.dataDir = blocked
	notReady := opsDo(ops, http.MethodGet, "/readyz", "")
	server.dataDir = oldDir
	if notReady.Code != http.StatusServiceUnavailable || !strings.Contains(notReady.Body.String(), "not ready") {
		t.Fatalf("GET /readyz with a bad data folder = %d %q", notReady.Code, notReady.Body)
	}
}

func TestMetricsRequireBearerToken(t *testing.T) {
	server, _ := newTestServer(t, "")
	ops := server.OpsHandler(testMetricsToken)

	for name, auth := range map[string]string{
		"missing":      "",
		"wrong":        "Bearer wrong-token",
		"basic":        "Basic dXNlcjpwYXNz",
		"no-token":     "Bearer",
		"other-scheme": "Token " + testMetricsToken,
	} {
		recorder := opsDo(ops, http.MethodGet, "/metrics", auth)
		if recorder.Code != http.StatusUnauthorized {
			t.Errorf("%s auth: status = %d, want 401", name, recorder.Code)
		}
		if got := recorder.Header().Get("WWW-Authenticate"); !strings.Contains(got, "Bearer") {
			t.Errorf("%s auth: WWW-Authenticate = %q", name, got)
		}
		if strings.Contains(recorder.Body.String(), "app_export_runs_total") {
			t.Errorf("%s auth: metrics leaked in the refusal", name)
		}
	}

	ok := opsDo(ops, http.MethodGet, "/metrics", "Bearer "+testMetricsToken)
	if ok.Code != http.StatusOK {
		t.Fatalf("GET /metrics with bearer token = %d %s", ok.Code, ok.Body)
	}
	if ct := ok.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Errorf("metrics Content-Type = %q", ct)
	}
	body := ok.Body.String()
	for _, metric := range []string{
		"app_export_runs_total 0",
		"app_export_duration_seconds_bucket{le=\"+Inf\"} 0",
		"app_export_duration_seconds_sum 0",
		"app_export_duration_seconds_count 0",
		"app_export_rows_total 0",
		"app_retry_attempts_total 0",
		"app_active_jobs 0",
	} {
		if !strings.Contains(body, metric) {
			t.Errorf("metrics missing %q:\n%s", metric, body)
		}
	}
	if post := opsDo(ops, http.MethodPost, "/metrics", "Bearer "+testMetricsToken); post.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /metrics = %d, want 405", post.Code)
	}

	// With no token configured, /metrics refuses every caller, even one that
	// sends the empty string as a bearer token.
	closed := server.OpsHandler("")
	if rec := opsDo(closed, http.MethodGet, "/metrics", "Bearer anything"); rec.Code != http.StatusUnauthorized {
		t.Errorf("unconfigured metrics token: %d, want 401", rec.Code)
	}
	if rec := opsDo(closed, http.MethodGet, "/healthz", ""); rec.Code != http.StatusOK {
		t.Errorf("healthz with an empty metrics token: %d", rec.Code)
	}
}

func metricValue(t *testing.T, body, name string) float64 {
	t.Helper()
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, name+" ") {
			value, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(line, name)), 64)
			if err != nil {
				t.Fatalf("%s value: %v", name, err)
			}
			return value
		}
	}
	t.Fatalf("metric %s not found in:\n%s", name, body)
	return 0
}

func TestMetricsTrackRunsAndJobs(t *testing.T) {
	server, handler := newTestServer(t, "")
	ops := server.OpsHandler(testMetricsToken)
	scrape := func() string {
		t.Helper()
		rec := opsDo(ops, http.MethodGet, "/metrics", "Bearer "+testMetricsToken)
		if rec.Code != http.StatusOK {
			t.Fatalf("scrape metrics: %d %s", rec.Code, rec.Body)
		}
		return rec.Body.String()
	}

	boss := admin(t, handler)
	id := saveConnection(t, handler)
	rec := boss.post(t, "/api/run", fmt.Sprintf(`{"connection_id":%q,"code":"// FAKE_ROWS","label":"metrics"}`, id))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("run with FAKE_ROWS: %d %s", rec.Code, rec.Body)
	}
	body := scrape()
	if got := metricValue(t, body, "app_export_runs_total"); got != 1 {
		t.Errorf("app_export_runs_total = %v, want 1", got)
	}
	if got := metricValue(t, body, "app_export_rows_total"); got != 2 {
		t.Errorf("app_export_rows_total = %v, want 2", got)
	}
	if got := metricValue(t, body, "app_export_duration_seconds_count"); got != 1 {
		t.Errorf("duration count = %v, want 1", got)
	}
	if sum := metricValue(t, body, "app_export_duration_seconds_sum"); sum < 0 {
		t.Errorf("duration sum = %v", sum)
	}
	if !strings.Contains(body, `app_export_duration_seconds_bucket{le="+Inf"} 1`) {
		t.Errorf("duration +Inf bucket is not 1:\n%s", body)
	}
	if got := metricValue(t, body, "app_active_jobs"); got != 0 {
		t.Errorf("app_active_jobs = %v, want 0", got)
	}

	// A failed run still counts as an export run, but adds no rows.
	oldBin := server.cfg.MongoshBin
	server.cfg.MongoshBin = filepath.Join(testDir(t), "missing-mongosh")
	failed := boss.post(t, "/api/run", fmt.Sprintf(`{"connection_id":%q,"code":"// FAKE_ROWS"}`, id))
	server.cfg.MongoshBin = oldBin
	if failed.Code != http.StatusOK || !strings.Contains(failed.Body.String(), `"ok":false`) {
		t.Fatalf("failed run: %d %s", failed.Code, failed.Body)
	}
	body = scrape()
	if got := metricValue(t, body, "app_export_runs_total"); got != 2 {
		t.Errorf("after failed run: app_export_runs_total = %v, want 2", got)
	}
	if got := metricValue(t, body, "app_export_rows_total"); got != 2 {
		t.Errorf("after failed run: app_export_rows_total = %v, want 2", got)
	}
	if got := metricValue(t, body, "app_export_duration_seconds_count"); got != 2 {
		t.Errorf("after failed run: duration count = %v, want 2", got)
	}

	// The retry hook is ready for the retry path (#36).
	server.RecordRetryAttempt()
	server.RecordRetryAttempt()
	if got := metricValue(t, scrape(), "app_retry_attempts_total"); got != 2 {
		t.Errorf("app_retry_attempts_total = %v, want 2", got)
	}

	// A queued or running job shows up as active, and drops back to zero.
	jobID := startAsyncRun(t, boss, fmt.Sprintf(`{"connection_id":%q,"code":"// FAKE_SLOW","label":"active","async":true}`, id))
	waitJobDetail(t, boss, jobID, func(d jobDetailAnswer) bool { return d.Job.State == jobRunning })
	if got := metricValue(t, scrape(), "app_active_jobs"); got != 1 {
		t.Errorf("app_active_jobs while running = %v, want 1", got)
	}
	if rec := cancelJob(t, boss, jobID); rec.Code != http.StatusOK {
		t.Fatalf("cancel job: %d %s", rec.Code, rec.Body)
	}
	waitJobDetail(t, boss, jobID, func(d jobDetailAnswer) bool { return d.Finished })
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := metricValue(t, scrape(), "app_active_jobs"); got == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("app_active_jobs did not return to zero")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestOpsRoutesAreNotOnUIHandler(t *testing.T) {
	server, handler := newTestServer(t, "")
	_ = server
	guest := signedOut(handler)
	me := admin(t, handler)
	for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
		if rec := guest.get(t, path); rec.Code != http.StatusNotFound {
			t.Errorf("UI GET %s without a session = %d, want 404", path, rec.Code)
		}
		if rec := me.get(t, path); rec.Code != http.StatusNotFound {
			t.Errorf("UI GET %s with a session = %d, want 404", path, rec.Code)
		}
	}
}
