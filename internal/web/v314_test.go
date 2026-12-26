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
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEncryptedBackupRoundTrip(t *testing.T) {
	handler := newServer(t, "")
	answer := post(t, handler, "/api/backup", `{"passphrase":"correct horse battery staple"}`)
	if answer.Code != http.StatusOK {
		t.Fatalf("backup: %d %s", answer.Code, answer.Body)
	}
	var saved struct {
		Path      string `json:"path"`
		Encrypted bool   `json:"encrypted"`
	}
	if err := json.Unmarshal(answer.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.Encrypted || !strings.HasSuffix(saved.Path, ".json.enc") {
		t.Fatalf("answer = %s", answer.Body)
	}
	data, err := os.ReadFile(saved.Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "password") || strings.Contains(string(data), DefaultUsername) || strings.Contains(string(data), "username") {
		t.Fatal("encrypted backup holds plain text config data")
	}
	name := filepath.Base(saved.Path)

	state := get(t, handler, "/api/state")
	if !strings.Contains(state.Body.String(), `"encrypted":true`) {
		t.Fatalf("state does not list the backup as encrypted: %s", state.Body)
	}

	wrong := post(t, handler, "/api/backup/restore", `{"name":"`+name+`","passphrase":"wrong passphrase"}`)
	if wrong.Code != http.StatusBadRequest {
		t.Fatalf("wrong passphrase restore: %d %s", wrong.Code, wrong.Body)
	}
	missing := post(t, handler, "/api/backup/restore", `{"name":"`+name+`"}`)
	if missing.Code != http.StatusBadRequest {
		t.Fatalf("missing passphrase restore: %d %s", missing.Code, missing.Body)
	}
	good := post(t, handler, "/api/backup/restore", `{"name":"`+name+`","passphrase":"correct horse battery staple"}`)
	if good.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", good.Code, good.Body)
	}
}

func TestRunTimeoutOverrideAndCap(t *testing.T) {
	server, handler := newTestServer(t, "")
	id := saveConnection(t, handler)
	if got, err := server.runTimeout(nil); err != nil || got <= 0 {
		t.Fatalf("default timeout = %d, %v", got, err)
	}

	tooSmall := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_ROWS","timeout_seconds":0}`)
	if tooSmall.Code != http.StatusBadRequest {
		t.Fatalf("zero timeout: %d %s", tooSmall.Code, tooSmall.Body)
	}
	tooBig := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_ROWS","timeout_seconds":3601}`)
	if tooBig.Code != http.StatusBadRequest {
		t.Fatalf("too big timeout: %d %s", tooBig.Code, tooBig.Body)
	}

	// The timeout is an administrator setting. A standard user cannot override
	// it for one run, but a run without the field still works.
	sara := savedUser(t, handler, "sara", "sales")
	given := saveConnectionFor(t, admin(t, handler), "Sara reporting", "sales")
	forbidden := sara.post(t, "/api/run", `{"connection_id":"`+given+`","code":"// FAKE_ROWS","timeout_seconds":30}`)
	if forbidden.Code != http.StatusForbidden {
		t.Fatalf("standard user timeout override: %d %s", forbidden.Code, forbidden.Body)
	}
	allowed := sara.post(t, "/api/run", `{"connection_id":"`+given+`","code":"// FAKE_ROWS"}`)
	if allowed.Code != http.StatusOK || !strings.Contains(allowed.Body.String(), `"ok":true`) {
		t.Fatalf("standard user run with the Settings timeout: %d %s", allowed.Code, allowed.Body)
	}

	started := time.Now()
	slow := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_SLOW","timeout_seconds":1}`)
	if slow.Code != http.StatusOK {
		t.Fatalf("slow run: %d %s", slow.Code, slow.Body)
	}
	if !strings.Contains(slow.Body.String(), `"ok":false`) {
		t.Fatalf("slow run body = %s", slow.Body)
	}
	if elapsed := time.Since(started); elapsed > 4*time.Second {
		t.Fatalf("run timeout override was not used; took %s", elapsed)
	}

	// A job that starts with a per-run timeout reports its cap and remaining time.
	job, submitErr := server.jobs.submit("admin", "run", "probe", "Reporting", jobLimits{maxWorkers: 1, queueLimit: 4, perUser: 1, maxWait: time.Minute})
	if submitErr != nil {
		t.Fatal(submitErr)
	}
	server.jobs.setTimeout(job, 30)
	views := server.jobs.list("admin", true)
	if len(views) == 0 || views[0].TimeoutSeconds != 30 || views[0].RemainingMS <= 0 || views[0].RemainingMS > 30000 {
		t.Fatalf("job views = %+v", views)
	}
	server.jobs.finish(job, jobDone)
}

