package web

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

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

func TestBusyRunIsRefused(t *testing.T) {
	server, handler := newTestServer(t, "")
	id := saveConnection(t, handler)

	// pretend the one slot is taken by a query that is still running
	server.busy <- struct{}{}
	defer func() { <-server.busy }()

	recorder := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_ROWS"}`)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (%s)", recorder.Code, recorder.Body)
	}
	if !strings.Contains(recorder.Body.String(), "still running") {
		t.Errorf("body = %s", recorder.Body)
	}
}

func TestDownloadHasTheExcelBOM(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	recorder := post(t, handler, "/api/run",
		`{"connection_id":"`+id+`","code":"// FAKE_ROWS","label":"bom","excel":true}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("run: %d %s", recorder.Code, recorder.Body)
	}
	body := recorder.Body.String()
	start := strings.Index(body, `"download":"`)
	if start < 0 {
		t.Fatalf("no download link: %s", body)
	}
	rest := body[start+len(`"download":"`):]
	link := rest[:strings.Index(rest, `"`)]

	csv := get(t, handler, link)
	if !strings.HasPrefix(csv.Body.String(), "\ufeff") {
		t.Errorf("the CSV does not start with a BOM: %q", csv.Body.String()[:10])
	}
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
