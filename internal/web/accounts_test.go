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
	"bufio"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Roaphy/mongoscoop/internal/config"
)

// saveConnectionFor saves a connection the administrator gave to one group.
func saveConnectionFor(t *testing.T, c *client, name, group string) string {
	t.Helper()
	body := fmt.Sprintf(
		`{"name":%q,"host":"localhost","port":"27018","database":"sales","auth_database":"admin","username":"testuser","password":"testpass","groups":[%q]}`,
		name, group)
	recorder := c.post(t, "/api/connection", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("save connection %q for group %q: %d %s", name, group, recorder.Code, recorder.Body)
	}
	var answer struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	return answer.ID
}

func runScript(t *testing.T, c *client, connectionID, label string) string {
	t.Helper()
	body := fmt.Sprintf(`{"connection_id":%q,"code":"// FAKE_ROWS","label":%q}`, connectionID, label)
	recorder := c.post(t, "/api/run", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("run %q: %d %s", label, recorder.Code, recorder.Body)
	}
	var answer struct {
		OK  bool `json:"ok"`
		Run struct {
			ID string `json:"id"`
		} `json:"run"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatalf("%v: %s", err, recorder.Body)
	}
	if !answer.OK || answer.Run.ID == "" {
		t.Fatalf("run %q failed: %s", label, recorder.Body)
	}
	return answer.Run.ID
}

// savedUser creates a person, signs in with the temporary password, replaces it
// the way the page does, and hands back a signed-in browser.
func savedUser(t *testing.T, handler http.Handler, username, group string) *client {
	t.Helper()
	temporary := username + "-temp-pass"
	body := fmt.Sprintf(`{"username":%q,"password":%q,"role":"user","groups":[%q]}`, username, temporary, group)
	if recorder := post(t, handler, "/api/user", body); recorder.Code != http.StatusOK {
		t.Fatalf("create %s: %d %s", username, recorder.Code, recorder.Body)
	}
	first := login(t, handler, username, temporary)
	chosen := username + "-chosen-pass"
	change := fmt.Sprintf(`{"new_password":%q,"confirm_password":%q}`, chosen, chosen)
	if recorder := first.post(t, "/api/password", change); recorder.Code != http.StatusOK {
		t.Fatalf("the first password change for %s: %d %s", username, recorder.Code, recorder.Body)
	}
	return login(t, handler, username, chosen)
}

func TestStandardUserOnlyGetsTheConnectionsGivenToThem(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	adminConn := saveConnection(t, handler)

	sara := savedUser(t, handler, "sara", "sales")

	// Nothing has been handed to her yet, and she cannot help herself.
	state := sara.get(t, "/api/state").Body.String()
	if !strings.Contains(state, `"is_admin":false`) {
		t.Errorf("state = %s", state)
	}
	if !strings.Contains(state, `"connections":[]`) {
		t.Errorf("a standard user starts with no connections: %s", state)
	}
	if !strings.Contains(state, `"users":[]`) {
		t.Errorf("a standard user is sent the account list: %s", state)
	}
	if strings.Contains(state, adminConn) {
		t.Errorf("sara sees the administrator's connection: %s", state)
	}

	if recorder := sara.post(t, "/api/connection", `{"name":"mine","host":"localhost"}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("a standard user adding a connection: %d %s", recorder.Code, recorder.Body)
	}
	if recorder := sara.post(t, "/api/connection/delete", `{"id":"`+adminConn+`"}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("a standard user deleting a connection: %d", recorder.Code)
	}
	if recorder := sara.post(t, "/api/run", `{"connection_id":"`+adminConn+`","code":"// FAKE_ROWS"}`); recorder.Code != http.StatusNotFound {
		t.Fatalf("a standard user running a connection she cannot see: %d", recorder.Code)
	}
	if recorder := sara.post(t, "/api/connection/test", `{"id":"`+adminConn+`"}`); !strings.Contains(recorder.Body.String(), `"ok":false`) {
		t.Errorf("testing a connection she cannot see: %s", recorder.Body)
	}

	// The administrator gives one to her group; now it is in her list and it runs.
	given := saveConnectionFor(t, boss, "Sara reporting", "sales")
	state = sara.get(t, "/api/state").Body.String()
	if !strings.Contains(state, given) {
		t.Fatalf("the connection given to sara's group is missing: %s", state)
	}
	if !strings.Contains(state, `"groups":["sales"]`) {
		t.Errorf("the group is not in the state: %s", state)
	}

	// Another group does not get it.
	omar := savedUser(t, handler, "omar", "ops")
	if state := omar.get(t, "/api/state").Body.String(); strings.Contains(state, given) {
		t.Errorf("another group sees the connection: %s", state)
	}
	runID := runScript(t, sara, given, "sara export")
	if state := sara.get(t, "/api/state").Body.String(); !strings.Contains(state, runID) {
		t.Errorf("her own run is not in her history: %s", state)
	}
}

// A data source can be given to more than one group, and then both groups may
// use it.
func TestSourceGivenToTwoGroups(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)

	recorder := boss.post(t, "/api/connection",
		`{"name":"Shared source","host":"localhost","port":"27018","database":"sales","username":"testuser","password":"testpass","groups":["sales","ops"]}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("save a source for two groups: %d %s", recorder.Code, recorder.Body)
	}
	var saved struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}

	sara := savedUser(t, handler, "sara", "sales")
	omar := savedUser(t, handler, "omar", "ops")
	sam := savedUser(t, handler, "sam", "finance")
	for _, who := range []struct {
		name   string
		client *client
	}{
		{"sara", sara}, {"omar", omar},
	} {
		if state := who.client.get(t, "/api/state").Body.String(); !strings.Contains(state, saved.ID) {
			t.Errorf("%s does not see a source given to their group: %s", who.name, state)
		}
	}
	if state := sam.get(t, "/api/state").Body.String(); strings.Contains(state, saved.ID) {
		t.Errorf("another group sees the source: %s", state)
	}
	if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"groups":["ops","sales"]`) {
		t.Errorf("the source does not say both groups: %s", state)
	}
}

// One account can be in more than one group, and then sees the data sources of
// all of them.
func TestAccountInTwoGroupsSeesBoth(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	salesSource := saveConnectionFor(t, boss, "Sales source", "sales")
	opsSource := saveConnectionFor(t, boss, "Ops source", "ops")
	financeSource := saveConnectionFor(t, boss, "Finance source", "finance")

	body := `{"username":"rana","password":"rana-temp-pass","role":"user","groups":["sales","ops"]}`
	if recorder := boss.post(t, "/api/user", body); recorder.Code != http.StatusOK {
		t.Fatalf("create rana: %d %s", recorder.Code, recorder.Body)
	}
	first := login(t, handler, "rana", "rana-temp-pass")
	chosen := "rana-chosen-pass"
	change := fmt.Sprintf(`{"new_password":%q,"confirm_password":%q}`, chosen, chosen)
	if recorder := first.post(t, "/api/password", change); recorder.Code != http.StatusOK {
		t.Fatalf("the first password change: %d %s", recorder.Code, recorder.Body)
	}
	rana := login(t, handler, "rana", chosen)

	state := rana.get(t, "/api/state").Body.String()
	if !strings.Contains(state, `"my_groups":["ops","sales"]`) {
		t.Errorf("the account's groups are missing: %s", state)
	}
	for _, id := range []string{salesSource, opsSource} {
		if !strings.Contains(state, id) {
			t.Errorf("a two-group account misses one of its sources (%s): %s", id, state)
		}
	}
	if strings.Contains(state, financeSource) {
		t.Errorf("a two-group account sees another group's source: %s", state)
	}
	runScript(t, rana, salesSource, "rana on sales")
	runScript(t, rana, opsSource, "rana on ops")
	if recorder := rana.post(t, "/api/run", `{"connection_id":"`+financeSource+`","code":"// FAKE_ROWS"}`); recorder.Code != http.StatusNotFound {
		t.Fatalf("running another group's source: %d", recorder.Code)
	}
}

func TestRunsArePrivateUntilShared(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	adminConn := saveConnection(t, handler)
	adminRun := runScript(t, boss, adminConn, "admin export")

	sara := savedUser(t, handler, "sara", "sales")
	omar := savedUser(t, handler, "omar", "ops")
	sam := savedUser(t, handler, "sam", "sales")

	saraRun := runScript(t, sara, saveConnectionFor(t, boss, "Sara reporting", "sales"), "sara export")
	omarRun := runScript(t, omar, saveConnectionFor(t, boss, "Omar reporting", "ops"), "omar export")

	// Private is the default: another account sees neither the run nor its CSV.
	if state := omar.get(t, "/api/state").Body.String(); strings.Contains(state, saraRun) {
		t.Errorf("omar sees sara's private run: %s", state)
	}
	if recorder := omar.get(t, "/api/runs/"+saraRun+"/csv"); recorder.Code != http.StatusNotFound {
		t.Fatalf("downloading someone else's private CSV: %d", recorder.Code)
	}
	if recorder := omar.post(t, "/api/runs/share", `{"id":"`+saraRun+`","visibility":"public"}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("sharing a run that is not yours: %d", recorder.Code)
	}

	// Group: the sales people see it, ops does not.
	if recorder := sara.post(t, "/api/runs/share", `{"id":"`+saraRun+`","visibility":"group"}`); recorder.Code != http.StatusOK {
		t.Fatalf("sharing with the group: %d %s", recorder.Code, recorder.Body)
	}
	if state := sam.get(t, "/api/state").Body.String(); !strings.Contains(state, saraRun) {
		t.Errorf("the group member does not see the run: %s", state)
	}
	if state := omar.get(t, "/api/state").Body.String(); strings.Contains(state, saraRun) {
		t.Errorf("another group sees the run: %s", state)
	}

	// Public: anyone signed in, and the CSV download too.
	if recorder := sara.post(t, "/api/runs/share", `{"id":"`+saraRun+`","visibility":"public"}`); recorder.Code != http.StatusOK {
		t.Fatalf("sharing publicly: %d %s", recorder.Code, recorder.Body)
	}
	if state := omar.get(t, "/api/state").Body.String(); !strings.Contains(state, saraRun) {
		t.Errorf("a public run is not visible: %s", state)
	}
	if recorder := omar.get(t, "/api/runs/"+saraRun+"/csv"); recorder.Code != http.StatusOK {
		t.Fatalf("downloading a public CSV: %d", recorder.Code)
	}

	// Back to private, and it is gone again.
	if recorder := sara.post(t, "/api/runs/share", `{"id":"`+saraRun+`","visibility":"private"}`); recorder.Code != http.StatusOK {
		t.Fatalf("making it private again: %d %s", recorder.Code, recorder.Body)
	}
	if state := omar.get(t, "/api/state").Body.String(); strings.Contains(state, saraRun) {
		t.Errorf("a private run stayed visible: %s", state)
	}

	// Sharing never moved anyone else's run around.
	if state := sara.get(t, "/api/state").Body.String(); strings.Contains(state, omarRun) {
		t.Errorf("sara sees omar's private run: %s", state)
	}

	// An account created without a group joins "public", so a group share from
	// the administrator has somewhere to go.
	nina := savedUser(t, handler, "nina", "")
	if state := nina.get(t, "/api/state").Body.String(); !strings.Contains(state, `"my_groups":["public"]`) {
		t.Errorf("a new account is not in the public group: %s", state)
	}
	if recorder := boss.post(t, "/api/runs/share", `{"id":"`+adminRun+`","visibility":"group"}`); recorder.Code != http.StatusOK {
		t.Fatalf("a group share on the default group: %d %s", recorder.Code, recorder.Body)
	}
	if state := nina.get(t, "/api/state").Body.String(); !strings.Contains(state, adminRun) {
		t.Errorf("a public-group member does not see the group run: %s", state)
	}
	if state := omar.get(t, "/api/state").Body.String(); strings.Contains(state, adminRun) {
		t.Errorf("another group sees the group run: %s", state)
	}
}

