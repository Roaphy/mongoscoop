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
