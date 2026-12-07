package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Roaphy/mongoscoop/internal/config"
)

// saveConnectionFor saves a connection the administrator gave to one person.
func saveConnectionFor(t *testing.T, c *client, name, owner string) string {
	t.Helper()
	body := fmt.Sprintf(
		`{"name":%q,"host":"localhost","port":"27018","database":"sales","auth_database":"admin","username":"testuser","password":"testpass","owner":%q}`,
		name, owner)
	recorder := c.post(t, "/api/connection", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("save connection %q for %q: %d %s", name, owner, recorder.Code, recorder.Body)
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
	body := fmt.Sprintf(`{"username":%q,"password":%q,"role":"user","group":%q}`, username, temporary, group)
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

	// The administrator hands her one; now it is in her list and it runs.
	given := saveConnectionFor(t, boss, "Sara reporting", "sara")
	state = sara.get(t, "/api/state").Body.String()
	if !strings.Contains(state, given) {
		t.Fatalf("the connection given to sara is missing: %s", state)
	}
	if !strings.Contains(state, `"owner":"sara"`) {
		t.Errorf("the owner is not in the state: %s", state)
	}
	runID := runScript(t, sara, given, "sara export")
	if state := sara.get(t, "/api/state").Body.String(); !strings.Contains(state, runID) {
		t.Errorf("her own run is not in her history: %s", state)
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

	saraRun := runScript(t, sara, saveConnectionFor(t, boss, "Sara reporting", "sara"), "sara export")
	omarRun := runScript(t, omar, saveConnectionFor(t, boss, "Omar reporting", "omar"), "omar export")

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

	// A group share with no group on the account is refused, not made public.
	if recorder := boss.post(t, "/api/runs/share", `{"id":"`+adminRun+`","visibility":"group"}`); !strings.Contains(recorder.Body.String(), "no group") {
		t.Errorf("a group share without a group: %d %s", recorder.Code, recorder.Body)
	}
}

func TestAdminSeesEveryAccountsHistory(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	bossRun := runScript(t, boss, saveConnection(t, handler), "boss export")

	sara := savedUser(t, handler, "sara", "sales")
	saraRun := runScript(t, sara, saveConnectionFor(t, boss, "Sara reporting", "sara"), "sara export")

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
	if recorder := boss.post(t, "/api/user", `{"username":"eve","password":"eve-temp-pass","role":"user","group":"sales"}`); recorder.Code != http.StatusOK {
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

	// Groups are the administrator's to set, and the state lists them.
	if !strings.Contains(boss.get(t, "/api/state").Body.String(), `"groups":["sales"]`) {
		t.Errorf("the group list is missing: %s", boss.get(t, "/api/state").Body)
	}

	// The last administrator cannot demote or delete themselves.
	if recorder := boss.post(t, "/api/user", `{"username":"admin","role":"user"}`); recorder.Code != http.StatusBadRequest {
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
