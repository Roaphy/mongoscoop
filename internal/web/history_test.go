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
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// sheetXML reads the sheet out of a downloaded Excel file, so a test can look at
// the cells the way Excel does.
func sheetXML(t *testing.T, file []byte) string {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatalf("the download is not an Excel file: %v", err)
	}
	for _, part := range archive.File {
		if part.Name != "xl/worksheets/sheet1.xml" {
			continue
		}
		reader, err := part.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = reader.Close() }()
		data, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	t.Fatal("the Excel file has no sheet")
	return ""
}

// The history is what a business user scrolls back through; it must not grow
// without bound and must not leave orphaned CSVs behind.
func TestHistoryKeepsOnlyTheNewestRuns(t *testing.T) {
	server, _ := newTestServer(t, "")

	for i := 0; i < keepRuns+5; i++ {
		record := runRecord{
			ID:        fmt.Sprintf("20260101-%06d-abcd", i),
			Label:     "query",
			StartedAt: time.Now().UTC(),
			Rows:      1,
		}
		if err := server.runs.add(record, []byte("a\n1\n")); err != nil {
			t.Fatal(err)
		}
	}

	runs, err := server.runs.list()
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != keepRuns {
		t.Fatalf("history = %d entries, want %d", len(runs), keepRuns)
	}
	if runs[0].ID != fmt.Sprintf("20260101-%06d-abcd", keepRuns+4) {
		t.Errorf("newest entry = %s", runs[0].ID)
	}

	if _, err := os.Stat(server.runs.csvPath("20260101-000000-abcd")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the CSV of a pruned run is still on disk")
	}
	if _, err := os.Stat(server.runs.csvPath(runs[0].ID)); err != nil {
		t.Errorf("the CSV of the newest run is missing: %v", err)
	}
}

