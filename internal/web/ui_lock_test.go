package web

import (
	"strings"
	"testing"
)

// The format selector is locked while a run is in flight.
func TestFormatSelectorLocksWhileRunning(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	script := boss.get(t, "/assets/app.js").Body.String()
	for _, want := range []string{
		`byId("run-format").disabled = busy;`,
		`byId("run").disabled = busy;`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
}
