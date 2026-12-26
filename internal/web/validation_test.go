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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Roaphy/mongoscoop/internal/config"
)

// A host goes straight into the connection string, so a space or a URL
// separator is refused when the source is saved, not later at Test time.
func TestConnectionRejectsBadHostAndPort(t *testing.T) {
	handler := newServer(t, "")
	bad := []string{
		`{"name":"Bad","host":"bad host","port":"27018","database":"sales","username":"u","password":"p"}`,
		`{"name":"Bad","host":"user@host","port":"27018","database":"sales","username":"u","password":"p"}`,
		`{"name":"Bad","host":"host/path","port":"27018","database":"sales","username":"u","password":"p"}`,
		`{"name":"Bad","host":"host?x","port":"27018","database":"sales","username":"u","password":"p"}`,
		`{"name":"Bad","host":"host\nline","port":"27018","database":"sales","username":"u","password":"p"}`,
		`{"name":"Bad","host":"localhost","port":"0","database":"sales","username":"u","password":"p"}`,
		`{"name":"Bad","host":"localhost","port":"65536","database":"sales","username":"u","password":"p"}`,
		`{"name":"Bad","host":"localhost","port":"abc","database":"sales","username":"u","password":"p"}`,
	}
	for _, body := range bad {
		recorder := post(t, handler, "/api/connection", body)
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("%s was accepted: %d %s", body, recorder.Code, recorder.Body)
		}
	}
	// The two ends of the port range are allowed.
	for _, port := range []string{"1", "65535"} {
		body := fmt.Sprintf(`{"name":"Port %s","host":"localhost","port":%q,"database":"sales","username":"u","password":"p"}`, port, port)
		if recorder := post(t, handler, "/api/connection", body); recorder.Code != http.StatusOK {
			t.Errorf("port %s was refused: %d %s", port, recorder.Code, recorder.Body)
		}
	}
}

// A save that names an id that is not there must not create a connection under
// that id or skip the checks for a new source.
func TestUnknownConnectionIDIsRefusedOnSave(t *testing.T) {
	handler := newServer(t, "")
	body := `{"id":"missing-id","name":"Ghost","host":"localhost","port":"27018","database":"sales","username":"u","password":"p"}`
	recorder := post(t, handler, "/api/connection", body)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("a save with an unknown id: %d %s", recorder.Code, recorder.Body)
	}
	if state := get(t, handler, "/api/state").Body.String(); strings.Contains(state, "missing-id") || strings.Contains(state, "Ghost") {
		t.Errorf("the refused save created a connection: %s", state)
	}
}

// An edit that leaves the database or login box empty keeps the saved values,
// the same way an empty password box keeps the saved password.
func TestEditKeepsSavedDatabaseAndLogin(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	body := `{"id":"` + id + `","name":"Reporting","host":"localhost","port":"27018","password":""}`
	if recorder := post(t, handler, "/api/connection", body); recorder.Code != http.StatusOK {
		t.Fatalf("an edit with empty boxes: %d %s", recorder.Code, recorder.Body)
	}
	dir := os.Getenv("MONGOSCOOP_HOME")
	cfg, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	conn, ok := cfg.FindConnection(id)
	if !ok {
		t.Fatal("the connection is gone after the edit")
	}
	if conn.Database != "sales" || conn.Username != "testuser" || conn.AuthDatabase != "admin" || conn.Password != "testpass" {
		t.Errorf("the edit lost saved fields: %+v", conn)
	}
}

// Group names on a data source follow the same rule as on the Groups page.
func TestConnectionGroupsAreValidated(t *testing.T) {
	handler := newServer(t, "")
	for _, groups := range []string{
		`["ok","bad,group"]`,
		`["` + strings.Repeat("g", 41) + `"]`,
		`["line\nbreak"]`,
	} {
		body := `{"name":"Groups","host":"localhost","port":"27018","database":"sales","username":"u","password":"p","groups":` + groups + `}`
		if recorder := post(t, handler, "/api/connection", body); recorder.Code != http.StatusBadRequest {
			t.Errorf("groups %s were accepted: %d %s", groups, recorder.Code, recorder.Body)
		}
	}
	valid := `{"name":"Groups","host":"localhost","port":"27018","database":"sales","username":"u","password":"p","groups":["sales","ops"]}`
	if recorder := post(t, handler, "/api/connection", valid); recorder.Code != http.StatusOK {
		t.Errorf("valid groups were refused: %d %s", recorder.Code, recorder.Body)
	}
}

