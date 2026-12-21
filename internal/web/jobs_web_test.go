package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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
