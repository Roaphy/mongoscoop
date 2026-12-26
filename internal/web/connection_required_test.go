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
	"testing"
)

// A new data source must say where it is. A name alone, or a host alone, is
// refused by the server, so no request can save a source that cannot be used.

func TestANewFieldsSourceNeedsDatabaseAndLogin(t *testing.T) {
	handler := newServer(t, "")

	cases := []struct {
		name string
		body string
		want string
	}{
		{"name only", `{"name":"Only name"}`, "host is required"},
		{"host only", `{"name":"Host only","host":"localhost","port":"27018"}`, "database is required"},
		{"no user", `{"name":"No user","host":"localhost","port":"27018","database":"sales"}`, "user is required"},
		{"no password", `{"name":"No password","host":"localhost","port":"27018","database":"sales","username":"testuser"}`, "password is required"},
	}
	for _, tc := range cases {
		recorder := post(t, handler, "/api/connection", tc.body)
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", tc.name, recorder.Code, recorder.Body)
		}
		if got := recorder.Body.String(); got == "" {
			t.Errorf("%s: no message", tc.name)
		}
	}

	// The full set saves.
	full := `{"name":"Full","host":"localhost","port":"27018","database":"sales","auth_database":"admin","username":"testuser","password":"testpass"}`
	if recorder := post(t, handler, "/api/connection", full); recorder.Code != http.StatusOK {
		t.Fatalf("a full new source: %d %s", recorder.Code, recorder.Body)
	}
}

func TestAnEditKeepsTheSavedPassword(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)

	// An empty password on an edit means keep the saved one.
	body := `{"id":"` + id + `","name":"Reporting","host":"localhost","port":"27018","database":"sales","username":"testuser","password":""}`
	if recorder := post(t, handler, "/api/connection", body); recorder.Code != http.StatusOK {
		t.Fatalf("an edit with an empty password: %d %s", recorder.Code, recorder.Body)
	}
}
