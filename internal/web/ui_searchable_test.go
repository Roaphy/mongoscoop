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

// Shape and Search use a searchable dropdown that filters by any part of the
// name, not only the first letter.
func TestShapeDropdownsAreSearchable(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	script := boss.get(t, "/assets/app.js").Body.String()
	for _, want := range []string{
		"function upgradeSearchable(select, placeholder)",
		"function refreshSearchable(select)",
		`item.label.toLowerCase().includes(text)`,
		`upgradeSearchable(byId("shape-db"), "Search a database")`,
		`upgradeSearchable(byId("shape-coll"), "Search a collection")`,
		`upgradeSearchable(byId("filter-sort-field"), "Search a field")`,
		`upgradeSearchable(byId("filter-limit"), "Rows to export")`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
	style := boss.get(t, "/assets/style.css").Body.String()
	for _, want := range []string{".searchable-list", ".searchable-option", ".searchable-input"} {
		if !strings.Contains(style, want) {
			t.Errorf("style.css does not hold %s", want)
		}
	}
}