// The administrator sets how many days the history is kept; a run past that is
// dropped with its CSV when anyone opens the page.
func TestHistoryOlderThanTheKeepDaysIsDropped(t *testing.T) {
	server, handler := newTestServer(t, "")

	old := runRecord{ID: "20250101-000000-old1", Label: "old", StartedAt: time.Now().UTC().AddDate(0, 0, -40), Rows: 1}
	new := runRecord{ID: "20260101-000000-new1", Label: "new", StartedAt: time.Now().UTC().AddDate(0, 0, -2), Rows: 1}
	for _, record := range []runRecord{old, new} {
		if err := server.runs.add(record, []byte("a\n1\n")); err != nil {
			t.Fatal(err)
		}
	}

	// A setting of 0 keeps everything, however old.
	if gone, err := server.runs.prune(0); err != nil || gone != 0 {
		t.Fatalf("prune with 0: %d gone, %v", gone, err)
	}
	if gone, err := server.runs.prune(30); err != nil || gone != 1 {
		t.Fatalf("prune with 30: %d gone, %v", gone, err)
	}
	if _, err := os.Stat(server.runs.csvPath(old.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Error("the CSV of an old run is still on disk")
	}
	if _, err := os.Stat(server.runs.csvPath(new.ID)); err != nil {
		t.Errorf("a fresh run lost its CSV: %v", err)
	}

	// The setting is applied when the page is opened, not only when it is saved.
	another := runRecord{ID: "20250101-000001-old2", Label: "old", StartedAt: time.Now().UTC().AddDate(0, 0, -10), Rows: 1}
	if err := server.runs.add(another, []byte("a\n1\n")); err != nil {
		t.Fatal(err)
	}
	server.cfg.KeepDays = 7
	state := get(t, handler, "/api/state")
	if strings.Contains(state.Body.String(), another.ID) {
		t.Errorf("a run past the keep days is still listed: %s", state.Body)
	}
	if !strings.Contains(state.Body.String(), new.ID) {
		t.Errorf("a run inside the keep days was dropped: %s", state.Body)
	}
}

// One run can go without touching the rest of the history.
func TestHistoryCanDeleteOneRun(t *testing.T) {
	server, handler := newTestServer(t, "")

	for i := 0; i < 3; i++ {
		record := runRecord{
			ID:        fmt.Sprintf("20260103-%06d-abcd", i),
			Label:     "query",
			StartedAt: time.Now().UTC(),
			Rows:      1,
		}
		if err := server.runs.add(record, []byte("a\n1\n")); err != nil {
			t.Fatal(err)
		}
	}

	if recorder := post(t, handler, "/api/runs/delete", `{"mode":"one","id":"nope"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("an unacceptable id: %d", recorder.Code)
	}

	recorder := post(t, handler, "/api/runs/delete", `{"mode":"one","id":"20260103-000001-abcd"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("delete one: %d %s", recorder.Code, recorder.Body)
	}
	if !strings.Contains(recorder.Body.String(), `"deleted":1`) {
		t.Errorf("body = %s", recorder.Body)
	}
	runs, err := server.runs.list()
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("history = %d entries, want 2", len(runs))
	}
	if _, err := os.Stat(server.runs.csvPath("20260103-000001-abcd")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the CSV of the deleted run is still on disk")
	}
	if _, err := os.Stat(server.runs.csvPath("20260103-000000-abcd")); err != nil {
		t.Errorf("another run lost its CSV: %v", err)
	}
}

// The clean-up lives in the page, because the person running it is not expected
// to delete files over SSH. Empty runs, one run and the whole history are the cases.
func TestHistoryCanDeleteEmptyRunsAndBeCleared(t *testing.T) {
	server, handler := newTestServer(t, "")

	for i, rows := range []int{2, 0, 3, 0} {
		record := runRecord{
			ID:        fmt.Sprintf("20260102-%06d-abcd", i),
			Label:     "query",
			StartedAt: time.Now().UTC(),
			Rows:      rows,
		}
		csv := []byte("a\n1\n2\n")
		if rows == 0 {
			csv = []byte("a\n")
		}
		if err := server.runs.add(record, csv); err != nil {
			t.Fatal(err)
		}
	}

	if recorder := post(t, handler, "/api/runs/delete", `{"mode":"nonsense"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("an unknown mode: %d", recorder.Code)
	}

	recorder := post(t, handler, "/api/runs/delete", `{"mode":"empty"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("delete empty: %d %s", recorder.Code, recorder.Body)
	}
	if !strings.Contains(recorder.Body.String(), `"deleted":2`) {
		t.Errorf("body = %s", recorder.Body)
	}
	runs, err := server.runs.list()
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("history = %d entries, want 2", len(runs))
	}
	if _, err := os.Stat(server.runs.csvPath("20260102-000001-abcd")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the CSV of an empty run is still on disk")
	}
	if _, err := os.Stat(server.runs.csvPath("20260102-000000-abcd")); err != nil {
		t.Errorf("a run with rows lost its CSV: %v", err)
	}

	recorder = post(t, handler, "/api/runs/delete", `{"mode":"all"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("clear: %d %s", recorder.Code, recorder.Body)
	}
	if runs, err := server.runs.list(); err != nil || len(runs) != 0 {
		t.Fatalf("history after clear: %v, %d entries", err, len(runs))
	}
	if _, err := os.Stat(server.runs.csvPath("20260102-000000-abcd")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the CSV of a cleared run is still on disk")
	}
	if listed := get(t, handler, "/api/runs"); !strings.Contains(listed.Body.String(), `"runs":[]`) {
		t.Errorf("the API still lists runs: %s", listed.Body)
	}

	// clearing twice is not an error, it just deletes nothing
	if recorder := post(t, handler, "/api/runs/delete", `{"mode":"all"}`); recorder.Code != http.StatusOK ||
		!strings.Contains(recorder.Body.String(), `"deleted":0`) {
		t.Errorf("clearing an empty history: %d %s", recorder.Code, recorder.Body)
	}
}

func TestFullQueueIsRefused(t *testing.T) {
	server, handler := newTestServer(t, "")
	id := saveConnection(t, handler)
	server.cfg.MaxWorkers = 1
	server.cfg.QueueLimit = 1
	server.cfg.MaxPerUser = 5
	lim := server.jobLimits()
	// One job on the worker and one in the queue fill the queue.
	if _, err := server.jobs.submit("other", "run", "one", "Reporting", lim); err != nil {
		t.Fatal(err)
	}
	if _, err := server.jobs.submit("other2", "run", "two", "Reporting", lim); err != nil {
		t.Fatal(err)
	}

	recorder := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_ROWS"}`)
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 (%s)", recorder.Code, recorder.Body)
	}
	if recorder.Header().Get("Retry-After") == "" {
		t.Error("the full queue answer has no Retry-After")
	}
	if !strings.Contains(recorder.Body.String(), "queue is full") {
		t.Errorf("body = %s", recorder.Body)
	}
}