// A username must be plain text, and one name belongs to one account.
func TestUsernamesAreValidAndNotRepeated(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	savedUser(t, handler, "sara", "sales")

	bad := []string{
		`{"username":"sara two","password":"temp-pass-100"}`,  // a space
		`{"username":"s@ra","password":"temp-pass-100"}`,      // a symbol
		`{"username":"sara!","password":"temp-pass-100"}`,     // a symbol at the end
		`{"username":"s","password":"temp-pass-100"}`,         // too short
		`{"username":"","password":"temp-pass-100"}`,          // empty
		`{"username":"sara/../x","password":"temp-pass-100"}`, // a path
	}
	for _, body := range bad {
		if recorder := boss.post(t, "/api/user", body); recorder.Code != http.StatusBadRequest {
			t.Errorf("a bad username was accepted: %s gave %d %s", body, recorder.Code, recorder.Body)
		}
	}

	// The same name again is refused, so two accounts cannot share one name.
	if recorder := boss.post(t, "/api/user", `{"username":"sara","password":"temp-pass-100"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("a repeated username: %d %s", recorder.Code, recorder.Body)
	}
	if recorder := boss.post(t, "/api/user", `{"username":"SARA","password":"temp-pass-100"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("a repeated username in another case: %d %s", recorder.Code, recorder.Body)
	}
	if !strings.Contains(boss.post(t, "/api/user", `{"username":"sara","password":"temp-pass-100"}`).Body.String(), "already taken") {
		t.Error("the answer does not say the name is taken")
	}

	// The form sends the name it opened, and then the same name is an edit.
	if recorder := boss.post(t, "/api/user", `{"username":"sara","original":"sara","role":"user","groups":["sales","ops"]}`); recorder.Code != http.StatusOK {
		t.Fatalf("editing an account by its own name: %d %s", recorder.Code, recorder.Body)
	}
	if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"groups":["ops","sales"]`) {
		t.Errorf("the edit did not stick: %s", state)
	}
	if strings.Count(boss.get(t, "/api/state").Body.String(), `"username":"sara"`) != 1 {
		t.Error("editing made a second account")
	}
}

// One account, one browser: a new sign-in ends the older one, and another
// account keeps its own session.
func TestOneAccountHasOneSession(t *testing.T) {
	handler := newServer(t, "")
	sara := savedUser(t, handler, "sara", "sales")

	first := login(t, handler, DefaultUsername, testPassword)
	if code := first.get(t, "/api/state").Code; code != http.StatusOK {
		t.Fatalf("the first browser: %d", code)
	}
	second := login(t, handler, DefaultUsername, testPassword)
	if code := second.get(t, "/api/state").Code; code != http.StatusOK {
		t.Fatalf("the second browser: %d", code)
	}
	if code := first.get(t, "/api/state").Code; code != http.StatusUnauthorized {
		t.Errorf("the older sign-in still works: %d", code)
	}

	// Another account is not touched by that, and the name is read without regard
	// to letter case.
	third := login(t, handler, strings.ToUpper(DefaultUsername), testPassword)
	if code := third.get(t, "/api/state").Code; code != http.StatusOK {
		t.Fatalf("the third browser: %d", code)
	}
	if code := second.get(t, "/api/state").Code; code != http.StatusUnauthorized {
		t.Errorf("a sign-in made with another case of the name kept the old session: %d", code)
	}
	if code := sara.get(t, "/api/state").Code; code != http.StatusOK {
		t.Errorf("another account lost its session: %d", code)
	}
}

// The rest of the settings: stored, shown in the state, and checked.
func TestMoreSettingsAreSaved(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)

	body := `{"idle_minutes":9,"keep_days":12,"keep_runs":40,"preview_rows":50,` +
		`"signin_attempts":3,"signin_lock_minutes":45,"audit_days":14,"max_rows":500,` +
		`"company_name":"  Acme Trading  ","help_email":"it@example.com"}`
	if recorder := boss.post(t, "/api/settings", body); recorder.Code != http.StatusOK {
		t.Fatalf("saving: %d %s", recorder.Code, recorder.Body)
	}
	state := boss.get(t, "/api/state").Body.String()
	for _, want := range []string{
		`"idle_minutes":9`, `"keep_days":12`, `"keep_runs":40`, `"preview_rows":50`,
		`"signin_attempts":3`, `"signin_lock_minutes":45`, `"audit_days":14`, `"max_rows":500`,
		`"company_name":"Acme Trading"`, `"help_email":"it@example.com"`,
	} {
		if !strings.Contains(state, want) {
			t.Errorf("the state does not hold %s: %s", want, state)
		}
	}
	if got := server.previewRows(); got != 50 {
		t.Errorf("preview rows = %d, want 50", got)
	}
	if got := server.maxRows(); got != 500 {
		t.Errorf("max rows = %d, want 500", got)
	}

	for _, bad := range []string{
		`{"keep_runs":-1}`, `{"keep_runs":1001}`, `{"preview_rows":5001}`,
		`{"max_rows":-1}`, `{"signin_attempts":101}`, `{"signin_lock_minutes":-1}`, `{"signin_lock_minutes":1441}`, `{"audit_days":3651}`,
		`{"company_name":"` + strings.Repeat("x", 61) + `"}`,
		`{"help_email":"no-at-sign"}`,
	} {
		if recorder := boss.post(t, "/api/settings", bad); recorder.Code != http.StatusBadRequest {
			t.Errorf("an out-of-range setting was accepted: %s gave %d", bad, recorder.Code)
		}
	}
}

// The start of week is an administrator setting with three allowed values.
func TestWeekStartSettingIsSavedAndValidated(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	state := boss.get(t, "/api/state").Body.String()
	if !strings.Contains(state, `"week_start":"monday"`) {
		t.Errorf("state lacks default week_start monday: %s", state)
	}
	for _, day := range []string{"saturday", "sunday", "monday"} {
		rec := boss.post(t, "/api/settings", `{"week_start":"`+day+`"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("save week_start %s: %d %s", day, rec.Code, rec.Body)
		}
		if got := server.weekStart(); got != day {
			t.Errorf("server weekStart = %q, want %q", got, day)
		}
		if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"week_start":"`+day+`"`) {
			t.Errorf("state lacks week_start %q: %s", day, state)
		}
	}
	for _, bad := range []string{
		`{"week_start":"friday"}`, `{"week_start":"mon"}`, `{"week_start":"monday<script>"}`,
	} {
		rec := boss.post(t, "/api/settings", bad)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("bad week_start was accepted: %s gave %d", bad, rec.Code)
		}
	}
	sara := savedUser(t, handler, "sara", "sales")
	if rec := sara.post(t, "/api/settings", `{"week_start":"saturday"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("a standard user changing week_start: %d %s", rec.Code, rec.Body)
	}
}

// The sign-in page wears the administrator's company name and help address,
// and the product name stays the same whatever the settings say.
func TestLoginPageUsesTheCompanyNameAndHelp(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)

	body := `{"idle_minutes":5,"keep_days":30,"keep_runs":25,"preview_rows":200,` +
		`"signin_attempts":10,"audit_days":30,"max_rows":1000000,` +
		`"company_name":"Acme Trading","help_email":"it@example.com"}`
	if recorder := boss.post(t, "/api/settings", body); recorder.Code != http.StatusOK {
		t.Fatalf("saving: %d %s", recorder.Code, recorder.Body)
	}
	page := signedOut(handler).get(t, "/login").Body.String()
	if !strings.Contains(page, "Mongo Scoop") {
		t.Error("the sign-in page does not show the name")
	}
	if !strings.Contains(page, "Acme Trading") {
		t.Error("the sign-in page does not show the company name")
	}
	if !strings.Contains(page, "First sign-in, or no access?") {
		t.Error("the sign-in page does not say who to ask on a first sign-in")
	}
	if !strings.Contains(page, `mailto:it@example.com`) {
		t.Error("the sign-in page does not show the help address")
	}
	for _, left := range []string{"{{site}}", "{{company}}", "{{help}}", "{{support}}"} {
		if strings.Contains(page, left) {
			t.Errorf("the placeholder %s was served as it is", left)
		}
	}

	// An empty help address and no company leave no line at all.
	empty := `{"idle_minutes":5,"keep_days":30,"keep_runs":25,"preview_rows":200,` +
		`"signin_attempts":10,"audit_days":30,"max_rows":1000000}`
	if recorder := boss.post(t, "/api/settings", empty); recorder.Code != http.StatusOK {
		t.Fatalf("saving without help: %d %s", recorder.Code, recorder.Body)
	}
	page = signedOut(handler).get(t, "/login").Body.String()
	if strings.Contains(page, "mailto:") {
		t.Error("the sign-in page shows a help line with no address")
	}
	if strings.Contains(page, "login-company") {
		t.Error("the sign-in page shows a company line with no company")
	}
}

