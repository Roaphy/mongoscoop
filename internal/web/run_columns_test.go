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
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func runForColumnsTest(t *testing.T, c *client, connectionID, code, format string) (string, runRecord) {
	t.Helper()
	payload := map[string]any{"connection_id": connectionID, "code": code, "label": "column test"}
	if format != "" {
		payload["format"] = format
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	rec := c.post(t, "/api/run", string(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("run: %d %s", rec.Code, rec.Body)
	}
	var answer struct {
		Run runRecord `json:"run"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	if answer.Run.ID == "" {
		t.Fatalf("the run answer has no id: %s", rec.Body)
	}
	return answer.Run.ID, answer.Run
}

func setRunColumns(t *testing.T, c *client, id string, columns []runColumn) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]any{"id": id, "columns": columns})
	if err != nil {
		t.Fatal(err)
	}
	return c.post(t, "/api/runs/columns", string(body))
}

func TestRunColumnLayoutRebuildsExcelFromSavedRows(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	connectionID := saveConnection(t, handler)
	runID, record := runForColumnsTest(t, boss, connectionID, "// FAKE_TYPED", "")

	if len(record.ColumnLayout) != 6 {
		t.Fatalf("default layout = %+v, want 6 columns", record.ColumnLayout)
	}
	if len(record.AvailableColumns) != 6 {
		t.Fatalf("available columns = %v, want 6", record.AvailableColumns)
	}
	rowsPath := server.runs.rowsPath(runID)
	before, err := os.ReadFile(rowsPath)
	if err != nil {
		t.Fatalf("the private row store is missing: %v", err)
	}
	if runtime.GOOS != "windows" {
		if info, err2 := os.Stat(rowsPath); err2 != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("row store mode = %v, err %v; want 0600", info.Mode().Perm(), err2)
		}
	}

	// The canonical file is private: not a download, and not in the state or history APIs.
	for _, path := range []string{"/api/runs/" + runID + "/.rows.json", "/api/runs/" + runID + "/rows.json"} {
		if rec := boss.get(t, path); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", path, rec.Code)
		}
	}
	state := boss.get(t, "/api/state").Body.String()
	history := boss.get(t, "/api/runs").Body.String()
	for _, secret := range []string{"13200001620261100021", "2026-11-10T10:00:00.000Z"} {
		if strings.Contains(state, secret) || strings.Contains(history, secret) {
			t.Errorf("canonical row data %q leaked through state or history", secret)
		}
	}

	layout := []runColumn{
		{Source: "long_id", Name: "Invoice ID"},
		{Source: "when", Name: "Created"},
		{Source: "amount", Name: "Total"},
		{Source: "code", Name: "Code"},
		{Source: "tags", Name: "Tags"},
		{Source: "note", Name: "Memo"},
	}
	// Applying a layout must not need mongosh again.
	server.cfg.MongoshBin = "missing-mongosh-for-layout-test"
	rec := setRunColumns(t, boss, runID, layout)
	if rec.Code != http.StatusOK {
		t.Fatalf("save layout: %d %s", rec.Code, rec.Body)
	}
	var saved struct {
		Run runRecord `json:"run"`
	}
	if err2 := json.Unmarshal(rec.Body.Bytes(), &saved); err2 != nil {
		t.Fatal(err2)
	}
	if saved.Run.Columns != len(layout) || len(saved.Run.ColumnLayout) != len(layout) {
		t.Errorf("saved run columns = %d, layout = %+v", saved.Run.Columns, saved.Run.ColumnLayout)
	}
	after, err := os.ReadFile(rowsPath)
	if err != nil {
		t.Fatalf("the row store vanished after a layout save: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Error("saving a layout changed the canonical rows")
	}

	file := boss.get(t, "/api/runs/"+runID+"/csv")
	if file.Code != http.StatusOK {
		t.Fatalf("download after layout: %d %s", file.Code, file.Body)
	}
	sheet := sheetXML(t, file.Body.Bytes())
	last := -1
	for _, header := range []string{"Invoice ID", "Created", "Total", "Code", "Tags", "Memo"} {
		pos := strings.Index(sheet, `<t xml:space="preserve">`+header+`</t>`)
		if pos < 0 {
			t.Fatalf("the rebuilt sheet is missing header %q: %s", header, sheet)
		}
		if pos < last {
			t.Errorf("header %q is out of order", header)
		}
		last = pos
	}
	for _, want := range []string{
		`<t xml:space="preserve">13200001620261100021</t>`,
		`<t xml:space="preserve">007</t>`,
		`<t xml:space="preserve">0042</t>`,
		`<c r="C2"><v>12.5</v></c>`,
		`<c r="C3"><v>7</v></c>`,
		`<t xml:space="preserve">2026-11-10T10:00:00.000Z</t>`,
		`<t xml:space="preserve">["a","b"]</t>`,
		`<t xml:space="preserve">first</t>`,
	} {
		if !strings.Contains(sheet, want) {
			t.Errorf("the rebuilt sheet lacks %s: %s", want, sheet)
		}
	}
	if strings.Contains(sheet, `r="F3"`) {
		t.Errorf("a missing field made a cell instead of a blank: %s", sheet)
	}
}

func TestRunColumnLayoutRebuildsCSVAndProtectsRenamedHeaders(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	connectionID := saveConnection(t, handler)
	runID, record := runForColumnsTest(t, boss, connectionID, "// FAKE_ZEROS", "csv")
	if record.Excel {
		t.Fatal("a CSV run is marked as Excel")
	}
	server.cfg.MongoshBin = "missing-mongosh-for-layout-test"

	layout := []runColumn{
		{Source: "amount", Name: "Amount"},
		{Source: "invoice", Name: "=SUM(A1:A2)"},
	}
	if rec := setRunColumns(t, boss, runID, layout); rec.Code != http.StatusOK {
		t.Fatalf("save layout: %d %s", rec.Code, rec.Body)
	}
	file := boss.get(t, "/api/runs/"+runID+"/csv")
	if file.Code != http.StatusOK {
		t.Fatalf("CSV download: %d %s", file.Code, file.Body)
	}
	if kind := file.Header().Get("Content-Type"); !strings.Contains(kind, "text/csv") {
		t.Errorf("Content-Type = %q", kind)
	}
	records, err := csv.NewReader(bytes.NewReader(file.Body.Bytes())).ReadAll()
	if err != nil {
		t.Fatalf("reading rebuilt CSV: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("CSV lines = %d, want 3: %v", len(records), records)
	}
	if got := strings.Join(records[0], ","); got != `Amount,'=SUM(A1:A2)` {
		t.Errorf("CSV header = %q", got)
	}
	if strings.Join(records[1], ",") != "12.5,007" || strings.Join(records[2], ",") != "7,0042" {
		t.Errorf("CSV rows = %v", records[1:])
	}

	// Deselecting a column leaves only the selected one in the next rebuild.
	one := []runColumn{{Source: "invoice", Name: "Invoice"}}
	if rec := setRunColumns(t, boss, runID, one); rec.Code != http.StatusOK {
		t.Fatalf("save single column: %d %s", rec.Code, rec.Body)
	}
	file = boss.get(t, "/api/runs/"+runID+"/csv")
	records, err = csv.NewReader(bytes.NewReader(file.Body.Bytes())).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 3 || len(records[0]) != 1 || records[0][0] != "Invoice" ||
		records[1][0] != "007" || records[2][0] != "0042" {
		t.Errorf("CSV after deselect = %v", records)
	}
}

func TestRunColumnLayoutPermissionsAndValidation(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	sara := savedUser(t, handler, "sara", "sales")
	omar := savedUser(t, handler, "omar", "ops")
	connectionID := saveConnectionFor(t, boss, "Sales source", "sales")
	runID, _ := runForColumnsTest(t, sara, connectionID, "// FAKE_ROWS", "")
	valid := []runColumn{
		{Source: "customer.name", Name: "Customer"},
		{Source: "name", Name: "Name"},
		{Source: "total", Name: "Total"},
	}

	if rec := setRunColumns(t, boss, "20260101-000000-abcd", valid); rec.Code != http.StatusNotFound {
		t.Errorf("unknown run = %d, want 404", rec.Code)
	}
	if rec := setRunColumns(t, omar, runID, valid); rec.Code != http.StatusForbidden {
		t.Errorf("another user = %d, want 403", rec.Code)
	}
	if rec := sara.post(t, "/api/runs/share", `{"id":"`+runID+`","visibility":"public"}`); rec.Code != http.StatusOK {
		t.Fatalf("share run: %d %s", rec.Code, rec.Body)
	}
	if rec := omar.get(t, "/api/runs/"+runID+"/csv"); rec.Code != http.StatusOK {
		t.Fatalf("shared download = %d", rec.Code)
	}
	if rec := setRunColumns(t, omar, runID, valid); rec.Code != http.StatusForbidden {
		t.Errorf("shared viewer = %d, want 403", rec.Code)
	}
	if rec := setRunColumns(t, boss, runID, valid); rec.Code != http.StatusOK {
		t.Errorf("administrator edit = %d %s", rec.Code, rec.Body)
	}
	// A shared viewer downloads the owner's saved layout.
	shared := omar.get(t, "/api/runs/"+runID+"/csv")
	if shared.Code != http.StatusOK {
		t.Fatalf("shared download after layout = %d", shared.Code)
	}
	if sheet := sheetXML(t, shared.Body.Bytes()); !strings.Contains(sheet, `<t xml:space="preserve">Customer</t>`) {
		t.Errorf("a shared download ignored the saved layout: %s", sheet)
	}

	badCases := []struct {
		name string
		cols []runColumn
		want string
	}{
		{"empty name", []runColumn{{Source: "name", Name: "  "}}, "empty"},
		{"duplicate name", []runColumn{{Source: "name", Name: "Amount"}, {Source: "total", Name: "amount"}}, "duplicate"},
		{"unknown column", []runColumn{{Source: "missing", Name: "Missing"}}, "unknown"},
		{"name too long", []runColumn{{Source: "name", Name: strings.Repeat("a", 121)}}, "120"},
		{"duplicate source", []runColumn{{Source: "name", Name: "One"}, {Source: "name", Name: "Two"}}, "more than once"},
	}
	for _, tc := range badCases {
		rec := setRunColumns(t, boss, runID, tc.cols)
		if rec.Code != http.StatusBadRequest || !strings.Contains(strings.ToLower(rec.Body.String()), tc.want) {
			t.Errorf("%s = %d %s, want 400 with %q", tc.name, rec.Code, rec.Body, tc.want)
		}
	}
	many := make([]runColumn, 201)
	for i := range many {
		many[i] = runColumn{Source: "name", Name: fmt.Sprintf("Col %d", i)}
	}
	if rec := setRunColumns(t, boss, runID, many); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "too many") {
		t.Errorf("too many columns = %d %s, want 400", rec.Code, rec.Body)
	}

	// A failed layout leaves the previous download in place.
	sheet := sheetXML(t, boss.get(t, "/api/runs/"+runID+"/csv").Body.Bytes())
	if !strings.Contains(sheet, `<t xml:space="preserve">Customer</t>`) {
		t.Errorf("the previous layout was lost after bad requests: %s", sheet)
	}

	// A run from before the canonical store cannot be edited; its old download still works.
	legacyID := "20260101-000000-abcd"
	if err := server.runs.add(runRecord{
		ID: legacyID, Label: "legacy", StartedAt: time.Now().UTC(), Rows: 1, Columns: 1, Excel: true,
	}, []byte("legacy-file")); err != nil {
		t.Fatal(err)
	}
	if rec := setRunColumns(t, boss, legacyID, []runColumn{{Source: "name", Name: "Name"}}); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "missing") {
		t.Errorf("legacy layout edit = %d %s, want 409 with missing row store", rec.Code, rec.Body)
	}
	if rec := boss.get(t, "/api/runs/"+legacyID+"/csv"); rec.Code != http.StatusOK || rec.Body.String() != "legacy-file" {
		t.Errorf("legacy download after refused layout = %d %q", rec.Code, rec.Body)
	}

	// If the private row store disappears, the layout request says so clearly
	// and the original stored file stays downloadable.
	lostID, _ := runForColumnsTest(t, sara, connectionID, "// FAKE_ROWS", "")
	if err := os.Remove(server.runs.rowsPath(lostID)); err != nil {
		t.Fatal(err)
	}
	if rec := setRunColumns(t, boss, lostID, valid); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "missing") {
		t.Errorf("layout edit with no row store = %d %s, want 409 with missing row store", rec.Code, rec.Body)
	}
	if rec := boss.get(t, "/api/runs/"+lostID+"/csv"); rec.Code != http.StatusOK {
		t.Errorf("original download after missing row store = %d", rec.Code)
	} else if sheet := sheetXML(t, rec.Body.Bytes()); !strings.Contains(sheet, `<t xml:space="preserve">customer.name</t>`) {
		t.Errorf("the fallback download lost the original columns: %s", sheet)
	}
}

