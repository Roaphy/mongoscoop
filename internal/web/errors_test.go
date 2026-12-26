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
	"strings"
	"testing"

	"github.com/Roaphy/mongoscoop/internal/errhelp"
)

// A failed run keeps the raw error and adds an abstract kind, title and remedy.
// The audit log keeps the raw error too, and never the connection password.
func TestRunFailureCarriesHelpAndAudit(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	recorder := post(t, handler, "/api/run", `{"connection_id":"`+id+`","code":"// FAKE_FAIL"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d %s", recorder.Code, recorder.Body)
	}
	var answer map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if answer["ok"] != false {
		t.Errorf("ok = %v", answer["ok"])
	}
	raw, _ := answer["error"].(string)
	if !strings.Contains(raw, "Authentication failed") {
		t.Errorf("raw error = %q", raw)
	}
	if answer["error_kind"] != errhelp.KindAuthentication {
		t.Errorf("error_kind = %v, want %q", answer["error_kind"], errhelp.KindAuthentication)
	}
	if title, _ := answer["error_title"].(string); title == "" {
		t.Error("no error_title in the answer")
	}
	if remedy, _ := answer["remedy"].(string); remedy == "" {
		t.Error("no remedy in the answer")
	}

	audit := get(t, handler, "/api/audit").Body.String()
	if !strings.Contains(audit, "run failed") || !strings.Contains(audit, "Authentication failed") {
		t.Errorf("the audit log does not hold the raw run error: %s", audit)
	}
	if strings.Contains(audit, "testpass") {
		t.Error("the audit log leaked the connection password")
	}
}

func TestRunFailureKinds(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)
	cases := []struct {
		code string
		want string
	}{
		{"// FAKE_RUN_FAIL_NETWORK", errhelp.KindNetwork},
		{"// FAKE_RUN_FAIL_TLS", errhelp.KindTLS},
		{"// FAKE_RUN_FAIL_TIMEOUT", errhelp.KindTimeout},
	}
	for _, tc := range cases {
		body := fmt.Sprintf(`{"connection_id":%q,"code":%q}`, id, tc.code)
		recorder := post(t, handler, "/api/run", body)
		answer := recorder.Body.String()
		if !strings.Contains(answer, `"error_kind":"`+tc.want+`"`) {
			t.Errorf("%s: answer = %s", tc.code, answer)
		}
	}
}

// A failed connection test carries the same help and writes the raw error to
// the audit log.
func TestConnectionTestFailureCarriesHelpAndAudit(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	t.Setenv("FAKE_PING_FAIL", "network")
	recorder := post(t, handler, "/api/connection/test", `{"id":"`+id+`"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d %s", recorder.Code, recorder.Body)
	}
	answer := recorder.Body.String()
	if !strings.Contains(answer, `"ok":false`) || !strings.Contains(answer, `"error_kind":"`+errhelp.KindNetwork+`"`) {
		t.Errorf("answer = %s", answer)
	}
	if !strings.Contains(answer, `"error_title":`) || !strings.Contains(answer, `"remedy":`) {
		t.Errorf("answer has no help: %s", answer)
	}
	if !strings.Contains(answer, "ECONNREFUSED") {
		t.Errorf("answer lost the raw error: %s", answer)
	}

	audit := get(t, handler, "/api/audit").Body.String()
	if !strings.Contains(audit, "connection test failed") || !strings.Contains(audit, "ECONNREFUSED") {
		t.Errorf("the audit log does not hold the raw test error: %s", audit)
	}
	if strings.Contains(audit, "testpass") {
		t.Error("the audit log leaked the connection password")
	}
}

func TestDatabasesAndShapeFailuresCarryHelp(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	t.Setenv("FAKE_PING_FAIL", "tls")
	// The database list path is a probe like the Test button.
	databases := post(t, handler, "/api/connection/databases", `{"id":"`+id+`"}`)
	if !strings.Contains(databases.Body.String(), `"error_kind":"`+errhelp.KindTLS+`"`) {
		t.Errorf("databases answer = %s", databases.Body)
	}
}

// A connection save is refused when the connection test fails, with a clear
// field and part, and nothing is saved.
func TestSaveTestsConnectionAndRejectsFailures(t *testing.T) {
	cases := []struct {
		mode       string
		wantKind   string
		wantField  string
		wantInPart string
	}{
		{"auth", errhelp.KindAuthentication, "password", "User / password / auth database"},
		{"network", errhelp.KindNetwork, "host", "Host / port"},
		{"tls", errhelp.KindTLS, "options", "Extra options (TLS)"},
		{"timeout", errhelp.KindTimeout, "host", "Host / port"},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			handler := newServer(t, "")
			t.Setenv("FAKE_PING_FAIL", tc.mode)
			body := `{"name":"Refused","host":"localhost","port":"27018","database":"sales",` +
				`"auth_database":"admin","username":"testuser","password":"testpass"}`
			recorder := post(t, handler, "/api/connection", body)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d %s, want 400", recorder.Code, recorder.Body)
			}
			var answer map[string]any
			if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
				t.Fatal(err)
			}
			if answer["ok"] != false {
				t.Errorf("ok = %v", answer["ok"])
			}
			if answer["error_kind"] != tc.wantKind {
				t.Errorf("error_kind = %v, want %q", answer["error_kind"], tc.wantKind)
			}
			if answer["field"] != tc.wantField {
				t.Errorf("field = %v, want %q", answer["field"], tc.wantField)
			}
			if part, _ := answer["part"].(string); !strings.Contains(part, tc.wantInPart) {
				t.Errorf("part = %q, want to contain %q", part, tc.wantInPart)
			}
			if remedy, _ := answer["remedy"].(string); remedy == "" {
				t.Error("the refusal has no remedy")
			}
			if raw, _ := answer["error"].(string); raw == "" {
				t.Error("the refusal lost the raw error")
			}
			state := get(t, handler, "/api/state").Body.String()
			if strings.Contains(state, "Refused") {
				t.Errorf("the refused connection was saved: %s", state)
			}
		})
	}
}