// The account form knows two roles, and a group name on an account follows the
// group rule. An empty role still means a standard user.
func TestUserSaveValidatesRoleAndGroups(t *testing.T) {
	handler := newServer(t, "")
	for _, body := range []string{
		`{"username":"eve","password":"eve-temp-pass1","role":"superuser"}`,
		`{"username":"eve","password":"eve-temp-pass1","role":"user","groups":["bad,group"]}`,
	} {
		if recorder := post(t, handler, "/api/user", body); recorder.Code != http.StatusBadRequest {
			t.Errorf("%s was accepted: %d %s", body, recorder.Code, recorder.Body)
		}
	}
	if recorder := post(t, handler, "/api/user", `{"username":"eve","password":"eve-temp-pass1"}`); recorder.Code != http.StatusOK {
		t.Fatalf("an account with no role: %d %s", recorder.Code, recorder.Body)
	}
	dir := os.Getenv("MONGOSCOOP_HOME")
	cfg, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	user, ok := cfg.FindUser("eve")
	if !ok || user.Role != config.RoleUser {
		t.Errorf("eve = %+v, want a standard user", user)
	}
}

// Every account named in a group must exist, so a group cannot be made with no
// account by a mistyped name.
func TestGroupSaveRefusesUnknownAccounts(t *testing.T) {
	handler := newServer(t, "")
	for _, body := range []string{
		`{"name":"ops","users":["ghost"]}`,
		`{"name":"ops","users":["admin","ghost"]}`,
	} {
		recorder := post(t, handler, "/api/group", body)
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("%s was accepted: %d %s", body, recorder.Code, recorder.Body)
		}
		if !strings.Contains(recorder.Body.String(), "no account called ghost") {
			t.Errorf("the answer does not name the unknown account: %s", recorder.Body)
		}
	}
	if state := get(t, handler, "/api/state").Body.String(); strings.Contains(state, `"ops"`) {
		t.Errorf("the refused group was created: %s", state)
	}
	if recorder := post(t, handler, "/api/group", `{"name":"ops","users":["admin"]}`); recorder.Code != http.StatusOK {
		t.Errorf("a group with a real account: %d %s", recorder.Code, recorder.Body)
	}
	// The name rule still holds at its two ends.
	okName := `{"name":"` + strings.Repeat("g", 40) + `","users":["admin"]}`
	if recorder := post(t, handler, "/api/group", okName); recorder.Code != http.StatusOK {
		t.Errorf("a 40-character group name: %d %s", recorder.Code, recorder.Body)
	}
	tooLong := `{"name":"` + strings.Repeat("h", 41) + `","users":["admin"]}`
	if recorder := post(t, handler, "/api/group", tooLong); recorder.Code != http.StatusBadRequest {
		t.Errorf("a 41-character group name: %d %s", recorder.Code, recorder.Body)
	}
}

// A script save with an id that is not there is refused, and the name has a
// length limit.
func TestScriptSaveChecksIDAndNameLength(t *testing.T) {
	handler := newServer(t, "")
	if recorder := post(t, handler, "/api/script", `{"id":"gone","name":"Query","code":"emit([]);"}`); recorder.Code != http.StatusNotFound {
		t.Errorf("a save with an unknown id: %d %s", recorder.Code, recorder.Body)
	}
	name120 := strings.Repeat("n", 120)
	if recorder := post(t, handler, "/api/script", fmt.Sprintf(`{"name":%q,"code":"emit([]);"}`, name120)); recorder.Code != http.StatusOK {
		t.Errorf("a 120-character script name: %d %s", recorder.Code, recorder.Body)
	}
	name121 := strings.Repeat("n", 121)
	if recorder := post(t, handler, "/api/script", fmt.Sprintf(`{"name":%q,"code":"emit([]);"}`, name121)); recorder.Code != http.StatusBadRequest {
		t.Errorf("a 121-character script name: %d %s", recorder.Code, recorder.Body)
	}
}

