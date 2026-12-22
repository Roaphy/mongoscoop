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
