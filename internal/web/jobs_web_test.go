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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Roaphy/mongoscoop/internal/config"
)

type jobListAnswer struct {
	Jobs []struct {
		ID       string `json:"id"`
		Owner    string `json:"owner"`
		Kind     string `json:"kind"`
		Label    string `json:"label"`
		State    string `json:"state"`
		Position int    `json:"queue_position"`
	} `json:"jobs"`
}

func listJobs(t *testing.T, c *client) jobListAnswer {
	t.Helper()
	rec := c.get(t, "/api/jobs")
	if rec.Code != http.StatusOK {
		t.Fatalf("jobs: %d %s", rec.Code, rec.Body)
	}
	var answer jobListAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	return answer
}

func waitForJob(t *testing.T, c *client, state string) (id string, position int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, j := range listJobs(t, c).Jobs {
			if j.State == state {
				return j.ID, j.Position
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no job reached state %q", state)
	return "", 0
}

func runInBackground(c *client, body string) <-chan *httptest.ResponseRecorder {
	ch := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/api/run", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if c != nil && c.cookie != nil {
			req.AddCookie(c.cookie)
		}
		rec := httptest.NewRecorder()
		c.handler.ServeHTTP(rec, req)
		ch <- rec
	}()
	return ch
}

func cancelJob(t *testing.T, c *client, id string) *httptest.ResponseRecorder {
	t.Helper()
	return c.post(t, "/api/run/cancel", fmt.Sprintf(`{"id":%q}`, id))
}

func TestRunCanBeCancelled(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)

	done := runInBackground(boss, `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"slow"}`)
	jobID, _ := waitForJob(t, boss, jobRunning)

	rec := cancelJob(t, boss, jobID)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"cancelled"`) {
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body)
	}
	select {
	case answer := <-done:
		if answer.Code != http.StatusOK {
			t.Fatalf("cancelled run status: %d %s", answer.Code, answer.Body)
		}
		var parsed map[string]any
		if err := json.Unmarshal(answer.Body.Bytes(), &parsed); err != nil {
			t.Fatal(err)
		}
		if parsed["ok"] != false || parsed["cancelled"] != true {
			t.Fatalf("cancelled run answer = %s", answer.Body)
		}
		if !strings.Contains(strings.ToLower(fmt.Sprint(parsed["error"])), "cancelled") {
			t.Fatalf("cancelled run error = %v", parsed["error"])
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the cancelled run did not return promptly")
	}
	if runs, err := server.runs.list(); err != nil || len(runs) != 0 {
		t.Fatalf("a cancelled run left a history record: %v, %d", err, len(runs))
	}
	if audit := boss.get(t, "/api/audit").Body.String(); !strings.Contains(audit, "job cancel") {
		t.Errorf("the activity log has no cancel entry: %s", audit)
	}
}

func TestSecondUserQueuesAndCancelsOwnJob(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnectionFor(t, boss, "Reporting", "public")
	server.cfg.MaxWorkers = 1
	server.cfg.QueueLimit = 2
	server.cfg.MaxPerUser = 1
	sara := savedUser(t, handler, "sara", "public")

	first := runInBackground(boss, `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"boss"}`)
	bossJob, _ := waitForJob(t, boss, jobRunning)

	second := runInBackground(sara, `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"sara"}`)
	saraJob, position := waitForJob(t, sara, jobQueued)
	if position != 1 {
		t.Fatalf("queued position = %d, want 1", position)
	}
	// Sara sees only her own job; the administrator sees both.
	if jobs := listJobs(t, sara).Jobs; len(jobs) != 1 || jobs[0].ID != saraJob {
		t.Fatalf("sara sees jobs %+v", jobs)
	}
	if jobs := listJobs(t, boss).Jobs; len(jobs) < 2 {
		t.Fatalf("admin sees jobs %+v", jobs)
	}

	if rec := cancelJob(t, sara, saraJob); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "cancelled") {
		t.Fatalf("sara cancel: %d %s", rec.Code, rec.Body)
	}
	select {
	case answer := <-second:
		if !strings.Contains(answer.Body.String(), `"cancelled":true`) {
			t.Fatalf("queued cancel answer = %s", answer.Body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the cancelled queued run did not return")
	}

	if rec := cancelJob(t, sara, bossJob); rec.Code != http.StatusForbidden {
		t.Fatalf("another user's cancel: %d %s", rec.Code, rec.Body)
	}
	if rec := cancelJob(t, boss, bossJob); rec.Code != http.StatusOK {
		t.Fatalf("boss cancel: %d %s", rec.Code, rec.Body)
	}
	select {
	case <-first:
	case <-time.After(3 * time.Second):
		t.Fatal("the cancelled boss run did not return")
	}
}

func TestFullQueueAnswersWithRetryAfter(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	server.cfg.MaxWorkers = 1
	server.cfg.QueueLimit = 1
	server.cfg.MaxPerUser = 5

	first := runInBackground(boss, `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"one"}`)
	firstJob, _ := waitForJob(t, boss, jobRunning)
	second := runInBackground(boss, `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"two"}`)
	secondJob, _ := waitForJob(t, boss, jobQueued)

	rec := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"three"}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("full queue: %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("full queue answer has no Retry-After")
	}
	if !strings.Contains(rec.Body.String(), "queue is full") {
		t.Errorf("body = %s", rec.Body)
	}

	cancelJob(t, boss, secondJob)
	cancelJob(t, boss, firstJob)
	select {
	case <-first:
	case <-time.After(3 * time.Second):
		t.Fatal("first run did not return")
	}
	select {
	case <-second:
	case <-time.After(2 * time.Second):
		t.Fatal("second run did not return")
	}
}

func TestCancelFinishedRunSaysAlreadyFinished(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)
	rec := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_ROWS"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("run: %d %s", rec.Code, rec.Body)
	}
	var answer struct {
		JobID string `json:"job_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.JobID == "" {
		t.Fatalf("run answer has no job_id: %s", rec.Body)
	}
	cancel := post(t, handler, "/api/run/cancel", fmt.Sprintf(`{"id":%q}`, answer.JobID))
	if cancel.Code != http.StatusOK || !strings.Contains(cancel.Body.String(), `"state":"already finished"`) {
		t.Fatalf("cancel finished: %d %s", cancel.Code, cancel.Body)
	}
}

