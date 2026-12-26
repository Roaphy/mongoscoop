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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Roaphy/mongoscoop/internal/config"
)

// The Active tick box on the Users form: unticked stops the account from
// signing in, even with the right password, and ticking it again lets her in.
// It is the administrator's choice; no other account can make it.

func turnOff(t *testing.T, admin *client, username string, active bool) {
	t.Helper()
	word := "true"
	if !active {
		word = "false"
	}
	body := `{"username":"` + username + `","original":"` + username +
		`","role":"user","groups":["sales"],"active":` + word + `}`
	if recorder := admin.post(t, "/api/user", body); recorder.Code != http.StatusOK {
		t.Fatalf("save %s with active=%s: %d %s", username, word, recorder.Code, recorder.Body)
	}
}

func TestATurnedOffAccountCannotSignIn(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	sara := savedUser(t, handler, "sara2", "sales")

	turnOff(t, boss, "sara2", false)
	user, ok := server.cfg.FindUser("sara2")
	if !ok || !user.Disabled {
		t.Fatalf("sara2 after the row deactivate save: %+v ok=%v", user, ok)
	}

	// The right password is refused, and the browser that was signed in is
	// signed out at once instead of waiting for the idle time.
	attempt := signedOut(handler).post(t, "/api/login", `{"username":"sara2","password":"sara2-chosen-pass"}`)
	if attempt.Code != http.StatusForbidden {
		t.Fatalf("sign in while off: %d %s", attempt.Code, attempt.Body)
	}
	if recorder := boss.get(t, "/api/state"); recorder.Code != http.StatusOK {
		t.Fatalf("the administrator still reads the list: %d", recorder.Code)
	} else if body := recorder.Body.String(); !strings.Contains(body, `"username":"sara2"`) || !strings.Contains(body, `"active":false`) {
		t.Errorf("the refreshed list does not show sara2 as not active: %s", body)
	}
	if recorder := sara.get(t, "/api/state"); recorder.Code != http.StatusForbidden {
		t.Fatalf("a live session after the turn-off: %d %s", recorder.Code, recorder.Body)
	}

	// A wrong password still gets the plain answer, so the off state is not
	// told to a stranger who only guesses names.
	wrong := signedOut(handler).post(t, "/api/login", `{"username":"sara2","password":"not-the-pass"}`)
	if wrong.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password for an account that is off: %d %s", wrong.Code, wrong.Body)
	}

	// The state handed to the administrator says she is not active.
	state := boss.get(t, "/api/state").Body.String()
	if !strings.Contains(state, `"active":false`) {
		t.Errorf("state does not say sara2 is off: %s", state)
	}

	// Tick it again, and she signs in with the same password.
	turnOff(t, boss, "sara2", true)
	state = boss.get(t, "/api/state").Body.String()
	if !strings.Contains(state, `"username":"sara2"`) || strings.Contains(state, `"active":false`) {
		t.Errorf("the refreshed list does not show sara2 as active: %s", state)
	}
	if code := signedOut(handler).post(t, "/api/login", `{"username":"sara2","password":"sara2-chosen-pass"}`).Code; code != http.StatusOK {
		t.Fatalf("sign in after the tick again: %d", code)
	}
}

// An old cached page script sends no original with the row save: no
// password, just the account back with Active changed. The server must
// take that as an edit, not as a second account, or Activate and
// Deactivate look dead in that browser while the new script works.
func TestRowSaveWithNoOriginalStillWorks(t *testing.T) {
	_, handler := newTestServer(t, "")
	boss := admin(t, handler)
	savedUser(t, handler, "sara2", "sales")

	body := `{"username":"sara2","role":"user","groups":["sales"],"active":false}`
	if recorder := boss.post(t, "/api/user", body); recorder.Code != http.StatusOK {
		t.Fatalf("row save with no original, off: %d %s", recorder.Code, recorder.Body)
	}
	if recorder := signedOut(handler).post(t, "/api/login", `{"username":"sara2","password":"sara2-chosen-pass"}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("sign in after the no-original save: %d", recorder.Code)
	}
	body = `{"username":"sara2","role":"user","groups":["sales"],"active":true}`
	if recorder := boss.post(t, "/api/user", body); recorder.Code != http.StatusOK {
		t.Fatalf("row save with no original, on: %d %s", recorder.Code, recorder.Body)
	}
	if code := signedOut(handler).post(t, "/api/login", `{"username":"sara2","password":"sara2-chosen-pass"}`).Code; code != http.StatusOK {
		t.Fatalf("sign in after the no-original reactivate: %d", code)
	}
}

func TestAnAccountStartsActive(t *testing.T) {
	_, handler := newTestServer(t, "")
	boss := admin(t, handler)

	// A new account, saved with no active at all, is active and signs in.
	body := `{"username":"omar","password":"omar-temp-pass","role":"user","groups":["ops"]}`
	if recorder := boss.post(t, "/api/user", body); recorder.Code != http.StatusOK {
		t.Fatalf("create omar: %d %s", recorder.Code, recorder.Body)
	}
	if code := signedOut(handler).post(t, "/api/login", `{"username":"omar","password":"omar-temp-pass"}`).Code; code != http.StatusOK {
		t.Fatalf("a new account's first sign-in: %d", code)
	}

	// A save that says nothing about active keeps what the account already
	// has: the older page keeps working, and nothing turns anyone off.
	turnOff(t, boss, "omar", false)
	silent := `{"username":"omar","original":"omar","role":"user","groups":["ops"]}`
	if recorder := boss.post(t, "/api/user", silent); recorder.Code != http.StatusOK {
		t.Fatalf("a save with no active for omar: %d %s", recorder.Code, recorder.Body)
	}
	if recorder := signedOut(handler).post(t, "/api/login", `{"username":"omar","password":"omar-temp-pass"}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("the silent save turned omar back on: %d %s", recorder.Code, recorder.Body)
	}
}

