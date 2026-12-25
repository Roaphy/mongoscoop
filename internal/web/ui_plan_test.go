package web

import (
	"strings"
	"testing"
)

func TestQueryPlanCheckUI(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	script := boss.get(t, "/assets/app.js").Body.String()

	for _, want := range []string{
		`id="filter-plan"`,
		`id="summary-plan"`,
		`id="run-plan-check"`,
		`id="plan-result"`,
		`id="plan-facts"`,
		`id="plan-warnings"`,
		`id="plan-suggestion"`,
		`id="plan-raw"`,
		`id="settings-explain-threshold"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html does not hold %s", want)
		}
	}
	for _, want := range []string{
		`/api/explain`,
		`Plan not available for this script`,
		`Query plan warning:`,
		`function searchPlanDescriptor()`,
		`function summaryPlanDescriptor()`,
		`function runPlanGate()`,
		`if (!planState.result || planState.checkedKey !== key)`,
		`plan_descriptor: scriptPlanDescriptor || null`,
		`runBody.plan_confirmed = true`,
		`explain_threshold: explainThreshold`,
		`byId("settings-explain-threshold").value = String(settings.explainThreshold)`,
		`function checkPlan(descriptor)`,
		`Index used`,
		`Documents examined`,
		`Keys examined`,
		`Rows returned`,
		`Execution time`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
}