// The sign-in footer has a Support link that points at the README Support
// section by default, opens external links safely, is configurable, and
// disappears in air-gapped builds. Unsafe URLs never reach the page.
func TestLoginPageFooterSupportLink(t *testing.T) {
	server, handler := newTestServer(t, "")
	page := signedOut(handler).get(t, "/login").Body.String()
	for _, want := range []string{
		`&copy; 2026 Roaphy`,
		`by <strong>Roaphy</strong>`,
		`id="login-support-entry"`,
		`class="footer-link" id="login-support"`,
		`href="https://github.com/Roaphy/mongoscoop#support"`,
		`target="_blank" rel="noopener noreferrer"`,
		`>Support</a>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the sign-in footer is missing %s", want)
		}
	}
	if strings.Contains(page, "{{support}}") {
		t.Error("the support placeholder was served as it is")
	}

	// A custom URL is escaped into the link, and the query marks it external.
	server.mu.Lock()
	server.cfg.SupportURL = "https://support.example.com/help?team=scoop&lang=en"
	server.mu.Unlock()
	page = signedOut(handler).get(t, "/login").Body.String()
	if !strings.Contains(page, `href="https://support.example.com/help?team=scoop&amp;lang=en"`) {
		t.Error("the custom Support URL is not in the sign-in footer")
	}
	if !strings.Contains(page, `rel="noopener noreferrer"`) {
		t.Error("the custom external Support link has no safe rel attributes")
	}

	// A mailto destination works without opening a blank tab.
	server.mu.Lock()
	server.cfg.SupportURL = "mailto:support@example.com"
	server.mu.Unlock()
	page = signedOut(handler).get(t, "/login").Body.String()
	if !strings.Contains(page, `href="mailto:support@example.com"`) {
		t.Error("the mailto Support URL is not in the sign-in footer")
	}
	if strings.Contains(page, `target="_blank"`) {
		t.Error("a mailto Support link opens a new tab")
	}

	// Air-gap mode removes the Support link.
	server.mu.Lock()
	server.cfg.SupportURL = "https://support.example.com/help"
	server.cfg.DisableExternalLinks = true
	server.mu.Unlock()
	page = signedOut(handler).get(t, "/login").Body.String()
	if strings.Contains(page, "login-support") {
		t.Error("air-gapped sign-in page still shows the Support link")
	}

	// Script schemes and URLs with credentials never reach the page.
	for _, bad := range []string{
		"javascript:alert(1)",
		"data:text/html,hello",
		"https://user:secret@example.com/support",
		"https://example.com/a b",
		"//example.com/support",
	} {
		server.mu.Lock()
		server.cfg.SupportURL = bad
		server.cfg.DisableExternalLinks = false
		server.mu.Unlock()
		page = signedOut(handler).get(t, "/login").Body.String()
		if strings.Contains(page, "login-support") {
			t.Errorf("unsafe Support URL %q is rendered", bad)
		}
		if strings.Contains(page, "javascript:") || strings.Contains(page, "user:secret") {
			t.Errorf("unsafe Support URL %q leaked into the page", bad)
		}
	}
}

// The Support URL can be changed from Settings, keeps the default when blank,
// validates the destination and applies to the sign-in footer.
func TestSupportURLSettingIsSavedAndValidated(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	const defaultURL = "https://github.com/Roaphy/mongoscoop#support"

	if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"support_url":"`+defaultURL+`"`) {
		t.Errorf("the state does not hold the default support URL: %s", state)
	}

	custom := "https://support.example.com/help"
	recorder := boss.post(t, "/api/settings", `{"support_url":"`+custom+`"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("saving the Support URL: %d %s", recorder.Code, recorder.Body)
	}
	if !strings.Contains(recorder.Body.String(), `"support_url":"`+custom+`"`) {
		t.Errorf("the save answer does not hold the Support URL: %s", recorder.Body)
	}
	if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"support_url":"`+custom+`"`) {
		t.Errorf("the state does not hold the saved Support URL: %s", state)
	}
	page := signedOut(handler).get(t, "/login").Body.String()
	if !strings.Contains(page, `href="`+custom+`"`) {
		t.Error("the sign-in footer does not use the saved Support URL")
	}
	if !strings.Contains(page, `target="_blank" rel="noopener noreferrer"`) {
		t.Error("the saved external Support link has no safe rel attributes")
	}

	// A partial settings save leaves the Support URL alone.
	if recorder := boss.post(t, "/api/settings", `{"idle_minutes":9}`); recorder.Code != http.StatusOK {
		t.Fatalf("a partial settings save: %d %s", recorder.Code, recorder.Body)
	}
	if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"support_url":"`+custom+`"`) {
		t.Errorf("a partial settings save changed the Support URL: %s", state)
	}

	// A mailto address is valid and does not open a blank tab.
	if recorder := boss.post(t, "/api/settings", `{"support_url":"mailto:support@example.com"}`); recorder.Code != http.StatusOK {
		t.Fatalf("saving a mailto Support URL: %d %s", recorder.Code, recorder.Body)
	}
	page = signedOut(handler).get(t, "/login").Body.String()
	if !strings.Contains(page, `href="mailto:support@example.com"`) {
		t.Error("the sign-in footer does not use the mailto Support URL")
	}
	if strings.Contains(page, `target="_blank"`) {
		t.Error("a mailto Support link opens a new tab")
	}

	// Empty or blank values keep the default destination.
	for _, blank := range []string{`{"support_url":""}`, `{"support_url":"   "}`} {
		if recorder := boss.post(t, "/api/settings", blank); recorder.Code != http.StatusOK {
			t.Fatalf("saving a blank Support URL: %d %s", recorder.Code, recorder.Body)
		}
		if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"support_url":"`+defaultURL+`"`) {
			t.Errorf("a blank Support URL did not fall back to the default: %s", state)
		}
		page = signedOut(handler).get(t, "/login").Body.String()
		if !strings.Contains(page, `href="`+defaultURL+`"`) {
			t.Error("the default Support URL is not in the sign-in footer")
		}
	}

	// Unsafe schemes, credentials, spaces and oversized values are refused.
	server.mu.Lock()
	server.cfg.SupportURL = custom
	server.mu.Unlock()
	for _, bad := range []string{
		`{"support_url":"javascript:alert(1)"}`,
		`{"support_url":"data:text/html,hello"}`,
		`{"support_url":"ftp://example.com/support"}`,
		`{"support_url":"https://user:secret@example.com/support"}`,
		`{"support_url":"https://example.com/a b"}`,
		`{"support_url":"//example.com/support"}`,
		`{"support_url":"https://"}`,
		`{"support_url":"mailto:no-at-sign"}`,
		`{"support_url":"` + strings.Repeat("x", 301) + `"}`,
	} {
		if recorder := boss.post(t, "/api/settings", bad); recorder.Code != http.StatusBadRequest {
			t.Errorf("an unsafe Support URL was accepted: %s gave %d %s", bad, recorder.Code, recorder.Body)
		}
	}
	if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"support_url":"`+custom+`"`) {
		t.Errorf("a refused Support URL changed the saved value: %s", state)
	}

	sara := savedUser(t, handler, "sara", "sales")
	if recorder := sara.post(t, "/api/settings", `{"support_url":"https://support.example.com/help"}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("a standard user changing the Support URL: %d %s", recorder.Code, recorder.Body)
	}
}