type jobDetailAnswer struct {
	OK       bool `json:"ok"`
	Finished bool `json:"finished"`
	Status   int  `json:"status"`
	Job      struct {
		ID       string `json:"id"`
		State    string `json:"state"`
		Phase    string `json:"phase"`
		Rows     int    `json:"rows"`
		Position int    `json:"queue_position"`
	} `json:"job"`
	Result map[string]any `json:"result"`
}

func getJobDetail(t *testing.T, c *client, id string) jobDetailAnswer {
	t.Helper()
	rec := c.get(t, "/api/jobs/"+id)
	if rec.Code != http.StatusOK {
		t.Fatalf("job detail: %d %s", rec.Code, rec.Body)
	}
	var answer jobDetailAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	return answer
}

func waitJobDetail(t *testing.T, c *client, id string, done func(jobDetailAnswer) bool) jobDetailAnswer {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		detail := getJobDetail(t, c, id)
		if done(detail) {
			return detail
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("job %s did not reach the wanted state", id)
	return jobDetailAnswer{}
}

func startAsyncRun(t *testing.T, c *client, body string) string {
	t.Helper()
	rec := c.post(t, "/api/run", body)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("async run: %d %s", rec.Code, rec.Body)
	}
	var answer struct {
		OK       bool   `json:"ok"`
		Accepted bool   `json:"accepted"`
		JobID    string `json:"job_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if !answer.OK || !answer.Accepted || answer.JobID == "" {
		t.Fatalf("async run answer = %s", rec.Body)
	}
	return answer.JobID
}

func TestAsyncRunReturnsJobAndResult(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)
	jobID := startAsyncRun(t, admin(t, handler), `{"connection_id":"`+id+`","code":"// FAKE_ROWS","label":"async","async":true}`)
	detail := waitJobDetail(t, admin(t, handler), jobID, func(d jobDetailAnswer) bool { return d.Finished })
	if detail.Job.State != jobDone {
		t.Fatalf("job state = %q, want done", detail.Job.State)
	}
	if detail.Status != http.StatusOK || detail.Result == nil || detail.Result["ok"] != true {
		t.Fatalf("async result = %d %+v", detail.Status, detail.Result)
	}
	if detail.Result["row_count"] != float64(2) {
		t.Fatalf("row_count = %v, want 2", detail.Result["row_count"])
	}
	download, _ := detail.Result["download"].(string)
	if download == "" || get(t, handler, download).Code != http.StatusOK {
		t.Fatalf("async download %q did not work", download)
	}
}

func TestAsyncSlowRunShowsProgressAndCancels(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	jobID := startAsyncRun(t, boss, `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"slow async","async":true}`)
	running := waitJobDetail(t, boss, jobID, func(d jobDetailAnswer) bool { return d.Job.State == jobRunning })
	if running.Job.Phase == "" {
		t.Error("the running job has no progress phase")
	}
	if rec := cancelJob(t, boss, jobID); rec.Code != http.StatusOK {
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body)
	}
	detail := waitJobDetail(t, boss, jobID, func(d jobDetailAnswer) bool { return d.Finished })
	if detail.Job.State != jobCancelled {
		t.Fatalf("state = %q, want cancelled", detail.Job.State)
	}
	if detail.Result == nil || detail.Result["cancelled"] != true {
		t.Fatalf("cancel result = %+v", detail.Result)
	}
	if runs, err := server.runs.list(); err != nil || len(runs) != 0 {
		t.Fatalf("a cancelled async run left a record: %v, %d", err, len(runs))
	}
}

func TestAsyncRunWaitsInQueueAndExpires(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	server.cfg.MaxWorkers = 1
	server.cfg.QueueLimit = 2
	server.cfg.MaxPerUser = 5
	server.cfg.MaxQueueWaitSeconds = 1

	first := startAsyncRun(t, boss, `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"one","async":true}`)
	waitJobDetail(t, boss, first, func(d jobDetailAnswer) bool { return d.Job.State == jobRunning })
	second := startAsyncRun(t, boss, `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"two","async":true}`)
	queued := waitJobDetail(t, boss, second, func(d jobDetailAnswer) bool { return d.Job.State == jobQueued })
	if queued.Job.Position != 1 {
		t.Fatalf("queue position = %d, want 1", queued.Job.Position)
	}
	expired := waitJobDetail(t, boss, second, func(d jobDetailAnswer) bool { return d.Finished })
	if expired.Job.State != jobExpired || expired.Status != http.StatusServiceUnavailable {
		t.Fatalf("expired job = %q, status %d", expired.Job.State, expired.Status)
	}
	if expired.Result == nil || !strings.Contains(fmt.Sprint(expired.Result["error"]), "waited too long") {
		t.Fatalf("expired result = %+v", expired.Result)
	}
	cancelJob(t, boss, first)
}

func TestAsyncSecondJobForSameUserGetsRetryAfter(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	server.cfg.MaxWorkers = 1
	server.cfg.MaxPerUser = 1
	server.cfg.MaxQueueWaitSeconds = 1

	first := startAsyncRun(t, boss, `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"one","async":true}`)
	waitJobDetail(t, boss, first, func(d jobDetailAnswer) bool { return d.Job.State == jobRunning })

	rec := boss.post(t, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"two","async":true}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second async job: %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("busy account answer has no Retry-After")
	}
	var refusal struct {
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &refusal); err != nil {
		t.Fatalf("busy answer is not JSON: %v: %s", err, rec.Body)
	}
	if refusal.OK || !strings.Contains(refusal.Error, "already have a job") {
		t.Errorf("busy answer = %+v", refusal)
	}
	if refusal.Reason != queueBusyReason {
		t.Errorf("busy reason = %q, want %q", refusal.Reason, queueBusyReason)
	}
	cancelJob(t, boss, first)
	waitJobDetail(t, boss, first, func(d jobDetailAnswer) bool { return d.Finished })
}

func TestShapeUsesSameQueue(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnectionFor(t, boss, "Reporting", "public")
	server.cfg.MaxWorkers = 1
	server.cfg.QueueLimit = 2
	server.cfg.MaxPerUser = 5
	server.cfg.MaxQueueWaitSeconds = 1
	sara := savedUser(t, handler, "sara", "public")

	slow := startAsyncRun(t, boss, `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"slow","async":true}`)
	waitJobDetail(t, boss, slow, func(d jobDetailAnswer) bool { return d.Job.State == jobRunning })

	rec := sara.post(t, "/api/shape", `{"connection_id":"`+id+`","database":"sales","collection":"orders","size":10}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("shape in a busy queue: %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("shape queue answer has no Retry-After")
	}
	if !strings.Contains(rec.Body.String(), "waited too long") {
		t.Errorf("body = %s", rec.Body)
	}
	jobs := listJobs(t, sara).Jobs
	if len(jobs) != 1 || jobs[0].Kind != "shape" || jobs[0].State != jobExpired {
		t.Fatalf("shape queue job = %+v", jobs)
	}
	cancelJob(t, boss, slow)
	waitJobDetail(t, boss, slow, func(d jobDetailAnswer) bool { return d.Finished })
}