// A run label is short enough for a file name and a table cell. The limit counts
// letters as a person counts them, not bytes.
func TestRunLabelBoundary(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	label120 := strings.Repeat("é", 120)
	body := fmt.Sprintf(`{"connection_id":%q,"code":"// FAKE_ROWS","label":%q}`, id, label120)
	if recorder := post(t, handler, "/api/run", body); recorder.Code != http.StatusOK {
		t.Errorf("a 120-character label: %d %s", recorder.Code, recorder.Body)
	}
	label121 := strings.Repeat("é", 121)
	body = fmt.Sprintf(`{"connection_id":%q,"code":"// FAKE_ROWS","label":%q}`, id, label121)
	if recorder := post(t, handler, "/api/run", body); recorder.Code != http.StatusBadRequest {
		t.Errorf("a 121-character label: %d %s", recorder.Code, recorder.Body)
	}
}

// A run share accepts the id with spaces around it, the same way the other
// endpoints trim what they read.
func TestRunShareTrimsTheID(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	runID := runScript(t, boss, id, "share me")

	body := fmt.Sprintf(`{"id":"  %s  ","visibility":"public"}`, runID)
	recorder := boss.post(t, "/api/runs/share", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("a share with spaces around the id: %d %s", recorder.Code, recorder.Body)
	}
	if !strings.Contains(recorder.Body.String(), `"visibility":"public"`) {
		t.Errorf("the run was not shared: %s", recorder.Body)
	}
}