// One query cannot make a file bigger than the administrator allows.
func TestRowLimitRefusesABigRun(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)

	server.cfg.MaxRows = 1
	recorder := boss.post(t, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_ROWS"}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("a run over the row limit: %d %s", recorder.Code, recorder.Body)
	}
	if !strings.Contains(recorder.Body.String(), "limit") {
		t.Errorf("the answer does not speak of the limit: %s", recorder.Body)
	}
	if runs, err := server.runs.list(); err != nil || len(runs) != 0 {
		t.Errorf("a refused run was saved: %v, %d entries", err, len(runs))
	}

	server.cfg.MaxRows = 2
	if recorder := boss.post(t, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_ROWS"}`); recorder.Code != http.StatusOK {
		t.Fatalf("a run at the limit: %d %s", recorder.Code, recorder.Body)
	}
}

// The history holds the number of runs the administrator chose.
func TestHistoryRunLimitIsASetting(t *testing.T) {
	server, _ := newTestServer(t, "")
	server.runs.setKeep(2)

	for i := 0; i < 4; i++ {
		record := runRecord{
			ID:        fmt.Sprintf("20260104-%06d-abcd", i),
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
	if len(runs) != 2 || runs[0].ID != "20260104-000003-abcd" {
		t.Fatalf("history = %d entries, newest %s", len(runs), runs[0].ID)
	}
	if _, err := os.Stat(server.runs.csvPath("20260104-000000-abcd")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the CSV of a run over the count is still on disk")
	}
}

// A computer that keeps guessing is made to wait, and 0 turns that rule off.
func TestSignInAttemptsAreLimited(t *testing.T) {
	server, handler := newTestServer(t, "")
	server.cfg.SigninAttempts = 2

	bad := `{"username":"admin","password":"wrong-password"}`
	for i := 0; i < 2; i++ {
		if code := signedOut(handler).post(t, "/api/login", bad).Code; code != http.StatusUnauthorized {
			t.Fatalf("try %d: %d, want 401", i+1, code)
		}
	}
	if code := signedOut(handler).post(t, "/api/login", bad).Code; code != http.StatusTooManyRequests {
		t.Fatalf("a third try: %d, want 429", code)
	}
	// Even the right password waits, so guessing gains nothing.
	right := `{"username":"admin","password":"` + testPassword + `"}`
	if code := signedOut(handler).post(t, "/api/login", right).Code; code != http.StatusTooManyRequests {
		t.Fatalf("the right password during the wait: %d, want 429", code)
	}
	server.cfg.SigninAttempts = 0
	if code := signedOut(handler).post(t, "/api/login", right).Code; code != http.StatusOK {
		t.Fatalf("with the rule off: %d, want 200", code)
	}
}

// Too many wrong passwords lock the account itself, and an administrator opens
// it again; a new password from an administrator opens it too.
func TestLockedAccountIsUnlockedByTheAdministrator(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	sara := savedUser(t, handler, "sara", "sales")
	server.cfg.SigninAttempts = 3

	// The tries are counted against the account, whatever computer they came
	// from, so they are added here directly.
	for i := 0; i < 3; i++ {
		server.attempts.userFailed("sara")
	}
	right := fmt.Sprintf(`{"username":"sara","password":%q}`, "sara-chosen-pass")
	if code := signedOut(handler).post(t, "/api/login", right).Code; code != http.StatusLocked {
		t.Fatalf("a locked account: %d, want 423", code)
	}
	state := boss.get(t, "/api/state").Body.String()
	if !strings.Contains(state, `"locked":true`) {
		t.Errorf("the account list does not say the account is locked: %s", state)
	}
	if !strings.Contains(state, `"locked_until":"`) {
		t.Errorf("the account list does not give the release time: %s", state)
	}

	if recorder := sara.post(t, "/api/user/unlock", `{"username":"sara"}`); recorder.Code != http.StatusForbidden {
		t.Errorf("a standard user unlocking an account: %d", recorder.Code)
	}
	if recorder := boss.post(t, "/api/user/unlock", `{"username":"sara"}`); recorder.Code != http.StatusOK {
		t.Fatalf("unlocking: %d %s", recorder.Code, recorder.Body)
	}
	if code := signedOut(handler).post(t, "/api/login", right).Code; code != http.StatusOK {
		t.Fatalf("signing in after the unlock: %d, want 200", code)
	}
	if !strings.Contains(boss.get(t, "/api/audit").Body.String(), "account unlocked") {
		t.Error("the unlock is not in the activity log")
	}
}

// The activity log says who signed in and who changed what. It is the
// administrator's to read, and it never holds a password.
func TestActivityLog(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	sara := savedUser(t, handler, "sara", "sales")

	log := boss.get(t, "/api/audit").Body.String()
	for _, want := range []string{"signed in", "account added", "sara"} {
		if !strings.Contains(log, want) {
			t.Errorf("the activity log does not hold %q: %s", want, log)
		}
	}
	if strings.Contains(log, testPassword) || strings.Contains(log, "sara-temp-pass") {
		t.Error("the activity log holds a password")
	}
	if recorder := sara.get(t, "/api/audit"); recorder.Code != http.StatusForbidden {
		t.Errorf("a standard user reading the log: %d", recorder.Code)
	}
	if recorder := sara.post(t, "/api/audit/clear", `{}`); recorder.Code != http.StatusForbidden {
		t.Errorf("a standard user clearing the log: %d", recorder.Code)
	}

	if recorder := boss.post(t, "/api/audit/clear", `{}`); recorder.Code != http.StatusOK {
		t.Fatalf("clearing: %d %s", recorder.Code, recorder.Body)
	}
	after := boss.get(t, "/api/audit").Body.String()
	if strings.Contains(after, "account added") {
		t.Errorf("an entry survived the clear: %s", after)
	}
	if !strings.Contains(after, "activity log cleared") {
		t.Errorf("the clear is not in the log: %s", after)
	}
}

// The CSV download holds the same lines as the page, newest first, and only an
// administrator may take it.
func TestActivityLogCSVExport(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	sara := savedUser(t, handler, "sara", "sales")

	recorder := boss.get(t, "/api/audit.csv")
	if recorder.Code != http.StatusOK {
		t.Fatalf("the CSV download: %d %s", recorder.Code, recorder.Body)
	}
	if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/csv") {
		t.Errorf("CSV content type = %q", got)
	}
	if got := recorder.Header().Get("Content-Disposition"); !strings.Contains(got, `filename="activity-`) || !strings.Contains(got, ".csv\"") {
		t.Errorf("CSV file name = %q", got)
	}
	rows, err := csv.NewReader(strings.NewReader(recorder.Body.String())).ReadAll()
	if err != nil {
		t.Fatalf("reading the CSV: %v", err)
	}
	if len(rows) < 3 {
		t.Fatalf("the CSV has too few lines: %q", recorder.Body.String())
	}
	if len(rows[0]) < 4 || strings.Join(rows[0][:4], ",") != "When,Who,What,Detail" {
		t.Errorf("CSV head = %v", rows[0])
	}
	for _, row := range rows[1:] {
		if len(row) != len(rows[0]) || len(row) < 8 || row[4] == "" || row[7] == "" {
			t.Fatalf("a CSV line lacks chain columns: %v", row)
		}
	}
	joined := recorder.Body.String()
	for _, want := range []string{"sara", "account added", "signed in"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the CSV does not hold %q: %s", want, joined)
		}
	}
	if strings.Contains(joined, testPassword) || strings.Contains(joined, "sara-temp-pass") {
		t.Error("the CSV holds a password")
	}
	// An empty log still gives a valid file with only the head line.
	if recorder := boss.post(t, "/api/audit/clear", `{}`); recorder.Code != http.StatusOK {
		t.Fatalf("clearing: %d %s", recorder.Code, recorder.Body)
	}
	after := boss.get(t, "/api/audit.csv").Body.String()
	if !strings.Contains(after, "When,Who,What,Detail") || !strings.Contains(after, "activity log cleared") {
		t.Errorf("the CSV after a clear = %q", after)
	}
	if recorder := sara.get(t, "/api/audit.csv"); recorder.Code != http.StatusForbidden {
		t.Errorf("a standard user taking the CSV: %d", recorder.Code)
	}
}

