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

// A Search by value field row uses the searchable dropdown too, so typing
// finds a field by any part of its name (contains).
func TestFilterFieldDropdownIsSearchable(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	script := boss.get(t, "/assets/app.js").Body.String()
	for _, want := range []string{
		`upgradeSearchable(fieldSelect, "Search a field")`,
		"refreshSearchable(fieldSelect)",
		`item.label.toLowerCase().includes(text)`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
}
