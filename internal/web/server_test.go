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
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Roaphy/mongoscoop/internal/auth"
	"github.com/Roaphy/mongoscoop/internal/config"
	"github.com/Roaphy/mongoscoop/internal/testfake"
)

func TestMain(m *testing.M) {
	if testfake.Enabled() {
		os.Exit(testfake.Main())
	}
	// Under -race every fake mongosh process is this same test binary, and
	// the race runtime sleeps about one second at exit unless told not to.
	// Let the child processes exit at once so the suite stays fast.
	race := os.Getenv("GORACE")
	if race == "" {
		_ = os.Setenv("GORACE", "atexit_sleep_ms=0")
	} else if !strings.Contains(race, "atexit_sleep_ms") {
		_ = os.Setenv("GORACE", race+" atexit_sleep_ms=0")
	}
	// Sign-in and password tests run a real PBKDF2 verify, so use the smallest
	// work factor Verify accepts. Production still hashes with auth.Hash.
	hashPassword = func(password string) (string, error) {
		return auth.HashWithIterations(password, testHashIterations)
	}
	os.Exit(m.Run())
}

const (
	testPassword       = "test-password"
	testHashIterations = 1000
)

// testDir is a temporary directory that is removed with a few tries. On Windows
// a file that another handle still holds makes the first RemoveAll fail, and a
// test that passed then failed on the cleanup alone.
func testDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "mongoscoop-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for try := 0; try < 10; try++ {
			if err := os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Logf("the temporary folder %s could not be removed", dir)
	})
	return dir
}

func newServer(t *testing.T, token string) http.Handler {
	t.Helper()
	_, handler := newTestServer(t, token)
	return handler
}

func newTestServer(t *testing.T, token string) (*Server, http.Handler) {
	t.Helper()
	dir := testDir(t)
	t.Setenv("MONGOSCOOP_HOME", dir)
	t.Setenv(testfake.ModeEnv, "1")

	cfg, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.MongoshBin = os.Args[0]
	if token == "" {
		hash, hashErr := hashPassword(testPassword)
		if hashErr != nil {
			t.Fatal(hashErr)
		}
		cfg.PasswordHash = hash
	}
	if err2 := cfg.Save(); err2 != nil {
		t.Fatal(err2)
	}
	server, err := New(cfg, token, "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	return server, server.Handler()
}

// client is one browser, with or without a session.
type client struct {
	handler  http.Handler
	username string
	cookie   *http.Cookie
}

func (c *client) do(t *testing.T, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if c != nil && c.cookie != nil {
		request.AddCookie(c.cookie)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	c.handler.ServeHTTP(recorder, request)
	return recorder
}

func (c *client) get(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	return c.do(t, http.MethodGet, path, "", nil)
}

func (c *client) post(t *testing.T, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return c.do(t, http.MethodPost, path, body, nil)
}

func signedOut(handler http.Handler) *client { return &client{handler: handler} }

// login signs in the way the page does and keeps the cookie.
func login(t *testing.T, handler http.Handler, username, password string) *client {
	t.Helper()
	stranger := signedOut(handler)
	body := fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)
	recorder := stranger.post(t, "/api/login", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("sign in as %s: %d %s", username, recorder.Code, recorder.Body)
	}
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == sessionCookie {
			return &client{handler: handler, username: username, cookie: cookie}
		}
	}
	t.Fatal("the login answer set no session cookie")
	return nil
}

// adminSessions remembers the administrator's session per test server. The
// handlers are function values and cannot be map keys, so the config directory
// (unique per test server) is the key; signing in costs a real PBKDF2 run.
var adminSessions sync.Map

func admin(t *testing.T, handler http.Handler) *client {
	t.Helper()
	key := os.Getenv("MONGOSCOOP_HOME")
	if cached, ok := adminSessions.Load(key); ok {
		return cached.(*client)
	}
	signed := login(t, handler, DefaultUsername, testPassword)
	adminSessions.Store(key, signed)
	return signed
}