func TestTransientFailuresRetryAndHonorOverrides(t *testing.T) {
	server, handler := newTestServer(t, "")
	server.retryBase = time.Millisecond
	id := saveConnection(t, handler)

	countFile := filepath.Join(testDir(t), "remaining")
	if err := os.WriteFile(countFile, []byte("2"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_TRANSIENT_FILE", countFile)

	recorder := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_TRANSIENT","label":"retry ok"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("retry run: %d %s", recorder.Code, recorder.Body)
	}
	var answer struct {
		OK         bool     `json:"ok"`
		RetryCount int      `json:"retry_count"`
		Log        []string `json:"log"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if !answer.OK || answer.RetryCount != 2 {
		t.Fatalf("answer = %s", recorder.Body)
	}
	joined := strings.Join(answer.Log, "\n")
	if !strings.Contains(joined, "retry 1/3") || !strings.Contains(joined, "retry 2/3") {
		t.Fatalf("log = %s", joined)
	}
	if left, _ := os.ReadFile(countFile); strings.TrimSpace(string(left)) != "0" {
		t.Fatalf("remaining transient failures = %q", left)
	}
	if metrics := server.metrics.render(0); !strings.Contains(metrics, "app_retry_attempts_total 2") {
		t.Fatalf("metrics = %s", metrics)
	}

	// Three retries, then the fourth failure is returned.
	if err := os.WriteFile(countFile, []byte("5"), 0o600); err != nil {
		t.Fatal(err)
	}
	failed := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_TRANSIENT"}`)
	if failed.Code != http.StatusOK || !strings.Contains(failed.Body.String(), `"ok":false`) {
		t.Fatalf("failed run: %d %s", failed.Code, failed.Body)
	}
	if !strings.Contains(failed.Body.String(), `"retry_count":3`) {
		t.Fatalf("failed run did not retry 3 times: %s", failed.Body)
	}

	// A job can turn retries off.
	if err := os.WriteFile(countFile, []byte("5"), 0o600); err != nil {
		t.Fatal(err)
	}
	noRetry := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_TRANSIENT","retry":false}`)
	if !strings.Contains(noRetry.Body.String(), `"retry_count":0`) {
		t.Fatalf("retry:false body = %s", noRetry.Body)
	}
	if left, _ := os.ReadFile(countFile); strings.TrimSpace(string(left)) != "4" {
		t.Fatalf("retries ran with retry:false; remaining = %q", left)
	}

	// A standard user cannot change retries for a run.
	sara := savedUser(t, handler, "sara", "sales")
	given := saveConnectionFor(t, admin(t, handler), "Sara reporting", "sales")
	if err := os.WriteFile(countFile, []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		`{"connection_id":"` + given + `","code":"// FAKE_TRANSIENT","retry":false}`,
		`{"connection_id":"` + given + `","code":"// FAKE_TRANSIENT","retry_disabled":true}`,
	} {
		if rec := sara.post(t, "/api/run", body); rec.Code != http.StatusForbidden {
			t.Fatalf("standard user retry override: %d %s", rec.Code, rec.Body)
		}
	}
	if rec := sara.post(t, "/api/run", `{"connection_id":"`+given+`","code":"// FAKE_TRANSIENT"}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("standard user run: %d %s", rec.Code, rec.Body)
	}

	// The administrator turns retries off for the whole server in Settings.
	if err := os.WriteFile(countFile, []byte("5"), 0o600); err != nil {
		t.Fatal(err)
	}
	savedSettings := post(t, handler, "/api/settings", `{"retry_disabled":true}`)
	if savedSettings.Code != http.StatusOK || !strings.Contains(savedSettings.Body.String(), `"retry_disabled":true`) {
		t.Fatalf("save retry_disabled: %d %s", savedSettings.Code, savedSettings.Body)
	}
	if state := get(t, handler, "/api/state").Body.String(); !strings.Contains(state, `"retry_disabled":true`) {
		t.Fatalf("state lacks retry_disabled true: %s", state)
	}
	off := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_TRANSIENT"}`)
	if !strings.Contains(off.Body.String(), `"retry_count":0`) {
		t.Fatalf("server retry_disabled body = %s", off.Body)
	}
	if left, _ := os.ReadFile(countFile); strings.TrimSpace(string(left)) != "4" {
		t.Fatalf("retries ran with server retry_disabled; remaining = %q", left)
	}
	if rec := post(t, handler, "/api/settings", `{"retry_disabled":false}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"retry_disabled":false`) {
		t.Fatalf("re-enable retries: %d %s", rec.Code, rec.Body)
	}

	// Saving retry_disabled on the connection also turns retries off.
	saved := post(t, handler, "/api/connection", `{"id":"`+id+`","name":"Reporting","host":"localhost","port":"27018","database":"sales","auth_database":"admin","username":"testuser","password":"testpass","retry_disabled":true}`)
	if saved.Code != http.StatusOK {
		t.Fatalf("save connection: %d %s", saved.Code, saved.Body)
	}
	disabled := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_TRANSIENT"}`)
	if !strings.Contains(disabled.Body.String(), `"retry_count":0`) {
		t.Fatalf("retry_disabled body = %s", disabled.Body)
	}
	if left, _ := os.ReadFile(countFile); strings.TrimSpace(string(left)) != "3" {
		t.Fatalf("retries ran with retry_disabled; remaining = %q", left)
	}
}

func TestRetryClassifier(t *testing.T) {
	retryable := []string{
		"HTTP 429 Too Many Requests",
		"request failed with status 503",
		"MongoNetworkError: connection reset by peer",
		"MongoServerError: code 91: shutdown in progress",
		"RetryableWriteError: not primary",
	}
	for _, raw := range retryable {
		if !isRetryableRunError(errors.New(raw)) {
			t.Errorf("not retryable: %q", raw)
		}
	}
	permanent := []string{
		"MongoServerError: Authentication failed.",
		"TLS handshake failed: self signed certificate",
		"not authorized on sales to execute command",
		"read-only data source refused a write command",
		"mongosh did not finish before the time limit: context deadline exceeded",
	}
	for _, raw := range permanent {
		if isRetryableRunError(errors.New(raw)) {
			t.Errorf("wrongly retryable: %q", raw)
		}
	}
	if got := retryAfterDuration("HTTP 429 Retry-After: 2"); got != 2*time.Second {
		t.Fatalf("Retry-After = %s", got)
	}
}

func TestLowDiskRecordsFailedRunInHistory(t *testing.T) {
	server, handler := newTestServer(t, "")
	id := saveConnection(t, handler)
	server.freeSpace = func(string) (uint64, error) { return 1024, nil }

	recorder := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_ROWS","label":"disk full"}`)
	if recorder.Code != http.StatusInsufficientStorage {
		t.Fatalf("low disk run: %d %s", recorder.Code, recorder.Body)
	}
	if !strings.Contains(recorder.Body.String(), "not enough free disk space") {
		t.Fatalf("body = %s", recorder.Body)
	}
	history := get(t, handler, "/api/runs")
	var list struct {
		Runs []runRecord `json:"runs"`
	}
	if err := json.Unmarshal(history.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Runs) != 1 || list.Runs[0].Status != "failed" || !strings.Contains(list.Runs[0].FailureReason, "not enough free disk space") {
		t.Fatalf("history = %s", history.Body)
	}
	for _, run := range list.Runs {
		if run.Status == "running" {
			t.Fatalf("running record left behind: %+v", run)
		}
	}

	server.freeSpace = nil
	ok := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_ROWS","label":"after"}`)
	if ok.Code != http.StatusOK || !strings.Contains(ok.Body.String(), `"ok":true`) {
		t.Fatalf("run after disk recovered: %d %s", ok.Code, ok.Body)
	}
}

func TestRunRecoveryMarksInterruptedRunsFailedAndCleansOldTempFiles(t *testing.T) {
	server, _ := newTestServer(t, "")
	if err := os.MkdirAll(server.runs.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldTmp := filepath.Join(server.runs.dir, ".rows.json.123.tmp")
	if err := os.WriteFile(oldTmp, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(oldTmp, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	index := []runRecord{{ID: "run-interrupted", Label: "interrupted", Status: "running", StartedAt: time.Now().UTC()}}
	data, _ := json.Marshal(index)
	if err := os.WriteFile(server.runs.indexPath(), data, 0o600); err != nil {
		t.Fatal(err)
	}
	failed, removed := server.runs.recover()
	if failed != 1 || removed != 1 {
		t.Fatalf("recover = failed %d, removed %d", failed, removed)
	}
	if _, err := os.Stat(oldTmp); !os.IsNotExist(err) {
		t.Fatalf("old temp file still there: %v", err)
	}
	runs, err := server.runs.load()
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Status != "failed" || runs[0].FailureReason == "" {
		t.Fatalf("runs = %+v", runs)
	}
}

func TestAtomicWriteLeavesNoTempFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "runs.json")
	if err := writeAtomic(path, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeAtomic(path, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "two" {
		t.Fatalf("data = %q, %v", data, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("temp file left behind: %s", entry.Name())
		}
	}
}
