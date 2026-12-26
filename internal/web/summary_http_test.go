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
	"net/http"
	"strings"
	"testing"
)

func summaryRequestJSON(t *testing.T, connectionID string, spec summarySpec) string {
	t.Helper()
	encoded, err := json.Marshal(summaryBody{ConnectionID: connectionID, Summary: spec})
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func previewSummarySpec() summarySpec {
	return summarySpec{
		Database:   "sales",
		Collection: "orders",
		Groups:     []summaryGroup{{Path: "status", Kind: "choice"}},
		Metrics:    []summaryMetric{{Op: "count"}},
		Sort:       []summarySort{{Key: "count", Dir: -1}},
		Limit:      100,
	}
}

type summaryScriptAnswer struct {
	OK      bool            `json:"ok"`
	Script  string          `json:"script"`
	Columns []summaryColumn `json:"columns"`
}

func TestSummaryScriptEndpoint(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)
	spec := previewSummarySpec()
	spec.Filters = []summaryFilter{{Path: "status", Kind: "text", Operator: "is", Value: "paid"}}
	rec := post(t, handler, "/api/shape/summary/script", summaryRequestJSON(t, id, spec))
	if rec.Code != http.StatusOK {
		t.Fatalf("script endpoint: %d %s", rec.Code, rec.Body)
	}
	var answer summaryScriptAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if !answer.OK || !strings.Contains(answer.Script, `"$group"`) || !strings.Contains(answer.Script, `"$match"`) {
		t.Fatalf("script answer = %s", rec.Body)
	}
	if len(answer.Columns) != 2 || answer.Columns[0].Key != "status" || answer.Columns[1].Key != "count" {
		t.Fatalf("columns = %+v", answer.Columns)
	}
	if len(listJobs(t, admin(t, handler)).Jobs) != 0 {
		t.Error("generating the script must not submit a job")
	}
}