// The users CSV holds the accounts as the Users page shows them, and never a
// password or its hash. Only an administrator may take it.
func TestUsersCSVExport(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	sara := savedUser(t, handler, "sara", "sales")

	recorder := boss.get(t, "/api/users.csv")
	if recorder.Code != http.StatusOK {
		t.Fatalf("the CSV download: %d %s", recorder.Code, recorder.Body)
	}
	if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/csv") {
		t.Errorf("CSV content type = %q", got)
	}
	if got := recorder.Header().Get("Content-Disposition"); !strings.Contains(got, `filename="users-`) || !strings.Contains(got, ".csv\"") {
		t.Errorf("CSV file name = %q", got)
	}
	rows, err := csv.NewReader(strings.NewReader(recorder.Body.String())).ReadAll()
	if err != nil {
		t.Fatalf("reading the CSV: %v", err)
	}
	if len(rows) < 3 {
		t.Fatalf("the CSV has too few lines: %q", recorder.Body.String())
	}
	wantHead := []string{"User", "Type", "Group", "Created", "Password", "Active", "Locked", "Locked until"}
	if strings.Join(rows[0], ",") != strings.Join(wantHead, ",") {
		t.Errorf("CSV head = %v", rows[0])
	}
	joined := recorder.Body.String()
	for _, want := range []string{"sara", "sales", "admin"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the CSV does not hold %q: %s", want, joined)
		}
	}
	for _, secret := range []string{testPassword, "sara-temp-pass", "sara-chosen-pass", "pbkdf2"} {
		if strings.Contains(joined, secret) {
			t.Errorf("the CSV holds a password: %s", joined)
		}
	}
	if recorder := sara.get(t, "/api/users.csv"); recorder.Code != http.StatusForbidden {
		t.Errorf("a standard user taking the CSV: %d", recorder.Code)
	}
}

// A backup is a dated copy of the config beside it.
func TestBackupCopiesTheConfig(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	sara := savedUser(t, handler, "sara", "sales")

	if recorder := sara.post(t, "/api/backup", `{}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("a standard user making a backup: %d", recorder.Code)
	}
	recorder := boss.post(t, "/api/backup", `{}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("the backup: %d %s", recorder.Code, recorder.Body)
	}
	var answer struct {
		Path string `json:"path"`
		At   string `json:"at"`
	}
	if err := jsonUnmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Path == "" {
		t.Fatal("the answer does not say where the copy is")
	}

	// The card shows the date of the newest backup. The backup answer carries
	// the time, and the page state carries the same time for the administrator.
	if answer.At == "" {
		t.Fatal("the answer does not say when the copy was made")
	}
	state := boss.get(t, "/api/state")
	if !strings.Contains(state.Body.String(), `"last_backup":"`+answer.At+`"`) {
		t.Fatalf("the state does not carry the last backup time: %s", state.Body)
	}
	data, err := os.ReadFile(answer.Path)
	if err != nil {
		t.Fatalf("the copy is not where it says: %v", err)
	}
	if !strings.Contains(string(data), "sara") {
		t.Error("the copy does not hold the config")
	}
}