// URI saves map the failed part back to the connection string box.
func TestSaveTestsURIConnection(t *testing.T) {
	handler := newServer(t, "")
	t.Setenv("FAKE_PING_FAIL", "auth")
	body := `{"name":"Pasted","mode":"uri","uri":"mongodb://reader:secret@localhost:27018/sales?authSource=admin"}`
	recorder := post(t, handler, "/api/connection", body)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d %s, want 400", recorder.Code, recorder.Body)
	}
	answer := recorder.Body.String()
	if !strings.Contains(answer, `"field":"uri"`) || !strings.Contains(answer, "Connection string (login)") {
		t.Errorf("answer = %s", answer)
	}
}

// Without mongosh the connection cannot be tested. The save still works and
// returns a warning that says the test was skipped.
func TestSaveWithoutMongoshSavesWithWarning(t *testing.T) {
	server, handler := newTestServer(t, "")
	server.cfg.MongoshBin = "mongoscoop-no-such-binary"
	body := `{"name":"Untested","host":"localhost","port":"27018","database":"sales",` +
		`"auth_database":"admin","username":"testuser","password":"testpass"}`
	recorder := post(t, handler, "/api/connection", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d %s, want 200", recorder.Code, recorder.Body)
	}
	answer := recorder.Body.String()
	if !strings.Contains(answer, `"ok":true`) || !strings.Contains(answer, `"warning":`) {
		t.Errorf("answer = %s", answer)
	}
	state := get(t, handler, "/api/state").Body.String()
	if !strings.Contains(state, "Untested") {
		t.Errorf("the connection was not saved: %s", state)
	}
}

// A form problem returns the field box and the failing part, and saves nothing.
func TestSaveValidationNamesFieldAndPart(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		field string
		part  string
	}{
		{
			"bad host",
			`{"name":"Bad","host":"bad host","port":"27018","database":"sales","username":"u","password":"p"}`,
			"host", "Host",
		},
		{
			"bad port",
			`{"name":"Bad","host":"localhost","port":"abc","database":"sales","username":"u","password":"p"}`,
			"port", "Port",
		},
		{
			"bad database",
			`{"name":"Bad","host":"localhost","port":"27018","database":"bad$db","username":"u","password":"p"}`,
			"database", "Database",
		},
		{
			"bad tls option",
			`{"name":"Bad","host":"localhost","port":"27018","database":"sales","username":"u","password":"p","options":"tls=maybe"}`,
			"options", "Extra options (tls)",
		},
		{
			"bad uri scheme",
			`{"name":"Bad","mode":"uri","uri":"https://db:27017"}`,
			"uri", "Connection string (scheme)",
		},
		{
			"bad uri port",
			`{"name":"Bad","mode":"uri","uri":"mongodb://db:99999/sales"}`,
			"uri", "Connection string (port)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := newServer(t, "")
			recorder := post(t, handler, "/api/connection", tc.body)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d %s, want 400", recorder.Code, recorder.Body)
			}
			var answer map[string]any
			if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
				t.Fatal(err)
			}
			if answer["field"] != tc.field {
				t.Errorf("field = %v, want %q", answer["field"], tc.field)
			}
			if answer["part"] != tc.part {
				t.Errorf("part = %v, want %q", answer["part"], tc.part)
			}
			if msg, _ := answer["error"].(string); !strings.Contains(msg, tc.part) {
				t.Errorf("message %q does not name %q", msg, tc.part)
			}
			if state := get(t, handler, "/api/state").Body.String(); strings.Contains(state, `"name":"Bad"`) {
				t.Errorf("the refused connection was saved: %s", state)
			}
		})
	}
}