// Every run is an Excel file, and the download says so in its type and its name.
func TestDownloadIsAnExcelFile(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	recorder := post(t, handler, "/api/run",
		`{"connection_id":"`+id+`","code":"// FAKE_ROWS","label":"excel"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("run: %d %s", recorder.Code, recorder.Body)
	}
	file := get(t, handler, downloadLink(t, recorder.Body.String()))
	if kind := file.Header().Get("Content-Type"); kind != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" {
		t.Errorf("content type = %q", kind)
	}
	if !bytes.HasPrefix(file.Body.Bytes(), []byte("PK")) {
		t.Errorf("the download is not an Excel file: %q", file.Body.Bytes()[:10])
	}
	if name := file.Header().Get("Content-Disposition"); !strings.Contains(name, ".xlsx") {
		t.Errorf("the file name is not an Excel name: %q", name)
	}
}

// A code like 007 keeps its zeros in the Excel file, and the history says the run
// holds an Excel file, so the download is not a surprise.
func TestDownloadKeepsLeadingZeros(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	recorder := post(t, handler, "/api/run",
		`{"connection_id":"`+id+`","code":"// FAKE_ZEROS","label":"zeros"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("run: %d %s", recorder.Code, recorder.Body)
	}
	body := recorder.Body.String()
	if !strings.Contains(body, `"excel":true`) {
		t.Errorf("the history does not say the run holds an Excel file: %s", body)
	}
	sheet := sheetXML(t, get(t, handler, downloadLink(t, body)).Body.Bytes())
	if !strings.Contains(sheet, `<t xml:space="preserve">007</t>`) {
		t.Errorf("007 was not kept as text: %s", sheet)
	}
	if !strings.Contains(sheet, `<t xml:space="preserve">0042</t>`) {
		t.Errorf("0042 was not kept as text: %s", sheet)
	}
	if strings.Contains(sheet, "<f>") {
		t.Errorf("a cell holds a formula: %s", sheet)
	}
}

// A run belongs to the server, not to the open page. Closing the page cancels
// the request, and the run must still finish and reach the history, or the work
// is lost every time someone shuts the laptop.
func TestRunFinishesWhenThePageIsClosed(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)
	me := admin(t, handler)

	// A page that is already gone before the run starts: its request is done.
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	request := httptest.NewRequest(http.MethodPost, "/api/run",
		strings.NewReader(`{"connection_id":"`+id+`","code":"// FAKE_ROWS","label":"closed page"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(me.cookie)
	handler.ServeHTTP(httptest.NewRecorder(), request.WithContext(gone))

	body := get(t, handler, "/api/runs").Body.String()
	if !strings.Contains(body, `"label":"closed page"`) {
		t.Errorf("the run of a closed page is not in the history: %s", body)
	}
	if !strings.Contains(body, `"rows":2`) {
		t.Errorf("the run of a closed page has no rows: %s", body)
	}
}

// downloadLink is the /api/runs/<id>/csv path in a run answer.
func downloadLink(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, `"download":"`)
	if start < 0 {
		t.Fatalf("no download link: %s", body)
	}
	rest := body[start+len(`"download":"`):]
	return rest[:strings.Index(rest, `"`)]
}

func TestRunIDsOutsideTheStoreAreRefused(t *testing.T) {
	handler := newServer(t, "")
	for _, path := range []string{
		"/api/runs/nope/csv",
		"/api/runs/../../etc/passwd/csv",
		"/api/runs/20260101-000000-abcd/csv",
		"/api/runs/20260101-000000-abcd/other",
	} {
		if recorder := get(t, handler, path); recorder.Code == http.StatusOK {
			t.Errorf("%s was served", path)
		}
	}
}

func TestScriptsAreSavedRenamedAndDeleted(t *testing.T) {
	handler := newServer(t, "")

	recorder := post(t, handler, "/api/script", `{"name":"","code":"emit([]);"}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("a script without a name: %d", recorder.Code)
	}

	recorder = post(t, handler, "/api/script", `{"name":"Paid orders","code":"emit([]);"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("save: %d %s", recorder.Code, recorder.Body)
	}
	var saved struct {
		ID string `json:"id"`
	}
	if err := jsonUnmarshal(recorder.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.ID == "" {
		t.Fatal("no id came back")
	}

	// the same id updates in place instead of adding a second entry
	recorder = post(t, handler, "/api/script", `{"id":"`+saved.ID+`","name":"Paid orders v2","code":"emit([{a:1}]);"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("update: %d %s", recorder.Code, recorder.Body)
	}
	state := get(t, handler, "/api/state")
	if strings.Count(state.Body.String(), `"id":"`+saved.ID+`"`) != 1 {
		t.Errorf("the script was duplicated: %s", state.Body)
	}
	if !strings.Contains(state.Body.String(), "Paid orders v2") {
		t.Errorf("the rename did not stick: %s", state.Body)
	}

	// A second script with the name in use is refused, whatever the case.
	recorder = post(t, handler, "/api/script", `{"name":"paid ORDERS V2","code":"emit([]);"}`)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "already exists") {
		t.Fatalf("a duplicate name: %d %s", recorder.Code, recorder.Body)
	}

	recorder = post(t, handler, "/api/script/delete", `{"id":"`+saved.ID+`"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", recorder.Code, recorder.Body)
	}
	recorder = post(t, handler, "/api/script/delete", `{"id":"`+saved.ID+`"}`)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("deleting twice: %d", recorder.Code)
	}
}

func TestConnectionDelete(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	if recorder := post(t, handler, "/api/connection/delete", `{"id":"missing"}`); recorder.Code != http.StatusNotFound {
		t.Errorf("deleting an unknown connection: %d", recorder.Code)
	}
	if recorder := post(t, handler, "/api/connection/delete", `{"id":"`+id+`"}`); recorder.Code != http.StatusOK {
		t.Errorf("delete: %d %s", recorder.Code, recorder.Body)
	}
	if state := get(t, handler, "/api/state"); strings.Contains(state.Body.String(), id) {
		t.Errorf("the connection is still listed: %s", state.Body)
	}
}

func TestWrongMethodIsRefused(t *testing.T) {
	handler := newServer(t, "")
	recorder := get(t, handler, "/api/run")
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", recorder.Code)
	}
}

func TestEmptyScriptIsRefusedBeforeSomethingRuns(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	recorder := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"   "}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "script") {
		t.Errorf("body = %s", recorder.Body)
	}
}
