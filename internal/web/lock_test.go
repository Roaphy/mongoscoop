package web

import (
	"net/http"
	"testing"
	"time"
)

// A lock belongs to the fifteen-minute window: a try from before it does not
// hold the account any more.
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
	// The release time is fifteen minutes after that try.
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
