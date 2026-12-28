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
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func assertRunsDirClean(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Errorf("streaming cleanup left %s in the runs folder", entry.Name())
		}
	}
}

func assertNoStreamOrphans(t *testing.T, server *Server) {
	t.Helper()
	if runs, err := server.runs.list(); err != nil || len(runs) != 0 {
		t.Fatalf("failed or cancelled stream left a run: %v, %d", err, len(runs))
	}
	entries, err := os.ReadDir(server.runs.dir)
	if err != nil {
		if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasSuffix(name, ".tmp") || strings.HasSuffix(name, ".rows.jsonl") {
			t.Errorf("failed or cancelled stream left %s in the runs folder", name)
		}
	}
}

func TestStreamingExportWritesJSONLBuildsFilesAndRebuildsLayout(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	connectionID := saveConnection(t, handler)
	server.cfg.Exports.Streaming = true

	// CSV run.
	rec := boss.post(t, "/api/run", `{"connection_id":"`+connectionID+`","code":"// FAKE_STREAM_SMALL","format":"csv","label":"stream csv"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("streaming csv run: %d %s", rec.Code, rec.Body)
	}
	var answer struct {
		OK           bool       `json:"ok"`
		RowCount     int        `json:"row_count"`
		Columns      []string   `json:"columns"`
		Rows         [][]string `json:"rows"`
		TextFallback bool       `json:"text_fallback"`
		Run          runRecord  `json:"run"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	if !answer.OK || answer.RowCount != 4 {
		t.Fatalf("streaming answer = %s", rec.Body)
	}
	wantColumns := []string{"name", "total", "customer.name", "code", "extra"}
	if strings.Join(answer.Columns, ",") != strings.Join(wantColumns, ",") {
		t.Fatalf("columns = %v, want %v", answer.Columns, wantColumns)
	}
	if len(answer.Rows) != 4 || answer.Rows[0][0] != "ana" || answer.Rows[0][3] != "007" {
		t.Fatalf("preview rows = %v", answer.Rows)
	}
	runID := answer.Run.ID
	rowsJSONL := server.runs.rowsJSONLPath(runID)
	data, err := os.ReadFile(rowsJSONL)
	if err != nil {
		t.Fatalf("canonical rows jsonl missing: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 5 || lines[0] != rowsJSONLVersion {
		t.Fatalf("jsonl file = %q", string(data))
	}
	if runtime.GOOS != "windows" {
		if info, err2 := os.Stat(rowsJSONL); err2 != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("jsonl mode = %v, err %v; want 0600", info.Mode().Perm(), err2)
		}
	}
	if _, err2 := os.Stat(server.runs.rowsPath(runID)); !os.IsNotExist(err2) {
		t.Errorf("streaming run also wrote a legacy .rows.json: %v", err2)
	}
	for _, path := range []string{"/api/runs/" + runID + "/.rows.jsonl", "/api/runs/" + runID + "/rows.jsonl"} {
		if got := boss.get(t, path); got.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", path, got.Code)
		}
	}

	// CSV download.
	file := boss.get(t, "/api/runs/"+runID+"/csv")
	if file.Code != http.StatusOK {
		t.Fatalf("csv download: %d %s", file.Code, file.Body)
	}
	parsed, err := csv.NewReader(bytes.NewReader(file.Body.Bytes())).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed) != 5 || parsed[0][3] != "code" || parsed[1][3] != "007" || parsed[4][3] != "008" {
		t.Fatalf("csv download = %v", parsed)
	}

	// Reorder and rename columns; the rebuilt download streams from JSONL.
	set := setRunColumns(t, boss, runID, []runColumn{
		{Source: "code", Name: "Code"},
		{Source: "customer.name", Name: "Customer"},
		{Source: "name", Name: "Name"},
	})
	if set.Code != http.StatusOK {
		t.Fatalf("set columns: %d %s", set.Code, set.Body)
	}
	rebuilt := boss.get(t, "/api/runs/"+runID+"/csv")
	if rebuilt.Code != http.StatusOK {
		t.Fatalf("rebuilt csv: %d %s", rebuilt.Code, rebuilt.Body)
	}
	rebuiltRows, err := csv.NewReader(bytes.NewReader(rebuilt.Body.Bytes())).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(rebuiltRows[0], ",") != "Code,Customer,Name" ||
		strings.Join(rebuiltRows[1], ",") != "007,ACME,ana" ||
		strings.Join(rebuiltRows[4], ",") != "008,,di" {
		t.Fatalf("rebuilt csv = %v", rebuiltRows)
	}

	// XLSX run and download.
	xlsxRec := boss.post(t, "/api/run", `{"connection_id":"`+connectionID+`","code":"// FAKE_STREAM_SMALL","label":"stream xlsx"}`)
	if xlsxRec.Code != http.StatusOK {
		t.Fatalf("streaming xlsx run: %d %s", xlsxRec.Code, xlsxRec.Body)
	}
	var xlsxAnswer struct {
		Run runRecord `json:"run"`
	}
	if err := json.Unmarshal(xlsxRec.Body.Bytes(), &xlsxAnswer); err != nil {
		t.Fatal(err)
	}
	download := boss.get(t, "/api/runs/"+xlsxAnswer.Run.ID+"/csv")
	if download.Code != http.StatusOK {
		t.Fatalf("xlsx download: %d %s", download.Code, download.Body)
	}
	sheet := sheetXML(t, download.Body.Bytes())
	for _, want := range []string{"ana", "007", "0042", "008"} {
		if !strings.Contains(sheet, want) {
			t.Errorf("streamed XLSX sheet lacks %q", want)
		}
	}
	assertRunsDirClean(t, server.runs.dir)
}