func TestSummaryWeekStartUsesAdminSetting(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	for _, tc := range []struct {
		day, label string
	}{
		{"saturday", "Saturday"},
		{"sunday", "Sunday"},
		{"monday", "Monday"},
	} {
		t.Run(tc.day, func(t *testing.T) {
			rec := boss.post(t, "/api/settings", `{"week_start":"`+tc.day+`"}`)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"week_start":"`+tc.day+`"`) {
				t.Fatalf("save week_start: %d %s", rec.Code, rec.Body)
			}
			if got := server.weekStart(); got != tc.day {
				t.Errorf("server weekStart = %q, want %q", got, tc.day)
			}
			state := boss.get(t, "/api/state").Body.String()
			if !strings.Contains(state, `"week_start":"`+tc.day+`"`) {
				t.Errorf("state lacks week_start %q: %s", tc.day, state)
			}
			spec := previewSummarySpec()
			spec.Groups = []summaryGroup{{Path: "created_at", Kind: "date", Bucket: "week"}}
			rec = boss.post(t, "/api/shape/summary/script", summaryRequestJSON(t, id, spec))
			if rec.Code != http.StatusOK {
				t.Fatalf("script endpoint: %d %s", rec.Code, rec.Body)
			}
			var answer summaryScriptAnswer
			if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(answer.Script, `"startOfWeek": "`+tc.day+`"`) {
				t.Errorf("script does not use startOfWeek %q:\n%s", tc.day, answer.Script)
			}
			wantColumn := "created_at (week from " + tc.label + ", UTC)"
			if len(answer.Columns) != 2 || answer.Columns[0].Label != wantColumn {
				t.Errorf("columns = %+v, want %q", answer.Columns, wantColumn)
			}
		})
	}
}

func TestSummaryScriptValidationErrors(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)
	cases := []struct {
		name string
		body string
		code int
		want string
	}{
		{"array group", summaryRequestJSON(t, id, summarySpec{
			Database: "sales", Collection: "orders",
			Groups:  []summaryGroup{{Path: "tags", Kind: "list"}},
			Metrics: []summaryMetric{{Op: "count"}},
		}), http.StatusBadRequest, "array or object"},
		{"bad metric", summaryRequestJSON(t, id, summarySpec{
			Database: "sales", Collection: "orders",
			Groups:  []summaryGroup{{Path: "status", Kind: "text"}},
			Metrics: []summaryMetric{{Op: "sum", Path: "status", Kind: "text"}},
		}), http.StatusBadRequest, "not numeric"},
		{"no connection", summaryRequestJSON(t, "missing", previewSummarySpec()), http.StatusNotFound, "pick a data source"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := post(t, handler, "/api/shape/summary/script", tc.body)
			if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
				t.Errorf("answer = %d %s, want %d and %q", rec.Code, rec.Body, tc.code, tc.want)
			}
		})
	}
	rec := get(t, handler, "/api/shape/summary/script")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET script = %d, want 405", rec.Code)
	}
}

func TestSummaryPreviewReturnsRowsAndColumns(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	rec := boss.post(t, "/api/shape/summary/preview", summaryRequestJSON(t, id, previewSummarySpec()))
	if rec.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body)
	}
	var answer struct {
		OK         bool            `json:"ok"`
		JobID      string          `json:"job_id"`
		Script     string          `json:"script"`
		Columns    []summaryColumn `json:"columns"`
		Rows       [][]string      `json:"rows"`
		RowCount   int             `json:"row_count"`
		DurationMS int64           `json:"duration_ms"`
		EmptyNote  string          `json:"empty_note"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if !answer.OK || answer.JobID == "" || answer.DurationMS <= 0 {
		t.Fatalf("preview answer = %s", rec.Body)
	}
	if !strings.Contains(answer.Script, "// mongoscoop summary") {
		t.Errorf("preview answer lacks the generated script: %s", rec.Body)
	}
	if answer.RowCount != 2 || len(answer.Rows) != 2 {
		t.Fatalf("rows = %d %v, want 2", answer.RowCount, answer.Rows)
	}
	if answer.Rows[0][0] != "paid" || answer.Rows[0][1] != "3" || answer.Rows[1][0] != "new" || answer.Rows[1][1] != "1" {
		t.Errorf("preview rows = %v", answer.Rows)
	}
	if len(answer.Columns) != 2 || answer.Columns[0].Label != "status" || answer.Columns[1].Label != "Count of rows" {
		t.Errorf("preview columns = %+v", answer.Columns)
	}
	if answer.EmptyNote != "" {
		t.Errorf("non-empty preview has empty_note %q", answer.EmptyNote)
	}
	// A preview saves no file or History record.
	if runs, err := server.runs.list(); err != nil || len(runs) != 0 {
		t.Fatalf("preview left history records: %v, %d", err, len(runs))
	}
	jobs := listJobs(t, boss).Jobs
	found := false
	for _, job := range jobs {
		if job.Kind == "summary" {
			found = true
			if job.State != jobDone {
				t.Errorf("summary job state = %q, want done", job.State)
			}
		}
	}
	if !found {
		t.Errorf("summary preview did not use the shared job queue: %+v", jobs)
	}
}

func TestSummaryPreviewEmptyResultIsNotAnError(t *testing.T) {
	t.Setenv("FAKE_SUMMARY_EMPTY", "1")
	handler := newServer(t, "")
	id := saveConnection(t, handler)
	rec := post(t, handler, "/api/shape/summary/preview", summaryRequestJSON(t, id, previewSummarySpec()))
	if rec.Code != http.StatusOK {
		t.Fatalf("empty preview: %d %s", rec.Code, rec.Body)
	}
	var answer struct {
		OK        bool            `json:"ok"`
		Rows      [][]string      `json:"rows"`
		RowCount  int             `json:"row_count"`
		Columns   []summaryColumn `json:"columns"`
		EmptyNote string          `json:"empty_note"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if !answer.OK || answer.RowCount != 0 || len(answer.Rows) != 0 {
		t.Fatalf("empty answer = %s", rec.Body)
	}
	if !strings.Contains(strings.ToLower(answer.EmptyNote), "no documents matched") {
		t.Errorf("empty note = %q, want a clear note", answer.EmptyNote)
	}
	if len(answer.Columns) != 2 {
		t.Errorf("an empty preview should still name its columns: %+v", answer.Columns)
	}
}

func TestSummaryPreviewUsesRunTimeoutAndRemedy(t *testing.T) {
	t.Setenv("FAKE_SUMMARY_SLOW", "1")
	server, handler := newTestServer(t, "")
	id := saveConnection(t, handler)
	server.cfg.TimeoutSeconds = 1
	rec := post(t, handler, "/api/shape/summary/preview", summaryRequestJSON(t, id, previewSummarySpec()))
	if rec.Code != http.StatusOK {
		t.Fatalf("slow preview: %d %s", rec.Code, rec.Body)
	}
	var answer struct {
		OK         bool   `json:"ok"`
		Error      string `json:"error"`
		ErrorKind  string `json:"error_kind"`
		ErrorTitle string `json:"error_title"`
		Remedy     string `json:"remedy"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.OK || !strings.Contains(strings.ToLower(answer.Error), "time limit") {
		t.Fatalf("timeout answer = %s", rec.Body)
	}
	if answer.ErrorKind != "timeout" || answer.ErrorTitle == "" || answer.Remedy == "" {
		t.Errorf("timeout answer lacks the remedy surface: %s", rec.Body)
	}
}

func TestSummaryPreviewBusySlotMatchesRunQueue(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnectionFor(t, boss, "Reporting", "public")
	server.cfg.MaxWorkers = 1
	server.cfg.QueueLimit = 2
	server.cfg.MaxPerUser = 1
	server.cfg.MaxQueueWaitSeconds = 1

	slow := startAsyncRun(t, boss, `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"slow","async":true}`)
	waitJobDetail(t, boss, slow, func(d jobDetailAnswer) bool { return d.Job.State == jobRunning })

	rec := boss.post(t, "/api/shape/summary/preview", summaryRequestJSON(t, id, previewSummarySpec()))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("busy preview: %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("busy preview has no Retry-After")
	}
	var answer struct {
		OK        bool   `json:"ok"`
		Error     string `json:"error"`
		Reason    string `json:"reason"`
		ErrorKind string `json:"error_kind"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.OK || answer.Reason != queueBusyReason || !strings.Contains(answer.Error, "already have a job") {
		t.Errorf("busy answer = %s", rec.Body)
	}
	if answer.ErrorKind == "" {
		t.Errorf("busy answer lacks the remedy surface: %s", rec.Body)
	}
	cancelJob(t, boss, slow)
	waitJobDetail(t, boss, slow, func(d jobDetailAnswer) bool { return d.Finished })
}

func TestSummaryPreviewHonorsMaxRows(t *testing.T) {
	server, handler := newTestServer(t, "")
	id := saveConnection(t, handler)
	server.cfg.MaxRows = 1
	spec := previewSummarySpec()
	spec.Limit = 1
	rec := post(t, handler, "/api/shape/summary/preview", summaryRequestJSON(t, id, spec))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("max rows preview: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "has 2 rows and the limit is 1") || !strings.Contains(rec.Body.String(), `"remedy"`) {
		t.Errorf("max rows answer = %s", rec.Body)
	}
}

func TestSummaryPreviewWaitsInQueueAndExpires(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnectionFor(t, boss, "Reporting", "public")
	server.cfg.MaxWorkers = 1
	server.cfg.QueueLimit = 2
	server.cfg.MaxPerUser = 5
	server.cfg.MaxQueueWaitSeconds = 1

	slow := startAsyncRun(t, boss, `{"connection_id":"`+id+`","code":"// FAKE_SLOW","label":"slow","async":true}`)
	waitJobDetail(t, boss, slow, func(d jobDetailAnswer) bool { return d.Job.State == jobRunning })
	rec := boss.post(t, "/api/shape/summary/preview", summaryRequestJSON(t, id, previewSummarySpec()))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("queued preview: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "waited too long") || !strings.Contains(rec.Body.String(), `"remedy"`) {
		t.Errorf("queue expiry answer = %s", rec.Body)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("queue expiry answer has no Retry-After")
	}
	cancelJob(t, boss, slow)
	waitJobDetail(t, boss, slow, func(d jobDetailAnswer) bool { return d.Finished })
}
