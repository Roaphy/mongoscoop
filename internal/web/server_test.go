package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Roaphy/mongoscoop/internal/auth"
	"github.com/Roaphy/mongoscoop/internal/config"
	"github.com/Roaphy/mongoscoop/internal/testfake"
)

func TestMain(m *testing.M) {
	if testfake.Enabled() {
		os.Exit(testfake.Main())
	}
	os.Exit(m.Run())
}

func newServer(t *testing.T, token string) http.Handler {
	t.Helper()
	_, handler := newTestServer(t, token)
	return handler
}

func newTestServer(t *testing.T, token string) (*Server, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("MONGOSCOOP_HOME", dir)
	t.Setenv(testfake.ModeEnv, "1")

	cfg, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.MongoshBin = os.Args[0]
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	server, err := New(cfg, token, "test")
	if err != nil {
		t.Fatal(err)
	}
	return server, server.Handler()
}

func post(t *testing.T, handler http.Handler, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func get(t *testing.T, handler http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}

func saveConnection(t *testing.T, handler http.Handler) string {
	t.Helper()
	recorder := post(t, handler, "/api/connection",
		`{"name":"Reporting","host":"localhost","port":"27018","database":"sales","auth_database":"admin","username":"testuser","password":"testpass"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("save connection: %d %s", recorder.Code, recorder.Body)
	}
	var answer struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.ID == "" {
		t.Fatal("no id came back")
	}
	return answer.ID
}

func TestPageAndState(t *testing.T) {
	handler := newServer(t, "")

	page := get(t, handler, "/")
	if page.Code != http.StatusOK {
		t.Fatalf("page: %d", page.Code)
	}
	if !strings.Contains(page.Body.String(), "Mongo&nbsp;Scoop") {
		t.Error("the page does not look like the UI")
	}

	state := get(t, handler, "/api/state")
	if state.Code != http.StatusOK {
		t.Fatalf("state: %d", state.Code)
	}
	if !strings.Contains(state.Body.String(), `"version":"test"`) {
		t.Errorf("state = %s", state.Body)
	}
}

func TestRunAndDownloadCSV(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	recorder := post(t, handler, "/api/run",
		`{"connection_id":"`+id+`","code":"// FAKE_ROWS\nemit(db.c.find().toArray());","label":"paid orders","excel":false}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("run: %d %s", recorder.Code, recorder.Body)
	}

	var answer struct {
		OK       bool       `json:"ok"`
		Columns  []string   `json:"columns"`
		Rows     [][]string `json:"rows"`
		RowCount int        `json:"row_count"`
		Download string     `json:"download"`
		Log      []string   `json:"log"`
		Run      struct {
			ID    string `json:"id"`
			Label string `json:"label"`
			Rows  int    `json:"rows"`
		} `json:"run"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatalf("%v: %s", err, recorder.Body)
	}
	if !answer.OK || answer.RowCount != 2 {
		t.Fatalf("answer = %s", recorder.Body)
	}
	if got := strings.Join(answer.Columns, ","); got != "name,total,customer.name" {
		t.Errorf("columns = %s", got)
	}
	if answer.Rows[0][2] != "ACME" {
		t.Errorf("first row = %v", answer.Rows[0])
	}
	if len(answer.Log) != 1 {
		t.Errorf("log = %v", answer.Log)
	}
	if answer.Download != "/api/runs/"+answer.Run.ID+"/csv" {
		t.Errorf("download = %q", answer.Download)
	}

	csv := get(t, handler, answer.Download)
	if csv.Code != http.StatusOK {
		t.Fatalf("download: %d", csv.Code)
	}
	body := csv.Body.String()
	want := "name,total,customer.name\nana,12.5,ACME\nbo,21,Beta\n"
	if body != want {
		t.Errorf("csv = %q, want %q", body, want)
	}
	if disposition := csv.Header().Get("Content-Disposition"); !strings.Contains(disposition, "paid-orders") {
		t.Errorf("Content-Disposition = %q", disposition)
	}

	history := get(t, handler, "/api/runs")
	if !strings.Contains(history.Body.String(), answer.Run.ID) {
		t.Errorf("history = %s", history.Body)
	}
}

func TestRunFailureIsReported(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	recorder := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_FAIL"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	body := recorder.Body.String()
	if !strings.Contains(body, `"ok":false`) || !strings.Contains(body, "Authentication failed") {
		t.Errorf("body = %s", body)
	}
}

func TestTextFallbackIsFlagged(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	recorder := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_TEXT"}`)
	if !strings.Contains(recorder.Body.String(), `"text_fallback":true`) {
		t.Errorf("body = %s", recorder.Body)
	}
}

func TestConnectionTestListsDatabases(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	test := post(t, handler, "/api/connection/test", `{"id":"`+id+`"}`)
	if !strings.Contains(test.Body.String(), `"ok":true`) {
		t.Errorf("test = %s", test.Body)
	}

	databases := post(t, handler, "/api/connection/databases", `{"id":"`+id+`"}`)
	if !strings.Contains(databases.Body.String(), "warehouse") {
		t.Errorf("databases = %s", databases.Body)
	}
}

func TestPasswordIsNotEchoedBack(t *testing.T) {
	handler := newServer(t, "")
	saveConnection(t, handler)

	state := get(t, handler, "/api/state")
	body := state.Body.String()
	if strings.Contains(body, "testpass") {
		t.Error("the saved password is sent back to the browser")
	}
	if !strings.Contains(body, `"has_password":true`) {
		t.Errorf("state = %s", body)
	}
}

func TestSavedPasswordSurvivesAnEmptyField(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	recorder := post(t, handler, "/api/connection",
		`{"id":"`+id+`","name":"Reporting","host":"localhost","port":"27018","password":""}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("save: %d %s", recorder.Code, recorder.Body)
	}

	dir := os.Getenv("MONGOSCOOP_HOME")
	cfg, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := cfg.FindConnection(id)
	if conn.Password != "testpass" {
		t.Errorf("password = %q, want it kept", conn.Password)
	}
}

func TestCrossOriginPostIsRefused(t *testing.T) {
	handler := newServer(t, "")
	request := httptest.NewRequest(http.MethodPost, "/api/run", strings.NewReader(`{}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://evil.example")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", recorder.Code)
	}
}

func TestTokenIsRequired(t *testing.T) {
	handler := newServer(t, "s3cret")

	if recorder := get(t, handler, "/api/state"); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("without a token: %d", recorder.Code)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	request.SetBasicAuth("anyone", "s3cret")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("with the token: %d", recorder.Code)
	}
}

