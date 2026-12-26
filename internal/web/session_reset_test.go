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
)

// An administrator password reset must end the target account's active
// browser session. The old cookie must not reach the state or pass through the
// temporary-password path to choose a new password.
func TestAdminPasswordResetRevokesActiveSession(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	sara := savedUser(t, handler, "sara", "sales")
	omar := savedUser(t, handler, "omar", "ops")

	reset := `{"username":"sara","original":"sara","role":"user","groups":["sales"],"password":"Temp-reset-pass-123"}`
	if recorder := boss.post(t, "/api/user", reset); recorder.Code != http.StatusOK {
		t.Fatalf("admin reset of sara's password: %d %s", recorder.Code, recorder.Body)
	}

	if recorder := sara.get(t, "/api/state"); recorder.Code != http.StatusUnauthorized && recorder.Code != http.StatusForbidden {
		t.Errorf("old session after password reset: %d %s, want 401 or 403", recorder.Code, recorder.Body)
	}
	escape := `{"new_password":"Old-session-pass-123","confirm_password":"Old-session-pass-123"}`
	if recorder := sara.post(t, "/api/password", escape); recorder.Code != http.StatusUnauthorized && recorder.Code != http.StatusForbidden {
		t.Errorf("old session could set a password after reset: %d %s", recorder.Code, recorder.Body)
	}

	// The temporary password works for a fresh sign-in and asks for a change.
	fresh := login(t, handler, "sara", "Temp-reset-pass-123")
	if recorder := fresh.get(t, "/api/state"); recorder.Code != http.StatusOK {
		t.Fatalf("fresh sign-in with the temporary password: %d %s", recorder.Code, recorder.Body)
	}
	if state := fresh.get(t, "/api/state").Body.String(); !strings.Contains(state, `"must_change_password":true`) {
		t.Errorf("the reset password did not require a change: %s", state)
	}

	// Resetting one account does not sign out another account or the admin.
	if recorder := omar.get(t, "/api/state"); recorder.Code != http.StatusOK {
		t.Errorf("unrelated account session ended: %d", recorder.Code)
	}
	if recorder := boss.get(t, "/api/state"); recorder.Code != http.StatusOK {
		t.Errorf("admin session ended: %d", recorder.Code)
	}
}