// A backup carries the key beside it, so the backups folder opens its own
// passwords on another server.
func TestBackupCarriesTheKey(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	dir := os.Getenv("MONGOSCOOP_HOME")

	// A data source with a password makes the key exist beside the config.
	saveConnectionFor(t, boss, "Sales", "public")

	recorder := boss.post(t, "/api/backup", `{}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("the backup: %d %s", recorder.Code, recorder.Body)
	}
	var answer struct {
		Path string `json:"path"`
		Key  string `json:"key"`
	}
	if err := jsonUnmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Key == "" {
		t.Fatal("the answer does not say where the key copy is")
	}

	live, err := os.ReadFile(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatalf("no key beside the config: %v", err)
	}
	copied, err := os.ReadFile(answer.Key)
	if err != nil {
		t.Fatalf("the key copy is not where it says: %v", err)
	}
	if string(live) != string(copied) {
		t.Error("the key copy is not the live key")
	}

	// The folder alone opens: move the copy and the key to another place, as
	// another server would receive them, and read the password there.
	other := t.TempDir()
	for _, source := range []string{answer.Path, answer.Key} {
		data, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(other, filepath.Base(source)), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	moved, err := config.Load(filepath.Join(other, filepath.Base(answer.Path)))
	if err != nil {
		t.Fatalf("the backup does not open without the live config: %v", err)
	}
	sales, ok := moved.FindConnection("Sales")
	if !ok || sales.Password != "testpass" {
		t.Errorf("the password in the moved backup = %q, found = %v", sales.Password, ok)
	}
}

// A restore puts a saved copy back: the config returns to that moment,
// everyone is signed out, and the config that was live is kept as a new
// backup first. A bad name or a file that is not a config changes nothing,
// and a standard user cannot restore at all.
func TestRestoreBackup(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	sara := savedUser(t, handler, "sara", "sales")

	// The state lists the backups for the administrator, newest first.
	if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"backups":[]`) {
		t.Fatalf("the state with no backup does not list an empty list: %s", state)
	}

	// Make the backup that will be restored. It holds sara and no later.
	recorder := boss.post(t, "/api/backup", `{}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("the backup: %d %s", recorder.Code, recorder.Body)
	}
	var made struct {
		Path string `json:"path"`
		At   string `json:"at"`
	}
	if err := jsonUnmarshal(recorder.Body.Bytes(), &made); err != nil {
		t.Fatal(err)
	}
	backupName := filepath.Base(made.Path)
	state := boss.get(t, "/api/state").Body.String()
	if !strings.Contains(state, `"name":"`+backupName+`"`) {
		t.Fatalf("the state does not list the backup: %s", state)
	}

	// Change the live config after the backup: a new account appears.
	if recorder := boss.post(t, "/api/user", `{"username":"later","password":"later-temp-pass","role":"user","groups":["public"]}`); recorder.Code != http.StatusOK {
		t.Fatalf("make the later account: %d %s", recorder.Code, recorder.Body)
	}

	// A standard user cannot restore, and bad names change nothing.
	if recorder := sara.post(t, "/api/backup/restore", `{"name":`+`"`+backupName+`"}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("a standard user restoring: %d %s", recorder.Code, recorder.Body)
	}
	for _, bad := range []string{
		``, `../config.json`, `config-20260101-000000.json`, `config-not-a-date.json`, `config.json`,
	} {
		body := fmt.Sprintf(`{"name":%q}`, bad)
		if recorder := boss.post(t, "/api/backup/restore", body); recorder.Code != http.StatusBadRequest && recorder.Code != http.StatusNotFound {
			t.Errorf("restore of %q: %d %s, want a refusal", bad, recorder.Code, recorder.Body)
		}
	}
	// A file with a backup name that is not a config is refused whole.
	dir := os.Getenv("MONGOSCOOP_HOME")
	badPath := filepath.Join(dir, "backups", "config-20260101-000000.json")
	if err := os.WriteFile(badPath, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if recorder := boss.post(t, "/api/backup/restore", `{"name":"config-20260101-000000.json"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("restoring a file that is not a config: %d %s", recorder.Code, recorder.Body)
	}
	if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"username":"later"`) {
		t.Fatalf("the refused restores changed the live config: %s", state)
	}

	// The good restore. The current config is kept first, every session
	// ends, and the page state after no longer holds the later account.
	// The bad-name file above counts as a backup file too, so the count
	// starts from what is there now.
	before := len(listBackups())
	recorder = boss.post(t, "/api/backup/restore", `{"name":"`+backupName+`"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("the restore: %d %s", recorder.Code, recorder.Body)
	}
	var restored struct {
		OK   bool   `json:"ok"`
		Name string `json:"name"`
		Kept string `json:"kept"`
	}
	if err := jsonUnmarshal(recorder.Body.Bytes(), &restored); err != nil {
		t.Fatal(err)
	}
	if !restored.OK || restored.Name != backupName || restored.Kept == "" {
		t.Fatalf("the restore answer: %s", recorder.Body)
	}
	if keptData, err := os.ReadFile(filepath.Join(dir, "backups", restored.Kept)); err != nil || !strings.Contains(string(keptData), "later") {
		t.Errorf("the config before the restore was not kept: %v", err)
	}
	if got := len(listBackups()); got != before+1 {
		t.Errorf("backups after the restore = %d, want %d", got, before+1)
	}
	if recorder := boss.get(t, "/api/state"); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("the old session after the restore: %d %s, want signed out", recorder.Code, recorder.Body)
	}
	// The restored config holds sara, not later, and the file on disk agrees.
	boss2 := login(t, handler, DefaultUsername, testPassword)
	state = boss2.get(t, "/api/state").Body.String()
	if strings.Contains(state, `"username":"later"`) {
		t.Errorf("the restored config still holds the later account: %s", state)
	}
	if !strings.Contains(state, `"username":"sara"`) {
		t.Errorf("the restored config lost sara: %s", state)
	}
	live, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(live), `"username": "later"`) || strings.Contains(string(live), "later-temp-pass") {
		t.Error("the live config file still holds the later account")
	}
	_ = server
}

// The open channel tells a replaced browser at once, and the channel itself does
// not keep a session alive.
func TestLiveChannelTellsAReplacedBrowser(t *testing.T) {
	server, handler := newTestServer(t, "")
	old := sessionWatchEvery
	sessionWatchEvery = 100 * time.Millisecond
	defer func() { sessionWatchEvery = old }()

	if recorder := signedOut(handler).get(t, "/api/session/watch"); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("the channel without a signed-in browser: %d", recorder.Code)
	}

	first := login(t, handler, DefaultUsername, testPassword)
	token := first.cookie.Value

	// Watching is not use: the idle clock does not move.
	server.sessionMu.Lock()
	before := server.sessions[token].expires
	server.sessionMu.Unlock()
	if !server.sessionAlive(token) {
		t.Fatal("a fresh session is not alive")
	}
	server.sessionMu.Lock()
	after := server.sessions[token].expires
	server.sessionMu.Unlock()
	if !after.Equal(before) {
		t.Error("watching the session made it last longer")
	}

	site := httptest.NewServer(handler)
	defer site.Close()
	request, err := http.NewRequest(http.MethodGet, site.URL+"/api/session/watch", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.AddCookie(first.cookie)
	answer, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer answer.Body.Close()
	if answer.StatusCode != http.StatusOK {
		t.Fatalf("the channel: %d", answer.StatusCode)
	}
	if kind := answer.Header.Get("Content-Type"); !strings.HasPrefix(kind, "text/event-stream") {
		t.Fatalf("content type = %q", kind)
	}

	// A second sign-in takes the account over, and the open channel says so.
	login(t, handler, DefaultUsername, testPassword)

	lines := make(chan string, 8)
	go func() {
		defer close(lines)
		reader := bufio.NewReader(answer.Body)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			lines <- line
		}
	}()
	deadline := time.After(15 * time.Second)
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("the channel closed without saying the session ended")
			}
			if strings.HasPrefix(line, "event: ended") {
				return
			}
		case <-deadline:
			t.Fatal("the channel did not report the end of the session")
		}
	}
}

// A run can take longer than the idle time. The browser waits for the answer, so
// the run itself holds the session open, and the answer leaves a fresh session
// behind instead of a sign-in page.
func TestASlowQueryKeepsTheBrowserSignedIn(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := login(t, handler, DefaultUsername, testPassword)
	token := boss.cookie.Value

	// The idle clock runs out while the query is still running.
	server.beginUse(token)
	server.sessionMu.Lock()
	live := server.sessions[token]
	live.expires = time.Now().Add(-time.Minute)
	server.sessions[token] = live
	server.sessionMu.Unlock()

	if !server.sessionAlive(token) {
		t.Fatal("a query still running was treated as an idle browser")
	}

	server.endUse(token)
	if !server.sessionAlive(token) {
		t.Fatal("the session ended when the query finished")
	}
	server.sessionMu.Lock()
	fresh := server.sessions[token].expires
	server.sessionMu.Unlock()
	if !fresh.After(time.Now()) {
		t.Error("the finished query did not make the session fresh again")
	}

	// The page behind the answer still works.
	if recorder := boss.get(t, "/api/state"); recorder.Code != http.StatusOK {
		t.Fatalf("the state after a slow query: %d %s", recorder.Code, recorder.Body)
	}
}

// Every request the page makes counts as use, and none stays counted after it
// comes back.
func TestARequestLeavesTheSessionFresh(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := login(t, handler, DefaultUsername, testPassword)
	token := boss.cookie.Value

	server.sessionMu.Lock()
	live := server.sessions[token]
	live.expires = time.Now().Add(time.Minute)
	server.sessions[token] = live
	server.sessionMu.Unlock()

	if recorder := boss.get(t, "/api/state"); recorder.Code != http.StatusOK {
		t.Fatalf("the state: %d %s", recorder.Code, recorder.Body)
	}
	server.sessionMu.Lock()
	live = server.sessions[token]
	server.sessionMu.Unlock()
	if live.busy != 0 {
		t.Errorf("a request is still counted after it came back: %d", live.busy)
	}
	if !live.expires.After(time.Now().Add(time.Minute)) {
		t.Errorf("the request did not put the idle clock back to the start: %v", live.expires)
	}
}

// The page says a person is here with a click, a key or a wheel, and that alone
// keeps the sign-in open while nothing else is sent.
func TestTheTouchFromThePageKeepsTheSession(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := login(t, handler, DefaultUsername, testPassword)
	token := boss.cookie.Value

	server.sessionMu.Lock()
	live := server.sessions[token]
	live.expires = time.Now().Add(2 * time.Second)
	server.sessions[token] = live
	server.sessionMu.Unlock()

	if recorder := boss.post(t, "/api/session/touch", `{}`); recorder.Code != http.StatusOK {
		t.Fatalf("the touch: %d %s", recorder.Code, recorder.Body)
	}
	server.sessionMu.Lock()
	live = server.sessions[token]
	server.sessionMu.Unlock()
	if !live.expires.After(time.Now().Add(time.Minute)) {
		t.Errorf("the touch did not put the idle clock back to the start: %v", live.expires)
	}

	if recorder := signedOut(handler).post(t, "/api/session/touch", `{}`); recorder.Code != http.StatusUnauthorized {
		t.Errorf("a touch without a signed-in browser: %d", recorder.Code)
	}
}

// A browser drops a cookie at a fixed time, so every signed-in request hands it
// back with a fresh life. Without that, a person who kept clicking was sent to
// the sign-in page the idle time after signing in, even while the session was
// still in use.
func TestEveryRequestHandsTheCookieBack(t *testing.T) {
	_, handler := newTestServer(t, "")
	boss := login(t, handler, DefaultUsername, testPassword)
	token := boss.cookie.Value

	// Two requests, because the second one is the page still working.
	for _, path := range []string{"/api/state", "/api/runs"} {
		recorder := boss.get(t, path)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, recorder.Code, recorder.Body)
		}
		cookie := answeredCookie(t, recorder)
		if cookie.Value != token {
			t.Errorf("%s set the cookie to %q, want the same sign-in", path, cookie.Value)
		}
		if want := int((5 * time.Minute).Seconds()); cookie.MaxAge != want {
			t.Errorf("%s gave the cookie %d seconds, want the idle time of %d", path, cookie.MaxAge, want)
		}
		if !cookie.HttpOnly {
			t.Errorf("%s handed out a cookie a script can read", path)
		}
	}
}

// The cookie follows the idle setting as it is now, not the value it had at the
// sign-in.
func TestTheCookieFollowsTheIdleSetting(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := login(t, handler, DefaultUsername, testPassword)

	server.mu.Lock()
	server.cfg.IdleMinutes = 9
	server.mu.Unlock()

	cookie := answeredCookie(t, boss.get(t, "/api/state"))
	if want := int((9 * time.Minute).Seconds()); cookie.MaxAge != want {
		t.Errorf("the cookie lasts %d seconds, want the new idle time of %d", cookie.MaxAge, want)
	}
}

// answeredCookie is the sign-in cookie an answer hands the browser.
func answeredCookie(t *testing.T, recorder *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == sessionCookie {
			return cookie
		}
	}
	t.Fatal("the answer does not hand the sign-in cookie back")
	return nil
}

// A password must be long enough and mixed enough.
func TestPasswordComplexity(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)

	weak := []string{
		`{"username":"weak1","password":"onlyletters"}`,
		`{"username":"weak2","password":"1234567890"}`,
		`{"username":"weak3","password":"abc123"}`,
		`{"username":"weak4","password":"!!!!!!!"}`,
	}
	for _, body := range weak {
		if recorder := boss.post(t, "/api/user", body); recorder.Code != http.StatusBadRequest {
			t.Errorf("a weak password was accepted: %s gave %d %s", body, recorder.Code, recorder.Body)
		}
	}

	// Letters with a digit, and letters with a symbol, both pass.
	for i, password := range []string{"letters1pass", "letters!pass1", "Sales-2026-ok"} {
		body := fmt.Sprintf(`{"username":"good%d","password":%q}`, i, password)
		if recorder := boss.post(t, "/api/user", body); recorder.Code != http.StatusOK {
			t.Errorf("a good password was refused: %s gave %d %s", body, recorder.Code, recorder.Body)
		}
	}
}

func TestSettingsAreSavedByTheAdministrator(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)

	if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"idle_minutes":5`) || !strings.Contains(state, `"keep_days":30`) {
		t.Errorf("the defaults are not in the state: %s", state)
	}

	if recorder := boss.post(t, "/api/settings", `{"idle_minutes":15,"keep_days":7}`); recorder.Code != http.StatusOK {
		t.Fatalf("saving the settings: %d %s", recorder.Code, recorder.Body)
	}
	if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"idle_minutes":15`) || !strings.Contains(state, `"keep_days":7`) {
		t.Errorf("the settings did not stick: %s", state)
	}
	if got := server.idleTimeout(); got != 15*time.Minute {
		t.Errorf("idle timeout = %v, want 15m", got)
	}

	// 0 turns both rules off, and the idle timeout falls back to a long session.
	if recorder := boss.post(t, "/api/settings", `{"idle_minutes":0,"keep_days":0}`); recorder.Code != http.StatusOK {
		t.Fatalf("turning the settings off: %d %s", recorder.Code, recorder.Body)
	}
	if got := server.idleTimeout(); got != sessionLife {
		t.Errorf("idle timeout with 0 = %v, want the fallback %v", got, sessionLife)
	}

	// The bounds are checked.
	for _, body := range []string{`{"idle_minutes":-1}`, `{"idle_minutes":1441}`, `{"keep_days":-1}`, `{"keep_days":3651}`} {
		if recorder := boss.post(t, "/api/settings", body); recorder.Code != http.StatusBadRequest {
			t.Errorf("an out-of-range setting was accepted: %s gave %d", body, recorder.Code)
		}
	}

	// Only an administrator may change them.
	sara := savedUser(t, handler, "sara", "sales")
	if recorder := sara.post(t, "/api/settings", `{"idle_minutes":60,"keep_days":60}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("a standard user changing the settings: %d %s", recorder.Code, recorder.Body)
	}
}