func TestStoredPasswordHashIsAccepted(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MONGOSCOOP_HOME", dir)
	t.Setenv(testfake.ModeEnv, "1")

	cfg, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.MongoshBin = os.Args[0]
	hash, err := auth.Hash("s3cret-password")
	if err != nil {
		t.Fatal(err)
	}
	cfg.PasswordHash = hash
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	server, err := New(cfg, "", "test")
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()

	if recorder := get(t, handler, "/api/state"); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("without a password: %d", recorder.Code)
	}

	wrong := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	wrong.SetBasicAuth("anyone", "not-the-password")
	wrongRecorder := httptest.NewRecorder()
	handler.ServeHTTP(wrongRecorder, wrong)
	if wrongRecorder.Code != http.StatusUnauthorized {
		t.Fatalf("with a wrong password: %d", wrongRecorder.Code)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	request.SetBasicAuth("anyone", "s3cret-password")
	first := httptest.NewRecorder()
	handler.ServeHTTP(first, request)
	if first.Code != http.StatusOK {
		t.Fatalf("with the stored password: %d", first.Code)
	}

	// The second request is served from the verified-password cache.
	again := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	again.SetBasicAuth("anyone", "s3cret-password")
	second := httptest.NewRecorder()
	handler.ServeHTTP(second, again)
	if second.Code != http.StatusOK {
		t.Fatalf("with the cached password: %d", second.Code)
	}

	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "s3cret-password") {
		t.Error("the plaintext password was written to config.json")
	}
	if !strings.Contains(string(data), `"password_hash"`) {
		t.Error("config.json has no password_hash")
	}
}

func TestMissingConnection(t *testing.T) {
	handler := newServer(t, "")
	recorder := post(t, handler, "/api/run", `{"connection_id":"nope","code":"emit([]);"}`)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d", recorder.Code)
	}
	if recorder := get(t, handler, "/api/runs/../../etc/passwd/csv"); recorder.Code == http.StatusOK {
		t.Fatal("a run id outside the store was served")
	}
}
