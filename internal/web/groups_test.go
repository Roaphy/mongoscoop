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
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Roaphy/mongoscoop/internal/config"
)

// groupOf is the group list of an account, read from the server's own config.
func groupOf(t *testing.T, server *Server, username string) []string {
	t.Helper()
	server.mu.Lock()
	defer server.mu.Unlock()
	user, ok := server.cfg.FindUser(username)
	if !ok {
		t.Fatalf("no account %s", username)
	}
	return user.Groups
}

// sharedScript saves a script shared with one group and returns its id.
func sharedScript(t *testing.T, server *Server, owner, group string) string {
	t.Helper()
	server.mu.Lock()
	defer server.mu.Unlock()
	id := server.cfg.PutScript(config.Script{
		Name:       "monthly",
		Owner:      owner,
		Code:       "emit([]);",
		Visibility: config.ShareGroup,
		Group:      group,
	})
	if err := server.cfg.Save(); err != nil {
		t.Fatal(err)
	}
	return id
}

// sharedRun saves one finished run shared with a group.
func sharedRun(t *testing.T, server *Server, owner, group string) {
	t.Helper()
	record := runRecord{
		ID:         "20260105-000001-abcd",
		Label:      "monthly",
		Owner:      owner,
		Visibility: config.ShareGroup,
		Group:      group,
		StartedAt:  time.Now().UTC(),
		Rows:       1,
	}
	if err := server.runs.add(record, []byte("a\n1\n")); err != nil {
		t.Fatal(err)
	}
}

// A group renamed from the Groups page keeps its people, its data sources and
// its shares, under the new name.
func TestGroupRenameFollowsEverywhere(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	savedUser(t, handler, "sara", "sales")
	savedUser(t, handler, "omar", "sales")
	connID := saveConnectionFor(t, boss, "Sales data", "sales")
	scriptID := sharedScript(t, server, "sara", "sales")
	sharedRun(t, server, "sara", "sales")

	body := `{"name":"Sales Team","original":"sales","users":["sara","omar"]}`
	if recorder := boss.post(t, "/api/group", body); recorder.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", recorder.Code, recorder.Body)
	}

	for _, username := range []string{"sara", "omar"} {
		if groups := groupOf(t, server, username); len(groups) != 1 || groups[0] != "Sales Team" {
			t.Errorf("%s is in %v, want [Sales Team]", username, groups)
		}
	}
	server.mu.Lock()
	conn, found := server.cfg.FindConnection(connID)
	script, scriptFound := server.cfg.FindScript(scriptID)
	server.mu.Unlock()
	if !found || len(conn.Groups) != 1 || conn.Groups[0] != "Sales Team" {
		t.Errorf("the data source groups = %v, want [Sales Team]", conn.Groups)
	}
	if !scriptFound || script.Group != "Sales Team" {
		t.Errorf("the script group = %q, want Sales Team", script.Group)
	}
	runs, err := server.runs.list()
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Group != "Sales Team" || runs[0].Visibility != config.ShareGroup {
		t.Errorf("the run share = %+v, want the new group name", runs)
	}
	if log := boss.get(t, "/api/audit").Body.String(); !strings.Contains(log, "group renamed") {
		t.Errorf("the rename is not in the activity log: %s", log)
	}
}

// A rename that only changes the case is still a rename, not a second group
// that looks the same.
func TestGroupNameCaseChangeFollows(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	savedUser(t, handler, "sara", "sales")

	body := `{"name":"Sales","original":"sales","users":["sara"]}`
	if recorder := boss.post(t, "/api/group", body); recorder.Code != http.StatusOK {
		t.Fatalf("change the case: %d %s", recorder.Code, recorder.Body)
	}
	if groups := groupOf(t, server, "sara"); len(groups) != 1 || groups[0] != "Sales" {
		t.Errorf("sara is in %v, want [Sales]", groups)
	}
}