func TestRunCanonicalRowsAreRemovedWithTheRun(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	connectionID := saveConnection(t, handler)

	runID, _ := runForColumnsTest(t, boss, connectionID, "// FAKE_ROWS", "")
	path := server.runs.rowsPath(runID)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("row store missing: %v", err)
	}
	if rec := boss.post(t, "/api/runs/delete", `{"mode":"one","id":"`+runID+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("delete one: %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("row store of a deleted run is still on disk: %v", err)
	}

	runID, _ = runForColumnsTest(t, boss, connectionID, "// FAKE_ROWS", "")
	path = server.runs.rowsPath(runID)
	if rec := boss.post(t, "/api/runs/delete", `{"mode":"all"}`); rec.Code != http.StatusOK {
		t.Fatalf("clear history: %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("row store after clear is still on disk: %v", err)
	}

	old := runRecord{ID: "20250101-000000-old1", StartedAt: time.Now().UTC().AddDate(0, 0, -40), Rows: 1, Excel: true}
	if err := server.runs.addWithRows(old, []byte("old"), []byte(`{"columns":["a"],"rows":[{"a":"x"}]}`)); err != nil {
		t.Fatal(err)
	}
	oldPath := server.runs.rowsPath(old.ID)
	if _, err := server.runs.prune(30); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(oldPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("row store of an aged-out run is still on disk: %v", err)
	}

	server.runs.setKeep(1)
	first := runRecord{ID: "20260101-000000-one1", StartedAt: time.Now().UTC(), Rows: 1, Excel: true}
	second := runRecord{ID: "20260101-000001-two2", StartedAt: time.Now().UTC(), Rows: 1, Excel: true}
	if err := server.runs.addWithRows(first, []byte("one"), []byte(`{"columns":["a"],"rows":[{"a":"1"}]}`)); err != nil {
		t.Fatal(err)
	}
	if err := server.runs.addWithRows(second, []byte("two"), []byte(`{"columns":["a"],"rows":[{"a":"2"}]}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(server.runs.rowsPath(first.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("row store of a trimmed run is still on disk: %v", err)
	}
}