func TestStreamingRunUsesSSHTunnelAndProxyOptions(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	fake := newTestSSHServer(t, "ssh-pass")
	sshHost, sshPort := fake.Addr()
	server.cfg.Exports.Streaming = true

	body := sshConnectionBody("SSH stream", "db.example.test", sshHost, sshPort, "ops", "ssh-pass", fake.Fingerprint())
	saved := boss.post(t, "/api/connection", body)
	if saved.Code != http.StatusOK {
		t.Fatalf("save SSH connection: %d %s", saved.Code, saved.Body)
	}
	var conn struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(saved.Body.Bytes(), &conn); err != nil {
		t.Fatal(err)
	}
	before := fake.Authenticated()
	rec := boss.post(t, "/api/run", `{"connection_id":"`+conn.ID+`","code":"// FAKE_STREAM_PROXY","format":"csv","label":"ssh stream"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("streaming SSH run: %d %s", rec.Code, rec.Body)
	}
	bodyText := rec.Body.String()
	if strings.Contains(bodyText, "ssh-pass") || strings.Contains(bodyText, "dbpass") {
		t.Fatalf("streaming SSH run leaked a secret: %s", bodyText)
	}
	var answer struct {
		OK       bool       `json:"ok"`
		RowCount int        `json:"row_count"`
		Rows     [][]string `json:"rows"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if !answer.OK || answer.RowCount != 1 || len(answer.Rows) != 1 {
		t.Fatalf("streaming SSH answer = %s", rec.Body)
	}
	row := answer.Rows[0]
	if row[0] != "db.example.test:27017" || row[1] != "127.0.0.1" || row[2] == "" || row[2] == "0" {
		t.Errorf("streaming run did not use the loopback proxy with the original host: %v", row)
	}
	if row[3] != "true" || row[4] != "true" || row[5] != "false" {
		t.Errorf("streaming proxy auth/args/TLS flags are wrong: %v", row)
	}
	if fake.Authenticated() <= before {
		t.Fatal("the streaming run did not open an SSH session through the jump host")
	}
}

func TestExportsStreamingDefaultsOffKeepsLegacyPath(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	connectionID := saveConnection(t, handler)
	if server.exportsStreaming() {
		t.Fatal("exports.streaming must default to false")
	}
	rec := boss.post(t, "/api/run", `{"connection_id":"`+connectionID+`","code":"// FAKE_ROWS","format":"csv"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy run: %d %s", rec.Code, rec.Body)
	}
	var answer struct {
		Run runRecord `json:"run"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(server.runs.rowsPath(answer.Run.ID)); err != nil {
		t.Fatalf("legacy path did not write .rows.json: %v", err)
	}
	if _, err := os.Stat(server.runs.rowsJSONLPath(answer.Run.ID)); !os.IsNotExist(err) {
		t.Fatalf("legacy path wrote .rows.jsonl: %v", err)
	}
}

func TestStreamingRowLimitStopsEarlyAndCleansUp(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	connectionID := saveConnection(t, handler)
	server.cfg.Exports.Streaming = true
	server.cfg.MaxRows = 25

	started := time.Now()
	rec := boss.post(t, "/api/run", `{"connection_id":"`+connectionID+`","code":"// FAKE_STREAM_FOREVER","format":"csv"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("row limit status = %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "limit") {
		t.Fatalf("row limit error = %s", rec.Body)
	}
	if time.Since(started) > 5*time.Second {
		t.Fatalf("row limit took %s; mongosh was not stopped early", time.Since(started))
	}
	assertNoStreamOrphans(t, server)
	if audit := boss.get(t, "/api/audit").Body.String(); !strings.Contains(audit, "run failed") {
		t.Errorf("the activity log has no failed run entry: %s", audit)
	}
}

func TestStreamingFailureAndCancelCleanUp(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	connectionID := saveConnection(t, handler)
	server.cfg.Exports.Streaming = true

	failed := boss.post(t, "/api/run", `{"connection_id":"`+connectionID+`","code":"// FAKE_STREAM_FAIL","format":"csv"}`)
	if failed.Code != http.StatusOK || !strings.Contains(failed.Body.String(), `"ok":false`) {
		t.Fatalf("failed streaming run: %d %s", failed.Code, failed.Body)
	}
	if !strings.Contains(failed.Body.String(), "MongoNetworkError") {
		t.Fatalf("failed streaming error = %s", failed.Body)
	}
	assertNoStreamOrphans(t, server)

	done := runInBackground(boss, `{"connection_id":"`+connectionID+`","code":"// FAKE_STREAM_SLOW","format":"csv","label":"slow stream"}`)
	jobID, _ := waitForJob(t, boss, jobRunning)
	rec := cancelJob(t, boss, jobID)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel stream: %d %s", rec.Code, rec.Body)
	}
	select {
	case answer := <-done:
		if answer.Code != http.StatusOK || !strings.Contains(answer.Body.String(), `"cancelled":true`) {
			t.Fatalf("cancelled streaming answer: %d %s", answer.Code, answer.Body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the cancelled streaming run did not return promptly")
	}
	assertNoStreamOrphans(t, server)
}

func TestStreamingTextFallbackAndLimit(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	connectionID := saveConnection(t, handler)
	server.cfg.Exports.Streaming = true

	server.cfg.MaxRows = 2
	limited := boss.post(t, "/api/run", `{"connection_id":"`+connectionID+`","code":"// FAKE_STREAM_TEXT","format":"csv"}`)
	if limited.Code != http.StatusBadRequest || !strings.Contains(strings.ToLower(limited.Body.String()), "limit") {
		t.Fatalf("text fallback limit: %d %s", limited.Code, limited.Body)
	}
	assertNoStreamOrphans(t, server)

	server.cfg.MaxRows = 10
	okRec := boss.post(t, "/api/run", `{"connection_id":"`+connectionID+`","code":"// FAKE_STREAM_TEXT","format":"csv"}`)
	if okRec.Code != http.StatusOK {
		t.Fatalf("text fallback run: %d %s", okRec.Code, okRec.Body)
	}
	var answer struct {
		OK           bool `json:"ok"`
		RowCount     int  `json:"row_count"`
		TextFallback bool `json:"text_fallback"`
	}
	if err := json.Unmarshal(okRec.Body.Bytes(), &answer); err != nil {
		t.Fatalf("%v: %s", err, okRec.Body)
	}
	if !answer.OK || answer.RowCount != 3 || !answer.TextFallback {
		t.Fatalf("text fallback answer = %s", okRec.Body)
	}
}
