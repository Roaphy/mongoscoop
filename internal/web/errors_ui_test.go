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
	"strings"
	"testing"
)

func TestPageHoldsErrorDetailsAndFieldFocus(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	for _, id := range []string{
		`id="run-error-details"`,
		`id="run-error"`,
		`id="source-error-details"`,
		`id="source-error"`,
		`id="shape-error-details"`,
		`id="shape-error"`,
		"Technical details",
		`class="error-detail"`,
	} {
		if !strings.Contains(page, id) {
			t.Errorf("the page is missing %s", id)
		}
	}

	script := boss.get(t, "/assets/app.js").Body.String()
	for _, want := range []string{
		"function showHelpAnswer(",
		"function clearHelpDetails(",
		"error_title",
		"answer.remedy",
		"error.data = data || {};",
		"error.data || {}",
		"function focusConnectionField(",
		`host: "conn-host"`,
		`port: "conn-port"`,
		`auth_database: "conn-authdb"`,
		`options: "conn-options"`,
		`uri: "conn-uri"`,
		`api("/api/connection", payload)`,
		"Checking the connection…",
		"answer.warning",
		"showShapeProblem",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}

	style := boss.get(t, "/assets/style.css").Body.String()
	for _, want := range []string{".error-detail", "white-space: pre-wrap;"} {
		if !strings.Contains(style, want) {
			t.Errorf("the stylesheet does not hold %s", want)
		}
	}
}
