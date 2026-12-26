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
)

// Unlock now must clear both locks at once. Sign-in asks the computer first,
// so opening only the account lock leaves the person still refused with
// "too many sign-in tries from this computer". The tries are kept under the
// typed name, so clearing one account leaves the other names on the same
// computer still waiting.
func TestUnlockNowClearsTheComputerWaitToo(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	savedUser(t, handler, "sara", "sales")
	savedUser(t, handler, "omar", "ops")
	server.cfg.SigninAttempts = 3

	// Three wrong passwords for sara from one computer: both locks trip.
	for i := 0; i < 3; i++ {
		server.attempts.hostFailed("198.51.100.7", "sara")
		server.attempts.userFailed("sara")
	}
	// One try for another name from the same computer stays in place.
	server.attempts.hostFailed("198.51.100.7", "omar")

	if _, blocked := server.attempts.hostLockedUntil("198.51.100.7", 3); !blocked {
		t.Fatal("the computer wait did not trip")
	}
	if !server.attempts.userLocked("sara", 3) {
		t.Fatal("the account lock did not trip")
	}
	if !server.attempts.userWaitsFrom("sara", 3) || server.attempts.userWaitsFrom("omar", 3) {
		t.Error("the wait tags do not match the tries")
	}

	state := boss.get(t, "/api/state").Body.String()
	if !strings.Contains(state, `"waits_from":true`) {
		t.Errorf("the list does not say sara's tries put a computer in its wait: %s", state)
	}

	if recorder := boss.post(t, "/api/user/unlock", `{"username":"sara"}`); recorder.Code != http.StatusOK {
		t.Fatalf("unlock now: %d %s", recorder.Code, recorder.Body)
	}

	if server.attempts.userLocked("sara", 3) {
		t.Error("the account lock stayed after unlock now")
	}
	if _, blocked := server.attempts.hostLockedUntil("198.51.100.7", 3); blocked {
		t.Error("the computer wait stayed after unlock now")
	}
	if got := server.attempts.allowed("198.51.100.7", 3); !got {
		t.Error("the computer still refuses tries after unlock now")
	}
	// Omar's single try is still counted; his wait is his own to serve.
	server.attempts.hostFailed("198.51.100.7", "omar")
	server.attempts.hostFailed("198.51.100.7", "omar")
	if _, blocked := server.attempts.hostLockedUntil("198.51.100.7", 3); !blocked {
		t.Error("unlocked sara also cleared omar's tries from the same computer")
	}
}

// A lock belongs to the lock window: a try from before it does not hold the
// account any more.
func TestTheLockLiftsAfterTheWindow(t *testing.T) {
	server, _ := newTestServer(t, "")

	server.attempts.people["sara"] = []time.Time{time.Now().Add(-attemptWindow - time.Minute)}
	if server.attempts.userLocked("sara", 1) {
		t.Error("an old try still locks the account")
	}
	// The same account with a try inside the window is locked.
	server.attempts.userFailed("sara")
	if !server.attempts.userLocked("sara", 1) {
		t.Error("a try inside the window does not lock the account")
	}
	// The release time is one window after that try.
	until, locked := server.attempts.userLockedUntil("sara", 1)
	if !locked || until.IsZero() || time.Until(until) <= 0 {
		t.Errorf("release time = %v locked=%v", until, locked)
	}
	if time.Until(until) > attemptWindow {
		t.Errorf("release time is past the window: %v", until)
	}
	if _, locked := server.attempts.userLockedUntil("sara", 0); locked {
		t.Error("locked with the rule turned off")
	}
}

// The lock window is a setting: a longer window keeps a try counting for
// longer, and a shorter one lets it go sooner. The sign-in message says the
// window, in minutes.
func TestTheLockWindowIsASetting(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	server.cfg.SigninAttempts = 2

	// Two tries five minutes ago. With the default fifteen minutes they lock;
	// with a three-minute window they have already left it.
	server.attempts.people["sara"] = []time.Time{time.Now().Add(-5 * time.Minute), time.Now().Add(-5 * time.Minute)}
	if !server.attempts.userLocked("sara", 2) {
		t.Fatal("the default window does not lock")
	}
	body := `{"idle_minutes":5,"keep_days":30,"keep_runs":25,"preview_rows":200,` +
		`"signin_attempts":2,"signin_lock_minutes":3,"audit_days":30,"max_rows":1000000}`
	if recorder := boss.post(t, "/api/settings", body); recorder.Code != http.StatusOK {
		t.Fatalf("saving the lock window: %d %s", recorder.Code, recorder.Body)
	}
	if server.attempts.userLocked("sara", 2) {
		t.Error("a three-minute window still counts five-minute-old tries")
	}
	if !strings.Contains(boss.get(t, "/api/state").Body.String(), `"signin_lock_minutes":3`) {
		t.Error("the state does not carry the lock window")
	}
	msg := server.lockMessage()
	if !strings.Contains(msg, "Try again in 3 minutes, or contact") {
		t.Errorf("the lock message does not say the window: %s", msg)
	}
	// The message names the wait only, never the exact second the lock opens.
	if strings.Contains(msg, "(at ") || strings.Contains(msg, ":") {
		t.Errorf("the lock message names a clock time: %s", msg)
	}
	if !strings.HasPrefix(msg, "Account temporarily locked due to too many sign-in attempts. ") {
		t.Errorf("the lock message start is wrong: %s", msg)
	}
	if !strings.Contains(msg, ", or contact your administrator to unlock it now.") {
		t.Errorf("the lock message end is wrong: %s", msg)
	}
}

// Unlock is the administrator's, and it says so when there is no such account.
func TestUnlockChecksTheAccount(t *testing.T) {
	_, handler := newTestServer(t, "")
	boss := admin(t, handler)
	sara := savedUser(t, handler, "sara", "sales")

	if recorder := boss.post(t, "/api/user/unlock", `{"username":"nobody"}`); recorder.Code != http.StatusNotFound {
		t.Errorf("unlocking an account that is not there: %d", recorder.Code)
	}
	if recorder := boss.post(t, "/api/user/unlock", `{"username":""}`); recorder.Code != http.StatusNotFound {
		t.Errorf("unlocking with no name: %d", recorder.Code)
	}
	if recorder := sara.post(t, "/api/user/unlock", `{"username":"sara"}`); recorder.Code != http.StatusForbidden {
		t.Errorf("a standard user unlocking: %d", recorder.Code)
	}
}

// A new password from the administrator opens a locked account, so the person
// can sign in with it at once.
func TestANewPasswordUnlocksTheAccount(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	savedUser(t, handler, "sara", "sales")
	server.cfg.SigninAttempts = 2

	server.attempts.userFailed("sara")
	server.attempts.userFailed("sara")
	if !server.attempts.userLocked("sara", 2) {
		t.Fatal("two wrong passwords did not lock the account")
	}

	body := `{"username":"sara","original":"sara","role":"user","groups":["sales"],"password":"brand-new-pass"}`
	if recorder := boss.post(t, "/api/user", body); recorder.Code != http.StatusOK {
		t.Fatalf("giving a new password: %d %s", recorder.Code, recorder.Body)
	}
	if server.attempts.userLocked("sara", 2) {
		t.Error("the new password left the account locked")
	}
	signIn := `{"username":"sara","password":"brand-new-pass"}`
	if code := signedOut(handler).post(t, "/api/login", signIn).Code; code != http.StatusOK {
		t.Errorf("signing in with the new password: %d, want 200", code)
	}
}