func TestOtherUserCannotSeeJobDetail(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	server.cfg.MaxQueueWaitSeconds = 1
	jobID := startAsyncRun(t, boss, `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"private","async":true}`)
	sara := savedUser(t, handler, "sara", "public")
	if rec := sara.get(t, "/api/jobs/"+jobID); rec.Code != http.StatusForbidden {
		t.Fatalf("another account reading the job: %d %s", rec.Code, rec.Body)
	}
	cancelJob(t, boss, jobID)
}

func TestQueueSettingsAreSaved(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	body := `{"idle_minutes":5,"keep_days":30,"keep_runs":25,"preview_rows":200,` +
		`"signin_attempts":10,"audit_days":30,"max_rows":1000000,` +
		`"max_workers":2,"queue_limit":7,"max_queue_wait_seconds":45,"max_per_user":3}`
	if rec := boss.post(t, "/api/settings", body); rec.Code != http.StatusOK {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	if lim := server.jobLimits(); lim.maxWorkers != 2 || lim.queueLimit != 7 || lim.perUser != 3 || lim.maxWait != 45*time.Second {
		t.Fatalf("limits = %+v", lim)
	}
	state := boss.get(t, "/api/state").Body.String()
	for _, want := range []string{`"max_workers":2`, `"queue_limit":7`, `"max_queue_wait_seconds":45`, `"max_per_user":3`} {
		if !strings.Contains(state, want) {
			t.Errorf("state lacks %s", want)
		}
	}
	for _, bad := range []string{
		`{"max_workers":17}`, `{"max_workers":-1}`, `{"queue_limit":101}`,
		`{"max_queue_wait_seconds":601}`, `{"max_per_user":17}`,
	} {
		if rec := boss.post(t, "/api/settings", bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s was accepted: %d", bad, rec.Code)
		}
	}
}

func TestRunTimeoutSettingIsSavedAndValidated(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	body := `{"idle_minutes":5,"keep_days":30,"keep_runs":25,"preview_rows":200,` +
		`"signin_attempts":10,"audit_days":30,"max_rows":1000000,` +
		`"max_workers":1,"queue_limit":4,"max_queue_wait_seconds":60,"max_per_user":1,` +
		`"timeout_seconds":420}`
	rec := boss.post(t, "/api/settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("save timeout: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"timeout_seconds":420`) {
		t.Errorf("save answer lacks timeout_seconds: %s", rec.Body)
	}
	if got := server.timeout(); got != 420*time.Second {
		t.Errorf("run timeout = %v, want 420s", got)
	}
	if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"timeout_seconds":420`) {
		t.Errorf("state lacks timeout_seconds 420: %s", state)
	}

	for _, bad := range []string{`{"timeout_seconds":-1}`, `{"timeout_seconds":3601}`} {
		if rec := boss.post(t, "/api/settings", bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s was accepted: %d", bad, rec.Code)
		}
	}
	for _, want := range []struct {
		body    string
		seconds int
	}{
		{`{"timeout_seconds":1}`, 1},
		{`{"timeout_seconds":3600}`, 3600},
		{`{}`, config.DefaultTimeoutSeconds},
	} {
		if rec := boss.post(t, "/api/settings", want.body); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", want.body, rec.Code, rec.Body)
		}
		if got := server.timeout(); got != time.Duration(want.seconds)*time.Second {
			t.Errorf("%s gave timeout %v, want %ds", want.body, got, want.seconds)
		}
	}
}