func post(t *testing.T, handler http.Handler, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return admin(t, handler).post(t, path, body)
}

func get(t *testing.T, handler http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	return admin(t, handler).get(t, path)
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
	me := admin(t, handler)

	page := me.get(t, "/")
	if page.Code != http.StatusOK {
		t.Fatalf("page: %d", page.Code)
	}
	if !strings.Contains(page.Body.String(), "Mongo&nbsp;Scoop") {
		t.Error("the page does not look like the UI")
	}

	state := me.get(t, "/api/state")
	if state.Code != http.StatusOK {
		t.Fatalf("state: %d", state.Code)
	}
	if !strings.Contains(state.Body.String(), `"version":"test"`) {
		t.Errorf("state = %s", state.Body)
	}
	if !strings.Contains(state.Body.String(), `"is_admin":true`) {
		t.Errorf("state = %s", state.Body)
	}
}

// The sign-in is a page, not the browser's own password pop-up: the old guard
// answered 401 with WWW-Authenticate.
func TestSignInIsAPageNotAPopup(t *testing.T) {
	handler := newServer(t, "")
	stranger := signedOut(handler)

	page := stranger.get(t, "/")
	if page.Code != http.StatusSeeOther || page.Header().Get("Location") != "/login" {
		t.Fatalf("an unsigned visitor: %d to %q", page.Code, page.Header().Get("Location"))
	}

	form := stranger.get(t, "/login")
	if form.Code != http.StatusOK {
		t.Fatalf("the sign-in page: %d", form.Code)
	}
	if !strings.Contains(form.Body.String(), "Sign in") || !strings.Contains(form.Body.String(), `id="login-pass"`) {
		t.Error("the sign-in page has no form")
	}

	wrong := stranger.post(t, "/api/login", `{"username":"admin","password":"not-the-password"}`)
	if wrong.Code != http.StatusUnauthorized {
		t.Fatalf("a wrong password: %d", wrong.Code)
	}
	if wrong.Header().Get("WWW-Authenticate") != "" {
		t.Error("the browser pop-up is still advertised")
	}

	state := stranger.get(t, "/api/state")
	if state.Code != http.StatusUnauthorized {
		t.Fatalf("the API without a session: %d", state.Code)
	}
	if state.Header().Get("WWW-Authenticate") != "" {
		t.Error("the API still asks for a Basic login")
	}
}

func TestRunAndDownloadTheExcelFile(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	recorder := post(t, handler, "/api/run",
		`{"connection_id":"`+id+`","code":"// FAKE_ROWS\nemit(db.c.find().toArray());","label":"paid orders"}`)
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
			ID         string `json:"id"`
			Label      string `json:"label"`
			Rows       int    `json:"rows"`
			Owner      string `json:"owner"`
			Visibility string `json:"visibility"`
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
	if answer.Run.Owner != DefaultUsername {
		t.Errorf("owner = %q, want the person who ran it", answer.Run.Owner)
	}
	if answer.Run.Visibility != config.SharePrivate {
		t.Errorf("visibility = %q, want private by default", answer.Run.Visibility)
	}
	if answer.Download != "/api/runs/"+answer.Run.ID+"/csv" {
		t.Errorf("download = %q", answer.Download)
	}

	file := get(t, handler, answer.Download)
	if file.Code != http.StatusOK {
		t.Fatalf("download: %d", file.Code)
	}
	sheet := sheetXML(t, file.Body.Bytes())
	for _, want := range []string{
		`<t xml:space="preserve">name</t>`,
		`<t xml:space="preserve">ana</t>`,
		`<t xml:space="preserve">ACME</t>`,
		`<v>12.5</v>`,
	} {
		if !strings.Contains(sheet, want) {
			t.Errorf("the sheet does not hold %s: %s", want, sheet)
		}
	}
	if disposition := file.Header().Get("Content-Disposition"); !strings.Contains(disposition, "paid-orders") {
		t.Errorf("Content-Disposition = %q", disposition)
	}

	history := get(t, handler, "/api/runs")
	if !strings.Contains(history.Body.String(), answer.Run.ID) {
		t.Errorf("history = %s", history.Body)
	}
}

