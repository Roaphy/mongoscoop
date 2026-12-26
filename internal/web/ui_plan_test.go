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