// A group that only a data source was given is on the page with no account in
// it, and deleting it takes the name off that data source.
func TestGroupOnADataSourceIsListedAndDeleted(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	connID := saveConnectionFor(t, boss, "Ops data", "ops-only")

	if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"ops-only"`) {
		t.Errorf("the group of a data source is not in the state: %s", state)
	}
	if recorder := boss.post(t, "/api/group/delete", `{"name":"ops-only"}`); recorder.Code != http.StatusOK {
		t.Fatalf("deleting: %d %s", recorder.Code, recorder.Body)
	}
	server.mu.Lock()
	conn, found := server.cfg.FindConnection(connID)
	server.mu.Unlock()
	if !found || len(conn.Groups) != 0 {
		t.Errorf("the data source still names the group: %v", conn.Groups)
	}
	if state := boss.get(t, "/api/state").Body.String(); strings.Contains(state, `"ops-only"`) {
		t.Errorf("the deleted group is still in the state: %s", state)
	}
}

// Deleting a group puts its accounts back in the default one.
func TestGroupDeleteMovesEveryoneToPublic(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	savedUser(t, handler, "sara", "sales")
	connID := saveConnectionFor(t, boss, "Sales data", "sales")
	scriptID := sharedScript(t, server, "sara", "sales")
	sharedRun(t, server, "sara", "sales")

	if recorder := boss.post(t, "/api/group/delete", `{"name":"sales"}`); recorder.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", recorder.Code, recorder.Body)
	}
	if groups := groupOf(t, server, "sara"); len(groups) != 1 || groups[0] != config.DefaultGroup {
		t.Errorf("sara is in %v, want [public]", groups)
	}
	server.mu.Lock()
	conn, found := server.cfg.FindConnection(connID)
	script, scriptFound := server.cfg.FindScript(scriptID)
	server.mu.Unlock()
	if !found || len(conn.Groups) != 0 {
		t.Errorf("the data source still names the group: %v", conn.Groups)
	}
	if !scriptFound || script.Visibility != config.SharePrivate || script.Group != "" {
		t.Errorf("the script is still shared: %v, %q", script.Visibility, script.Group)
	}
	runs, err := server.runs.list()
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Visibility != config.SharePrivate || runs[0].Group != "" {
		t.Errorf("the run is still shared: %+v", runs)
	}
	if log := boss.get(t, "/api/audit").Body.String(); !strings.Contains(log, "group deleted") {
		t.Errorf("the delete is not in the activity log: %s", log)
	}
}

// The Groups page changes who is in a group: the ones left out go back to the
// default group.
func TestGroupMembersAreEditedFromTheGroupsPage(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	savedUser(t, handler, "sara", "sales")
	savedUser(t, handler, "omar", "sales")

	body := `{"name":"sales","original":"sales","users":["omar"]}`
	if recorder := boss.post(t, "/api/group", body); recorder.Code != http.StatusOK {
		t.Fatalf("edit members: %d %s", recorder.Code, recorder.Body)
	}
	if groups := groupOf(t, server, "omar"); len(groups) != 1 || groups[0] != "sales" {
		t.Errorf("omar is in %v, want [sales]", groups)
	}
	if groups := groupOf(t, server, "sara"); len(groups) != 1 || groups[0] != config.DefaultGroup {
		t.Errorf("sara is in %v, want [public]", groups)
	}
	if log := boss.get(t, "/api/audit").Body.String(); !strings.Contains(log, "group members changed") {
		t.Errorf("the change is not in the activity log: %s", log)
	}
}

// A new group is added from the Groups page, and a second name that looks the
// same is refused.
func TestNewGroupIsAddedFromTheGroupsPage(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	savedUser(t, handler, "sara", "sales")

	if recorder := boss.post(t, "/api/group", `{"name":"ops","users":["sara"]}`); recorder.Code != http.StatusOK {
		t.Fatalf("add: %d %s", recorder.Code, recorder.Body)
	}
	if groups := groupOf(t, server, "sara"); strings.Join(groups, ",") != "ops,sales" {
		t.Errorf("sara is in %v, want ops and sales", groups)
	}
	if recorder := boss.post(t, "/api/group", `{"name":"OPS","users":["sara"]}`); recorder.Code != http.StatusBadRequest {
		t.Errorf("a second group with the same name: %d", recorder.Code)
	}
	state := boss.get(t, "/api/state").Body.String()
	if !strings.Contains(state, `"ops"`) {
		t.Errorf("the new group is not in the state: %s", state)
	}
	if log := boss.get(t, "/api/audit").Body.String(); !strings.Contains(log, "group added") {
		t.Errorf("the new group is not in the activity log: %s", log)
	}
}

// A group name is checked, public stays, and a standard user cannot touch any
// of it.
func TestGroupRules(t *testing.T) {
	_, handler := newTestServer(t, "")
	boss := admin(t, handler)
	sara := savedUser(t, handler, "sara", "sales")

	for _, bad := range []string{
		`{"name":"","users":["sara"]}`,
		`{"name":"   ","users":["sara"]}`,
		`{"name":"a,b","users":["sara"]}`,
		`{"name":"` + strings.Repeat("x", 41) + `","users":["sara"]}`,
		`{"name":"sales","original":"sales","users":[]}`,
	} {
		if recorder := boss.post(t, "/api/group", bad); recorder.Code != http.StatusBadRequest {
			t.Errorf("%s was accepted: %d", bad, recorder.Code)
		}
	}
	if recorder := boss.post(t, "/api/group", `{"name":"gone","original":"gone","users":["sara"]}`); recorder.Code != http.StatusNotFound {
		t.Errorf("editing a group that is not there: %d", recorder.Code)
	}
	if recorder := boss.post(t, "/api/group/delete", `{"name":"public"}`); recorder.Code != http.StatusBadRequest {
		t.Errorf("deleting public: %d", recorder.Code)
	}
	if recorder := boss.post(t, "/api/group/delete", `{"name":"nope"}`); recorder.Code != http.StatusNotFound {
		t.Errorf("deleting a group that is not there: %d", recorder.Code)
	}
	if recorder := sara.post(t, "/api/group", `{"name":"mine","users":["sara"]}`); recorder.Code != http.StatusForbidden {
		t.Errorf("a standard user adding a group: %d", recorder.Code)
	}
	if recorder := sara.post(t, "/api/group/delete", `{"name":"sales"}`); recorder.Code != http.StatusForbidden {
		t.Errorf("a standard user deleting a group: %d", recorder.Code)
	}
}