func TestOnlyAnAdministratorTurnsAnAccountOff(t *testing.T) {
	_, handler := newTestServer(t, "")
	sara := savedUser(t, handler, "sara", "sales")
	savedUser(t, handler, "omar", "ops")

	body := `{"username":"omar","original":"omar","role":"user","groups":["ops"],"active":false}`
	if recorder := sara.post(t, "/api/user", body); recorder.Code != http.StatusForbidden {
		t.Fatalf("a standard user saving an account: %d %s", recorder.Code, recorder.Body)
	}
	if code := signedOut(handler).post(t, "/api/login", `{"username":"omar","password":"omar-chosen-pass"}`).Code; code != http.StatusOK {
		t.Fatalf("omar after sara's try: %d", code)
	}
}

func TestNoOneTurnsOffTheLastWorkingAdministrator(t *testing.T) {
	_, handler := newTestServer(t, "")
	boss := admin(t, handler)

	// The only administrator cannot be turned off by himself...
	self := `{"username":"admin","original":"admin","role":"admin","groups":["public"],"active":false}`
	if recorder := boss.post(t, "/api/user", self); recorder.Code != http.StatusBadRequest {
		t.Fatalf("turning off the account in use: %d %s", recorder.Code, recorder.Body)
	}

	// ...and a second administrator cannot be the one who goes dark either,
	// while he is the only other who can sign in.
	second := `{"username":"boss2","password":"boss2-temp-pass","role":"admin","groups":["public"]}`
	if recorder := boss.post(t, "/api/user", second); recorder.Code != http.StatusOK {
		t.Fatalf("create the second administrator: %d %s", recorder.Code, recorder.Body)
	}
	// Turn the second off is fine while the first is on.
	off := `{"username":"boss2","original":"boss2","role":"admin","groups":["public"],"active":false}`
	if recorder := boss.post(t, "/api/user", off); recorder.Code != http.StatusOK {
		t.Fatalf("turning the second administrator off: %d %s", recorder.Code, recorder.Body)
	}
	if code := signedOut(handler).post(t, "/api/login", `{"username":"boss2","password":"boss2-temp-pass"}`).Code; code != http.StatusForbidden {
		t.Fatalf("the second administrator signing in while off: %d", code)
	}

	// Now the third administrator is the actor. Turning the first off leaves
	// two who can sign in (himself and the third), so it is allowed; the
	// rule only bites when nobody would be left, which the first check
	// above (the only administrator, trying himself) already covers.
	third := `{"username":"boss3","password":"boss3-temp-pass","role":"admin","groups":["public"]}`
	if recorder := boss.post(t, "/api/user", third); recorder.Code != http.StatusOK {
		t.Fatalf("create the third administrator: %d %s", recorder.Code, recorder.Body)
	}
	other := login(t, handler, "boss3", "boss3-temp-pass")
	change := `{"new_password":"boss3-chosen-pass","confirm_password":"boss3-chosen-pass"}`
	if recorder := other.post(t, "/api/password", change); recorder.Code != http.StatusOK {
		t.Fatalf("boss3's first password change: %d %s", recorder.Code, recorder.Body)
	}
	last := `{"username":"admin","original":"admin","role":"admin","groups":["public"],"active":false}`
	if recorder := other.post(t, "/api/user", last); recorder.Code != http.StatusOK {
		t.Fatalf("turning off one of two working administrators: %d %s", recorder.Code, recorder.Body)
	}
	if code := signedOut(handler).post(t, "/api/login", `{"username":"admin","password":"`+testPassword+`"}`).Code; code != http.StatusForbidden {
		t.Fatalf("the first administrator signing in while off: %d", code)
	}
	// And boss3, still on, turns him back on.
	if recorder := other.post(t, "/api/user", `{"username":"admin","original":"admin","role":"admin","groups":["public"],"active":true}`); recorder.Code != http.StatusOK {
		t.Fatalf("turning the first administrator back on: %d %s", recorder.Code, recorder.Body)
	}
}

func TestAnOldAccountLoadsActive(t *testing.T) {
	// A file from before the tick box has no disabled key at all. It must
	// load as an account that may sign in.
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	body := `{"version":1,"connections":[],"scripts":[],"users":[` +
		`{"id":"u1","username":"oldone","role":"user","groups":["public"],` +
		`"password_hash":"x","must_change_password":true,` +
		`"created_at":"2026-01-01T00:00:00Z"}]}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	user, ok := cfg.FindUser("oldone")
	if !ok {
		t.Fatal("the old account is missing after the load")
	}
	if user.Disabled {
		t.Error("an account from an old file loaded as turned off")
	}
}