// A person who picks CSV gets a CSV file, and the history says CSV.
func TestThePageCanWriteACSVFile(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	recorder := post(t, handler, "/api/run",
		`{"connection_id":"`+id+`","code":"// FAKE_ZEROS","label":"codes","format":"csv"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("run: %d %s", recorder.Code, recorder.Body)
	}

	var answer struct {
		Download string `json:"download"`
		Run      struct {
			Excel bool `json:"excel"`
		} `json:"run"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatalf("%v: %s", err, recorder.Body)
	}
	if answer.Run.Excel {
		t.Errorf("the run is marked as an Excel file")
	}

	file := get(t, handler, answer.Download)
	if file.Code != http.StatusOK {
		t.Fatalf("download: %d", file.Code)
	}
	if ct := file.Header().Get("Content-Type"); !strings.Contains(ct, "text/csv") {
		t.Errorf("Content-Type = %q", ct)
	}
	if disposition := file.Header().Get("Content-Disposition"); !strings.Contains(disposition, ".csv") {
		t.Errorf("Content-Disposition = %q", disposition)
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

func TestTextHeaderBoxNamesTheColumns(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	// The box is ticked, so the first printed line names the columns.
	recorder := post(t, handler, "/api/run",
		`{"connection_id":"`+id+`","code":"// FAKE_CSV","text_header":true}`)
	body := recorder.Body.String()
	if !strings.Contains(body, `"columns":["Date_created_at","transaction_id","amount"]`) {
		t.Errorf("body = %s", body)
	}
	if !strings.Contains(body, `"row_count":2`) {
		t.Errorf("body = %s", body)
	}

	// The box is cleared, so that same line is a row, and the columns get
	// plain names.
	recorder = post(t, handler, "/api/run",
		`{"connection_id":"`+id+`","code":"// FAKE_CSV","text_header":false}`)
	body = recorder.Body.String()
	if !strings.Contains(body, `"columns":["column_1","column_2","column_3"]`) {
		t.Errorf("body = %s", body)
	}
	if !strings.Contains(body, `"row_count":3`) {
		t.Errorf("body = %s", body)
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
	boss := viewer{Username: DefaultUsername, Role: config.RoleAdmin}

	conn, _, ok := server.connectionForTest(boss, connectionBody{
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
	conn, _, ok = server.connectionForTest(boss, connectionBody{ID: "uri1", Mode: "uri"})
	if !ok || conn.URIString != saved.URIString {
		t.Errorf("URI = %q, want the saved one", conn.URIString)
	}
}

func TestStateCarriesPlatformAndExternalLinkFlag(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)

	state := boss.get(t, "/api/state").Body.String()
	wantPlatform := runtime.GOOS + "/" + runtime.GOARCH
	if !strings.Contains(state, `"platform":"`+wantPlatform+`"`) {
		t.Errorf("the state has no server platform %q: %s", wantPlatform, state)
	}
	if !strings.Contains(state, `"disable_external_links":false`) {
		t.Errorf("the state should default disable_external_links to false: %s", state)
	}

	server.mu.Lock()
	server.cfg.DisableExternalLinks = true
	server.mu.Unlock()
	state = boss.get(t, "/api/state").Body.String()
	if !strings.Contains(state, `"disable_external_links":true`) {
		t.Errorf("the state did not carry the air-gap flag: %s", state)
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

// A saved connection used to look empty in the form, because the secret fields
// came back blank. The page now shows what is saved with the password masked.
func TestSavedConnectionShowsItsConfiguration(t *testing.T) {
	handler := newServer(t, "")

	recorder := post(t, handler, "/api/connection",
		`{"name":"Pasted","mode":"uri","uri":"mongodb://reader:s3cretpw@db.internal:27017/sales?authSource=admin"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("save: %d %s", recorder.Code, recorder.Body)
	}
	var saved struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}

	state := get(t, handler, "/api/state").Body.String()
	if !strings.Contains(state, `"where":"db.internal:27017"`) {
		t.Errorf("the saved host is not in the state: %s", state)
	}
	if !strings.Contains(state, `"display":"mongodb://reader:***@db.internal:27017/sales?authSource=admin"`) {
		t.Errorf("the masked connection string is not in the state: %s", state)
	}
	// The table's Database and Login columns are read from the string too.
	if !strings.Contains(state, `"database":"sales"`) {
		t.Errorf("the database of the string is not in the state: %s", state)
	}
	if !strings.Contains(state, `"username":"reader"`) {
		t.Errorf("the login of the string is not in the state: %s", state)
	}
	if strings.Contains(state, "s3cretpw") {
		t.Error("the password came back to the browser")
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
		`{"name":"Fields","host":"localhost","port":"27018","database":"sales","username":"testuser","password":"testpass","mode":"fields","uri":"mongodb://u:p@localhost:27018/sales?authSource=admin"}`)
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
	me := admin(t, handler)
	recorder := me.do(t, http.MethodPost, "/api/run", `{}`, map[string]string{"Origin": "http://evil.example"})
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", recorder.Code)
	}

	// The login call is guarded the same way.
	stranger := signedOut(handler)
	loginCrossOrigin := stranger.do(t, http.MethodPost, "/api/login",
		`{"username":"admin","password":"`+testPassword+`"}`, map[string]string{"Origin": "http://evil.example"})
	if loginCrossOrigin.Code != http.StatusForbidden {
		t.Fatalf("a cross-origin login: %d", loginCrossOrigin.Code)
	}
}

func TestTokenIsRequired(t *testing.T) {
	handler := newServer(t, "s3cret")
	stranger := signedOut(handler)

	if recorder := stranger.get(t, "/api/state"); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("without a session: %d", recorder.Code)
	}

	wrongUser := stranger.post(t, "/api/login", `{"username":"someone","password":"s3cret"}`)
	if wrongUser.Code != http.StatusUnauthorized {
		t.Fatalf("with a different user name: %d", wrongUser.Code)
	}

	me := login(t, handler, DefaultUsername, "s3cret")
	if recorder := me.get(t, "/api/state"); recorder.Code != http.StatusOK {
		t.Fatalf("with the token: %d", recorder.Code)
	}
	if strings.Contains(me.get(t, "/api/state").Body.String(), `"must_change_password":true`) {
		t.Error("a --token instance should not ask for a password change")
	}
}

func TestStoredPasswordHashIsAccepted(t *testing.T) {
	dir := testDir(t)
	t.Setenv("MONGOSCOOP_HOME", dir)
	t.Setenv(testfake.ModeEnv, "1")

	cfg, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.MongoshBin = os.Args[0]
	hash, err := hashPassword("s3cret-password")
	if err != nil {
		t.Fatal(err)
	}
	cfg.PasswordHash = hash
	if err2 := cfg.Save(); err2 != nil {
		t.Fatal(err2)
	}

	server, err := New(cfg, "", "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	handler := server.Handler()

	stranger := signedOut(handler)
	if recorder := stranger.get(t, "/api/state"); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("without a password: %d", recorder.Code)
	}
	if recorder := stranger.post(t, "/api/login", `{"username":"admin","password":"not-the-password"}`); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("with a wrong password: %d", recorder.Code)
	}

	first := login(t, handler, DefaultUsername, "s3cret-password")
	state := first.get(t, "/api/state")
	if state.Code != http.StatusOK {
		t.Fatalf("with the stored password: %d", state.Code)
	}
	if !strings.Contains(state.Body.String(), `"must_change_password":false`) {
		t.Errorf("a stored password should not ask for a change: %s", state.Body)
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

	// The account was written too, so the CLI and the page agree.
	if !strings.Contains(string(data), `"username": "admin"`) {
		t.Errorf("config.json has no administrator account: %s", data)
	}
}

func TestDefaultLoginMustChange(t *testing.T) {
	dir := testDir(t)
	t.Setenv("MONGOSCOOP_HOME", dir)
	t.Setenv(testfake.ModeEnv, "1")

	cfg, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.MongoshBin = os.Args[0]
	if err2 := cfg.Save(); err2 != nil {
		t.Fatal(err2)
	}
	server, err := New(cfg, "", "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	handler := server.Handler()
	me := login(t, handler, DefaultUsername, DefaultPassword)

	state := me.get(t, "/api/state")
	if state.Code != http.StatusOK {
		t.Fatalf("the default login: %d %s", state.Code, state.Body)
	}
	if !strings.Contains(state.Body.String(), `"must_change_password":true`) {
		t.Errorf("a fresh config should ask for a new password: %s", state.Body)
	}

	// Everything except the page, its assets, the state and the password
	// change is closed until the default password is replaced.
	if recorder := me.post(t, "/api/connection", `{"name":"x","host":"localhost"}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("a write before the password change: %d", recorder.Code)
	}
	if recorder := me.get(t, "/api/runs"); recorder.Code != http.StatusForbidden {
		t.Fatalf("the history before the password change: %d", recorder.Code)
	}

	bad := me.post(t, "/api/password", `{"new_password":"new-password-1","confirm_password":"different-1"}`)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("a mismatched confirmation: %d", bad.Code)
	}

	changed := me.post(t, "/api/password", `{"new_password":"new-password-1","confirm_password":"new-password-1"}`)
	if changed.Code != http.StatusOK {
		t.Fatalf("changing the password: %d %s", changed.Code, changed.Body)
	}

	if recorder := signedOut(handler).post(t, "/api/login", `{"username":"admin","password":"admin"}`); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("the old default password still works: %d", recorder.Code)
	}
	fresh := login(t, handler, DefaultUsername, "new-password-1")
	state = fresh.get(t, "/api/state")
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
	admin, ok := again.FindUser(DefaultUsername)
	if !ok || !auth.Verify(admin.PasswordHash, "new-password-1") {
		t.Error("the administrator account kept the old password")
	}
}

// A chosen password has to be typed once more to be replaced; that is the
// difference between "Password" in the header and a first sign-in.
func TestChangingAChosenPasswordNeedsTheCurrentOne(t *testing.T) {
	handler := newServer(t, "")
	me := admin(t, handler)

	if recorder := me.post(t, "/api/password", `{"new_password":"another-password","confirm_password":"another-password"}`); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("without the current password: %d %s", recorder.Code, recorder.Body)
	}
	if recorder := me.post(t, "/api/password", `{"current_password":"wrong-one","new_password":"another-password","confirm_password":"another-password"}`); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("with a wrong current password: %d", recorder.Code)
	}
	if recorder := me.post(t, "/api/password", `{"current_password":"`+testPassword+`","new_password":"`+testPassword+`","confirm_password":"`+testPassword+`"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("reusing the same password: %d", recorder.Code)
	}

	changed := me.post(t, "/api/password",
		`{"current_password":"`+testPassword+`","new_password":"another-password","confirm_password":"another-password"}`)
	if changed.Code != http.StatusOK {
		t.Fatalf("changing it: %d %s", changed.Code, changed.Body)
	}
	login(t, handler, DefaultUsername, "another-password")
}

func TestSignOutEndsTheSession(t *testing.T) {
	handler := newServer(t, "")
	me := login(t, handler, DefaultUsername, testPassword)

	if recorder := me.get(t, "/api/state"); recorder.Code != http.StatusOK {
		t.Fatalf("signed in: %d", recorder.Code)
	}
	if recorder := me.post(t, "/api/logout", `{}`); recorder.Code != http.StatusOK {
		t.Fatalf("sign out: %d", recorder.Code)
	}
	if recorder := me.get(t, "/api/state"); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("after signing out: %d", recorder.Code)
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

func TestReadOnlyConnectionIsSavedAndGuarded(t *testing.T) {
	handler := newServer(t, "")
	recorder := post(t, handler, "/api/connection",
		`{"name":"Locked","host":"localhost","port":"27018","database":"sales","auth_database":"admin","username":"boss","password":"testpass","read_only":true}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("save read-only connection: %d %s", recorder.Code, recorder.Body)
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

	state := get(t, handler, "/api/state")
	if !strings.Contains(state.Body.String(), `"read_only":true`) {
		t.Fatalf("state does not carry read_only: %s", state.Body)
	}

	run := post(t, handler, "/api/run", `{"connection_id":"`+answer.ID+`","code":"// FAKE_GUARD"}`)
	if !strings.Contains(run.Body.String(), `"columns":["guard"]`) {
		t.Fatalf("read-only run did not get the guard: %s", run.Body)
	}
}

// Security: writing is not supported for now, so no request can make a source
// writable. An administrator who saves read_only:false still gets a read-only
// source, a standard user still cannot save a connection at all, and a run
// still goes through the guard after both tries.
func TestReadOnlyIsForcedOnEverySave(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler) // writable source

	// Make it read-only as the administrator.
	rec := boss.post(t, "/api/connection",
		`{"id":"`+id+`","name":"Reporting","host":"localhost","port":"27018","database":"sales","auth_database":"admin","username":"testuser","password":"testpass","read_only":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("administrator could not set read_only: %d %s", rec.Code, rec.Body)
	}

	sara := savedUser(t, handler, "sara", "sales")
	// sara has no group on this source, so she cannot even see it.
	if rec2 := sara.post(t, "/api/connection",
		`{"id":"`+id+`","name":"Reporting","host":"localhost","read_only":false}`); rec2.Code != http.StatusForbidden {
		t.Fatalf("standard user changing read_only: %d, want 403", rec2.Code)
	}
	// Even the administrator cannot turn writing on: a missing flag on a new
	// source loads as read-only too.
	rec = boss.post(t, "/api/connection",
		`{"name":"Plain","host":"localhost","port":"27018","database":"sales","auth_database":"admin","username":"boss","password":"testpass"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("administrator could not save a plain source: %d %s", rec.Code, rec.Body)
	}
	if rec := sara.post(t, "/api/connection",
		`{"name":"mine","host":"localhost","read_only":false}`); rec.Code != http.StatusForbidden {
		t.Fatalf("standard user adding a writable source: %d, want 403", rec.Code)
	}

	// Both sources are still read-only for the administrator.
	state := boss.get(t, "/api/state").Body.String()
	if !strings.Contains(state, `"read_only":true`) {
		t.Fatalf("read_only was turned off by a standard user: %s", state)
	}
	run := boss.post(t, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_GUARD"}`)
	if !strings.Contains(run.Body.String(), `"columns":["guard"]`) {
		t.Fatalf("run after the attack did not get the guard: %s", run.Body)
	}
}

// Security: a standard user who is given a read-only source can run it, and the
// run still gets the guard, so she cannot write through it.
func TestReadOnlyGuardAppliesToStandardUserRuns(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)

	rec := boss.post(t, "/api/connection",
		`{"name":"Given","host":"localhost","port":"27018","database":"sales","auth_database":"admin","username":"boss","password":"testpass","groups":["sales"],"read_only":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("save read-only source: %d %s", rec.Code, rec.Body)
	}
	var answer struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}

	sara := savedUser(t, handler, "sara", "sales")
	state := sara.get(t, "/api/state").Body.String()
	if !strings.Contains(state, `"read_only":true`) {
		t.Fatalf("sara does not see the read-only flag: %s", state)
	}
	run := sara.post(t, "/api/run", `{"connection_id":"`+answer.ID+`","code":"// FAKE_GUARD"}`)
	if !strings.Contains(run.Body.String(), `"columns":["guard"]`) {
		t.Fatalf("standard user run did not get the guard: %s", run.Body)
	}
}
