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

const testPassword = "test-password"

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
	if token == "" {
		hash, err := auth.Hash(testPassword)
		if err != nil {
			t.Fatal(err)
		}
		cfg.PasswordHash = hash
	}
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
	return postAs(t, handler, path, body, DefaultUsername, testPassword)
}

func postAs(t *testing.T, handler http.Handler, path, body, username, password string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.SetBasicAuth(username, password)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func get(t *testing.T, handler http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	return getAs(t, handler, path, DefaultUsername, testPassword)
}

func getAs(t *testing.T, handler http.Handler, path, username, password string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.SetBasicAuth(username, password)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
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

func TestConnectionCanBeTestedBeforeSaving(t *testing.T) {
	handler := newServer(t, "")

	body := `{"name":"Unsaved","host":"localhost","port":"27018","database":"sales","auth_database":"admin","username":"testuser","password":"testpass","mode":"fields"}`
	test := post(t, handler, "/api/connection/test", body)
	if !strings.Contains(test.Body.String(), `"ok":true`) {
		t.Fatalf("test = %s", test.Body)
	}
	databases := post(t, handler, "/api/connection/databases", body)
	if !strings.Contains(databases.Body.String(), "warehouse") {
		t.Fatalf("databases = %s", databases.Body)
	}

	// Testing must not create the connection.
	state := get(t, handler, "/api/state")
	if strings.Contains(state.Body.String(), "Unsaved") {
		t.Errorf("a test saved the connection: %s", state.Body)
	}

	uri := `{"name":"Unsaved URI","mode":"uri","uri":"mongodb://testuser:testpass@localhost:27018/sales?authSource=admin"}`
	test = post(t, handler, "/api/connection/test", uri)
	if !strings.Contains(test.Body.String(), `"ok":true`) {
		t.Fatalf("uri test = %s", test.Body)
	}
}

func TestConnectionForTestInheritsTheSavedSecret(t *testing.T) {
	server, handler := newTestServer(t, "")
	id := saveConnection(t, handler)

	conn, _, ok := server.connectionForTest(connectionBody{
		ID:       id,
		Host:     "localhost",
		Port:     "27018",
		Username: "testuser",
		Mode:     "fields",
	})
	if !ok {
		t.Fatal("the entered connection was not built")
	}
	if conn.Password != "testpass" {
		t.Errorf("password = %q, want the saved one", conn.Password)
	}

	// A URI connection with an empty box keeps the saved string.
	saved := config.Connection{
		ID:        "uri1",
		Name:      "Pasted",
		URIString: "mongodb://u:p@localhost:27018/sales?authSource=admin",
	}
	server.cfg.PutConnection(saved)
	conn, _, ok = server.connectionForTest(connectionBody{ID: "uri1", Mode: "uri"})
	if !ok || conn.URIString != saved.URIString {
		t.Errorf("URI = %q, want the saved one", conn.URIString)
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

func TestChangingAConnectionsTypeNeedsANewConnection(t *testing.T) {
	handler := newServer(t, "")

	uriSave := post(t, handler, "/api/connection",
		`{"name":"Pasted","mode":"uri","uri":"mongodb://u:p@localhost:27018/sales?authSource=admin"}`)
	if uriSave.Code != http.StatusOK {
		t.Fatalf("save uri: %d %s", uriSave.Code, uriSave.Body)
	}
	var answer struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(uriSave.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}

	fieldsSave := post(t, handler, "/api/connection",
		`{"id":"`+answer.ID+`","name":"Pasted","host":"localhost","port":"27018","mode":"fields"}`)
	if fieldsSave.Code != http.StatusBadRequest {
		t.Fatalf("fields save over a uri: %d %s", fieldsSave.Code, fieldsSave.Body)
	}
	if !strings.Contains(fieldsSave.Body.String(), "press New") {
		t.Errorf("message = %s", fieldsSave.Body)
	}

	// The saved connection string is still there.
	dir := os.Getenv("MONGOSCOOP_HOME")
	cfg, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	conn, ok := cfg.FindConnection(answer.ID)
	if !ok || conn.URIString == "" {
		t.Errorf("the saved connection string was lost: %+v", conn)
	}

	// The reverse: a fields connection cannot become a URI in place.
	fieldsID := saveConnection(t, handler)
	uriOverFields := post(t, handler, "/api/connection",
		`{"id":"`+fieldsID+`","name":"Reporting","mode":"uri","uri":"mongodb://u:p@localhost:27018/sales?authSource=admin"}`)
	if uriOverFields.Code != http.StatusBadRequest {
		t.Fatalf("uri save over fields: %d %s", uriOverFields.Code, uriOverFields.Body)
	}
	cfg, err = config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	conn, ok = cfg.FindConnection(fieldsID)
	if !ok || conn.URIString != "" {
		t.Errorf("the fields connection changed: %+v", conn)
	}
}

func TestFieldsSaveIgnoresAConnectionString(t *testing.T) {
	handler := newServer(t, "")
	recorder := post(t, handler, "/api/connection",
		`{"name":"Fields","host":"localhost","port":"27018","mode":"fields","uri":"mongodb://u:p@localhost:27018/sales?authSource=admin"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("save: %d %s", recorder.Code, recorder.Body)
	}

	dir := os.Getenv("MONGOSCOOP_HOME")
	cfg, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Connections) != 1 || cfg.Connections[0].URIString != "" {
		t.Errorf("a fields connection kept the string: %+v", cfg.Connections)
	}
}

func TestCrossOriginPostIsRefused(t *testing.T) {
	handler := newServer(t, "")
	request := httptest.NewRequest(http.MethodPost, "/api/run", strings.NewReader(`{}`))
	request.Header.Set("Content-Type", "application/json")
	request.SetBasicAuth(DefaultUsername, testPassword)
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

	wrongUser := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	wrongUser.SetBasicAuth("someone", "s3cret")
	wrongUserRecorder := httptest.NewRecorder()
	handler.ServeHTTP(wrongUserRecorder, wrongUser)
	if wrongUserRecorder.Code != http.StatusUnauthorized {
		t.Fatalf("with a different user name: %d", wrongUserRecorder.Code)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	request.SetBasicAuth(DefaultUsername, "s3cret")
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

	unauth := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	unauthRecorder := httptest.NewRecorder()
	handler.ServeHTTP(unauthRecorder, unauth)
	if unauthRecorder.Code != http.StatusUnauthorized {
		t.Fatalf("without a password: %d", unauthRecorder.Code)
	}

	wrong := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	wrong.SetBasicAuth(DefaultUsername, "not-the-password")
	wrongRecorder := httptest.NewRecorder()
	handler.ServeHTTP(wrongRecorder, wrong)
	if wrongRecorder.Code != http.StatusUnauthorized {
		t.Fatalf("with a wrong password: %d", wrongRecorder.Code)
	}

	first := getAs(t, handler, "/api/state", DefaultUsername, "s3cret-password")
	if first.Code != http.StatusOK {
		t.Fatalf("with the stored password: %d", first.Code)
	}
	if !strings.Contains(first.Body.String(), `"must_change_password":false`) {
		t.Errorf("a stored password should not ask for a change: %s", first.Body)
	}

	// The second request is served from the verified-password cache.
	second := getAs(t, handler, "/api/state", DefaultUsername, "s3cret-password")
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

func TestDefaultLoginMustChange(t *testing.T) {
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
	server, err := New(cfg, "", "test")
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()

	state := getAs(t, handler, "/api/state", DefaultUsername, DefaultPassword)
	if state.Code != http.StatusOK {
		t.Fatalf("the default login: %d %s", state.Code, state.Body)
	}
	if !strings.Contains(state.Body.String(), `"must_change_password":true`) {
		t.Errorf("a fresh config should ask for a new password: %s", state.Body)
	}

	// Everything except the page, its assets, the state and the password
	// change is closed until the default password is replaced.
	if recorder := postAs(t, handler, "/api/connection", `{"name":"x","host":"localhost"}`, DefaultUsername, DefaultPassword); recorder.Code != http.StatusForbidden {
		t.Fatalf("a write before the password change: %d", recorder.Code)
	}
	if recorder := getAs(t, handler, "/api/runs", DefaultUsername, DefaultPassword); recorder.Code != http.StatusForbidden {
		t.Fatalf("the history before the password change: %d", recorder.Code)
	}

	bad := postAs(t, handler, "/api/password", `{"new_password":"new-password-1","confirm_password":"different-1"}`, DefaultUsername, DefaultPassword)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("a mismatched confirmation: %d", bad.Code)
	}

	changed := postAs(t, handler, "/api/password", `{"new_password":"new-password-1","confirm_password":"new-password-1"}`, DefaultUsername, DefaultPassword)
	if changed.Code != http.StatusOK {
		t.Fatalf("changing the password: %d %s", changed.Code, changed.Body)
	}

	if recorder := getAs(t, handler, "/api/state", DefaultUsername, DefaultPassword); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("the old default password still works: %d", recorder.Code)
	}
	state = getAs(t, handler, "/api/state", DefaultUsername, "new-password-1")
	if state.Code != http.StatusOK {
		t.Fatalf("the new password: %d", state.Code)
	}
	if strings.Contains(state.Body.String(), `"must_change_password":true`) {
		t.Errorf("the tool still asks for a change: %s", state.Body)
	}

	again, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !auth.Verify(again.PasswordHash, "new-password-1") {
		t.Error("the new password hash was not saved")
	}
	if strings.Contains(again.PasswordHash, "new-password-1") {
		t.Error("the new password was stored in plain text")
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