// A null database list from the server reaches the page as an empty array.
func TestDatabasesNullListIsAnEmptyArray(t *testing.T) {
	t.Setenv("FAKE_DB_NULL", "1")
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	recorder := post(t, handler, "/api/connection/databases", `{"id":"`+id+`"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("databases: %d %s", recorder.Code, recorder.Body)
	}
	if !strings.Contains(recorder.Body.String(), `"databases":[]`) {
		t.Errorf("a null list was sent as it was: %s", recorder.Body)
	}
}

// A huge name or password is a clear client error, and it must not be counted
// as a failed sign-in against the computer.
func TestLoginRejectsOverlongNameAndPassword(t *testing.T) {
	server, handler := newTestServer(t, "")
	server.cfg.SigninAttempts = 2
	stranger := signedOut(handler)

	longName := strings.Repeat("a", 65)
	if code := stranger.post(t, "/api/login", fmt.Sprintf(`{"username":%q,"password":"wrong-password-1"}`, longName)).Code; code != http.StatusBadRequest {
		t.Errorf("a 65-character username: %d, want 400", code)
	}
	longPass := strings.Repeat("a", 1025)
	if code := stranger.post(t, "/api/login", `{"username":"admin","password":"`+longPass+`"}`).Code; code != http.StatusBadRequest {
		t.Errorf("a 1025-character password: %d, want 400", code)
	}
	// The two refusals above did not fill the two-try limit. The longest values
	// that are allowed get the plain wrong-login answer, not a 400 or a 429.
	allowedName := strings.Repeat("b", 64)
	allowedPass := strings.Repeat("a", 1024)
	if code := stranger.post(t, "/api/login", fmt.Sprintf(`{"username":%q,"password":%q}`, allowedName, allowedPass)).Code; code != http.StatusUnauthorized {
		t.Errorf("a 64/1024 login: %d, want 401", code)
	}
	if code := stranger.post(t, "/api/login", `{"username":"admin","password":"wrong-password-1"}`).Code; code != http.StatusUnauthorized {
		t.Errorf("the second failed try: %d, want 401", code)
	}
}

// The company name and help address count characters, not bytes, and the help
// address must look like one address.
func TestSettingsLengthsAndHelpEmail(t *testing.T) {
	handler := newServer(t, "")
	company60 := strings.Repeat("é", 60)
	body := fmt.Sprintf(`{"company_name":%q}`, company60)
	if recorder := post(t, handler, "/api/settings", body); recorder.Code != http.StatusOK {
		t.Fatalf("a 60-character company name: %d %s", recorder.Code, recorder.Body)
	}
	if state := get(t, handler, "/api/state").Body.String(); !strings.Contains(state, company60) {
		t.Errorf("the company name was not saved: %s", state)
	}
	company61 := strings.Repeat("é", 61)
	if recorder := post(t, handler, "/api/settings", fmt.Sprintf(`{"company_name":%q}`, company61)); recorder.Code != http.StatusBadRequest {
		t.Errorf("a 61-character company name: %d", recorder.Code)
	}

	email120 := strings.Repeat("a", 60) + "@" + strings.Repeat("b", 59)
	if recorder := post(t, handler, "/api/settings", fmt.Sprintf(`{"help_email":%q}`, email120)); recorder.Code != http.StatusOK {
		t.Errorf("a 120-character help address: %d %s", recorder.Code, recorder.Body)
	}
	email121 := strings.Repeat("a", 61) + "@" + strings.Repeat("b", 59)
	if recorder := post(t, handler, "/api/settings", fmt.Sprintf(`{"help_email":%q}`, email121)); recorder.Code != http.StatusBadRequest {
		t.Errorf("a 121-character help address: %d", recorder.Code)
	}
	for _, bad := range []string{"a b@c", "@x", "x@", "a@b@c", "a@b c", "<a@b>"} {
		if recorder := post(t, handler, "/api/settings", fmt.Sprintf(`{"help_email":%q}`, bad)); recorder.Code != http.StatusBadRequest {
			t.Errorf("help address %q was accepted: %d", bad, recorder.Code)
		}
	}
	if recorder := post(t, handler, "/api/settings", `{"help_email":"it@example.com"}`); recorder.Code != http.StatusOK {
		t.Errorf("a good help address: %d %s", recorder.Code, recorder.Body)
	}
}

// The read endpoints only take GET, and their refusal says so.
func TestReadEndpointsRefuseOtherMethods(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	paths := []string{
		"/", "/api/state", "/api/runs", "/api/runs/20260101-000000-abcd/csv",
		"/api/audit", "/api/audit.csv", "/api/users.csv", "/api/session/watch",
	}
	for _, path := range paths {
		recorder := boss.post(t, path, `{}`)
		if recorder.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s = %d %s, want 405", path, recorder.Code, recorder.Body)
		}
		if !strings.Contains(recorder.Body.String(), "only takes GET") {
			t.Errorf("POST %s: the refusal does not name the method: %s", path, recorder.Body)
		}
	}
}

// The JSON value null and an empty body are not requests. Before this was
// checked, null decoded into an empty struct and looked valid.
func TestNullJSONBodyIsRefused(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)

	recorder := boss.post(t, "/api/script/delete", `null`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("a null body = %d %s, want 400", recorder.Code, recorder.Body)
	}
	if !strings.Contains(recorder.Body.String(), "bad request") {
		t.Errorf("the null body answer = %s", recorder.Body)
	}
	empty := boss.post(t, "/api/script/delete", "   ")
	if empty.Code != http.StatusBadRequest {
		t.Errorf("an empty body = %d %s, want 400", empty.Code, empty.Body)
	}
}

// A browser that is waiting for a long run is not idle. A second request from
// it must not sign it out because the run passed the idle time.
func TestBusySessionIsNotExpiredByAnotherRequest(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	token := boss.cookie.Value

	server.sessionMu.Lock()
	live := server.sessions[token]
	live.expires = time.Now().Add(-time.Minute)
	live.busy = 1
	server.sessions[token] = live
	server.sessionMu.Unlock()

	if recorder := boss.get(t, "/api/state"); recorder.Code != http.StatusOK {
		t.Errorf("the state while a run is in flight: %d %s", recorder.Code, recorder.Body)
	}
}

// A share value is one of the three words; anything else is a client error.
func TestShareRefusesAnUnknownVisibility(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	runID := runScript(t, boss, id, "share word")

	recorder := boss.post(t, "/api/runs/share", fmt.Sprintf(`{"id":%q,"visibility":"everyone"}`, runID))
	if recorder.Code != http.StatusBadRequest {
		t.Errorf("an unknown visibility = %d %s, want 400", recorder.Code, recorder.Body)
	}
	var answer map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatalf("the refusal is not JSON: %v", err)
	}
	if answer["ok"] != false {
		t.Errorf("the refusal = %v", answer)
	}
}