// When an administrator deletes a run, it goes for its owner too.
func TestAdminDeleteRemovesTheRunForItsOwner(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	sara := savedUser(t, handler, "sara", "sales")
	runID := runScript(t, sara, saveConnectionFor(t, boss, "Sara source", "sales"), "sara export")

	if state := sara.get(t, "/api/state").Body.String(); !strings.Contains(state, runID) {
		t.Fatalf("sara does not see her own run: %s", state)
	}
	if recorder := boss.post(t, "/api/runs/delete", `{"mode":"one","id":"`+runID+`"}`); recorder.Code != http.StatusOK {
		t.Fatalf("the administrator deleting a user's run: %d %s", recorder.Code, recorder.Body)
	}
	if state := sara.get(t, "/api/state").Body.String(); strings.Contains(state, runID) {
		t.Errorf("the run is still in the user's history: %s", state)
	}
	if recorder := sara.get(t, "/api/runs/"+runID+"/csv"); recorder.Code != http.StatusNotFound {
		t.Errorf("the CSV of a deleted run is still served: %d", recorder.Code)
	}
}

func TestScriptsArePrivateUntilShared(t *testing.T) {
	handler := newServer(t, "")
	sara := savedUser(t, handler, "sara", "sales")
	sam := savedUser(t, handler, "sam", "sales")
	omar := savedUser(t, handler, "omar", "ops")

	recorder := sara.post(t, "/api/script", `{"name":"monthly","code":"// FAKE_ROWS"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("saving a script: %d %s", recorder.Code, recorder.Body)
	}
	var saved struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}

	// Private is the default: another account does not even see it.
	for _, other := range []*client{sam, omar} {
		if state := other.get(t, "/api/state").Body.String(); strings.Contains(state, saved.ID) {
			t.Errorf("a private script is visible to someone else: %s", state)
		}
	}
	if recorder := sam.post(t, "/api/script/delete", `{"id":"`+saved.ID+`"}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("deleting someone else's script: %d %s", recorder.Code, recorder.Body)
	}

	// Group: the sales people may use it, and only sara may change it.
	if recorder := sara.post(t, "/api/script/share", `{"id":"`+saved.ID+`","visibility":"group"}`); recorder.Code != http.StatusOK {
		t.Fatalf("sharing a script with the group: %d %s", recorder.Code, recorder.Body)
	}
	if state := sam.get(t, "/api/state").Body.String(); !strings.Contains(state, saved.ID) {
		t.Errorf("the group member does not see the script: %s", state)
	} else if !strings.Contains(state, `"editable":false`) {
		t.Errorf("a shared script is not read-only for its reader: %s", state)
	}
	if state := omar.get(t, "/api/state").Body.String(); strings.Contains(state, saved.ID) {
		t.Errorf("another group sees the script: %s", state)
	}
	if recorder := sam.post(t, "/api/script", `{"id":"`+saved.ID+`","name":"hijacked","code":"// FAKE_ROWS"}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("changing a script shared with the group: %d %s", recorder.Code, recorder.Body)
	}

	// A group that is not the owner's is refused, not guessed at.
	if recorder := sara.post(t, "/api/script/share", `{"id":"`+saved.ID+`","visibility":"group","group":"ops"}`); !strings.Contains(recorder.Body.String(), "not in the group") {
		t.Errorf("sharing with a group the owner is not in: %d %s", recorder.Code, recorder.Body)
	}

	// Public: anyone signed in, still read-only for them.
	if recorder := sara.post(t, "/api/script/share", `{"id":"`+saved.ID+`","visibility":"public"}`); recorder.Code != http.StatusOK {
		t.Fatalf("sharing a script publicly: %d %s", recorder.Code, recorder.Body)
	}
	if state := omar.get(t, "/api/state").Body.String(); !strings.Contains(state, saved.ID) {
		t.Errorf("a public script is not visible: %s", state)
	}

	// Back to private, and it is gone from the others again.
	if recorder := sara.post(t, "/api/script/share", `{"id":"`+saved.ID+`","visibility":"private"}`); recorder.Code != http.StatusOK {
		t.Fatalf("making a script private again: %d %s", recorder.Code, recorder.Body)
	}
	if state := sam.get(t, "/api/state").Body.String(); strings.Contains(state, saved.ID) {
		t.Errorf("a private script stayed shared: %s", state)
	}
}

func TestAdminSeesEveryAccountsHistory(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	bossRun := runScript(t, boss, saveConnection(t, handler), "boss export")

	sara := savedUser(t, handler, "sara", "sales")
	saraRun := runScript(t, sara, saveConnectionFor(t, boss, "Sara reporting", "sales"), "sara export")

	state := boss.get(t, "/api/state").Body.String()
	for _, id := range []string{bossRun, saraRun} {
		if !strings.Contains(state, id) {
			t.Errorf("the administrator cannot see %s: %s", id, state)
		}
	}
	if !strings.Contains(state, `"owner":"sara"`) {
		t.Errorf("the history does not say who ran what: %s", state)
	}
	if !strings.Contains(state, `"username":"sara"`) {
		t.Errorf("the account list is missing: %s", state)
	}
	if recorder := boss.get(t, "/api/runs/"+saraRun+"/csv"); recorder.Code != http.StatusOK {
		t.Fatalf("the administrator downloading a user's CSV: %d", recorder.Code)
	}

	// The other way round, the history is only her own.
	if state := sara.get(t, "/api/state").Body.String(); strings.Contains(state, bossRun) {
		t.Errorf("sara sees the administrator's run: %s", state)
	}

	// Clearing the history clears your own runs, not the whole server's.
	if recorder := sara.post(t, "/api/runs/delete", `{"mode":"all"}`); recorder.Code != http.StatusOK {
		t.Fatalf("clearing her own history: %d %s", recorder.Code, recorder.Body)
	}
	state = boss.get(t, "/api/state").Body.String()
	if !strings.Contains(state, bossRun) {
		t.Error("a standard user's clear removed the administrator's run")
	}
	if strings.Contains(state, saraRun) {
		t.Error("a standard user's clear left her own run")
	}
}

func TestAccountManagementRules(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	sara := savedUser(t, handler, "sara", "sales")

	// A standard user cannot hand out accounts or groups.
	if recorder := sara.post(t, "/api/user", `{"username":"eve","password":"eve-temp-pass","role":"admin"}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("a standard user creating an administrator: %d %s", recorder.Code, recorder.Body)
	}
	if recorder := sara.post(t, "/api/user/delete", `{"username":"admin"}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("a standard user deleting the administrator: %d", recorder.Code)
	}

	// The form checks the username and the first password.
	if recorder := boss.post(t, "/api/user", `{"username":"a","password":"long-enough-pw"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("a one-letter username: %d %s", recorder.Code, recorder.Body)
	}
	if recorder := boss.post(t, "/api/user", `{"username":"eve"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("an account without a password: %d %s", recorder.Code, recorder.Body)
	}
	if recorder := boss.post(t, "/api/user", `{"username":"eve","password":"short"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("a too short password: %d %s", recorder.Code, recorder.Body)
	}

	// A handed-out password is temporary: it is asked for again at sign-in and
	// the account can do nothing until it is replaced.
	if recorder := boss.post(t, "/api/user", `{"username":"eve","password":"eve-temp-pass","role":"user","groups":["sales"]}`); recorder.Code != http.StatusOK {
		t.Fatalf("creating eve: %d %s", recorder.Code, recorder.Body)
	}
	eve := login(t, handler, "eve", "eve-temp-pass")
	if !strings.Contains(eve.get(t, "/api/state").Body.String(), `"must_change_password":true`) {
		t.Error("a temporary password is not flagged")
	}
	if recorder := eve.post(t, "/api/run", `{"connection_id":"x","code":"// FAKE_ROWS"}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("using an account before changing its temporary password: %d", recorder.Code)
	}
	change := `{"new_password":"eve-chosen-pass","confirm_password":"eve-chosen-pass"}`
	if recorder := eve.post(t, "/api/password", change); recorder.Code != http.StatusOK {
		t.Fatalf("replacing the temporary password: %d %s", recorder.Code, recorder.Body)
	}

	// Groups are the administrator's to set, and the state lists them. The
	// administrator itself sits in the public group nobody typed.
	if !strings.Contains(boss.get(t, "/api/state").Body.String(), `"groups":["public","sales"]`) {
		t.Errorf("the group list is missing: %s", boss.get(t, "/api/state").Body)
	}

	// The last administrator cannot demote or delete themselves.
	if recorder := boss.post(t, "/api/user", `{"username":"admin","original":"admin","role":"user"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("demoting the last administrator: %d %s", recorder.Code, recorder.Body)
	}
	if recorder := boss.post(t, "/api/user/delete", `{"username":"admin"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("deleting the signed-in account: %d %s", recorder.Code, recorder.Body)
	}

	// With a second administrator there are no more corners to fall into.
	if recorder := boss.post(t, "/api/user", `{"username":"root2","password":"root2-temp-pass","role":"admin"}`); recorder.Code != http.StatusOK {
		t.Fatalf("creating a second administrator: %d %s", recorder.Code, recorder.Body)
	}
	if recorder := boss.post(t, "/api/user/delete", `{"username":"root2"}`); recorder.Code != http.StatusOK {
		t.Fatalf("deleting the second administrator: %d %s", recorder.Code, recorder.Body)
	}
	if recorder := boss.post(t, "/api/user/delete", `{"username":"sara"}`); recorder.Code != http.StatusOK {
		t.Fatalf("deleting sara: %d %s", recorder.Code, recorder.Body)
	}

	// Her session stops working as soon as the account is gone.
	if recorder := sara.get(t, "/api/state"); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("a deleted account's session: %d", recorder.Code)
	}

	saved, err := config.Load(filepath.Join(os.Getenv("MONGOSCOOP_HOME"), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := saved.FindUser("sara"); ok {
		t.Error("the deleted account is still in the config")
	}
}
