package web

import (
	"strings"
	"testing"
)

// The normal user page no longer shows the query plan check controls or card.
func TestQueryPlanCheckRemoved(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	script := boss.get(t, "/assets/app.js").Body.String()

	for _, gone := range []string{
		`id="filter-plan"`,
		`id="summary-plan"`,
		`id="run-plan-check"`,
		`id="plan-card"`,
		`id="plan-note"`,
		`id="plan-result"`,
		`id="plan-facts"`,
		`id="plan-warnings"`,
		`id="plan-suggestion"`,
		`id="plan-raw"`,
		`id="settings-explain-threshold"`,
		"Check plan",
	} {
		if strings.Contains(page, gone) {
			t.Errorf("index.html still holds %s", gone)
		}
	}
	for _, gone := range []string{
		"/api/explain",
		"Plan not available for this script",
		"Query plan warning:",
		"function searchPlanDescriptor()",
		"function summaryPlanDescriptor()",
		"function runPlanGate()",
		"function checkPlan(descriptor)",
		"planState",
		"plan_descriptor: scriptPlanDescriptor",
		"runBody.plan_confirmed = true",
		"explain_threshold: explainThreshold",
		"settings-explain-threshold",
	} {
		if strings.Contains(script, gone) {
			t.Errorf("app.js still holds %s", gone)
		}
	}
}
