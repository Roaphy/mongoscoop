package web

import (
	"strings"
	"testing"
)

// The Shape card has a Summarize mode beside Search. It reuses the searchable
// dropdown helper and keeps Preview explicit.
func TestShapeSummaryUI(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	script := boss.get(t, "/assets/app.js").Body.String()
	style := boss.get(t, "/assets/style.css").Body.String()

	for _, want := range []string{
		`id="shape-mode-search"`,
		`id="shape-mode-summary"`,
		`id="summary-groups"`,
		`id="summary-metrics"`,
		`id="summary-use-filters"`,
		`id="summary-preview"`,
		`id="summary-use"`,
		`id="summary-code"`,
		`id="summary-preview-table"`,
		`id="summary-sort-key"`,
		`id="summary-limit"`,
		`Use in Export`,
		`Preview summary`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html does not hold %s", want)
		}
	}
	for _, want := range []string{
		`upgradeSearchable(fieldSelect, "Search a group field")`,
		`upgradeSearchable(fieldSelect, "Search a numeric field")`,
		`upgradeSearchable(byId("summary-sort-key"), "Search a column")`,
		`upgradeSearchable(byId("summary-limit"), "Rows to show")`,
		`/api/shape/summary/script`,
		`/api/shape/summary/preview`,
		`function shapeFieldInArray(path)`,
		`function previewSummary()`,
		`function useSummaryInExport()`,
		`byId("script-code").value = summaryState.script;`,
		`No documents matched this summary`,
		`UTC week (Monday)`,
		`function setShapeMode(mode)`,
		`if (shapeState.data && !summaryState.script) refreshSummaryScript();`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
	for _, want := range []string{".mode-button", ".summary-row", ".summary-block", "#summary-code"} {
		if !strings.Contains(style, want) {
			t.Errorf("style.css does not hold %s", want)
		}
	}
}
