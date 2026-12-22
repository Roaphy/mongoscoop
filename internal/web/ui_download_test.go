package web

import (
	"strings"
	"testing"
)

// The Run result has one Download button with Excel/CSV and Markdown inside,
// and the History table shows the column count and the duration.
func TestDownloadMenuAndHistoryColumns(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	script := boss.get(t, "/assets/app.js").Body.String()
	for _, want := range []string{
		`id="download-menu"`,
		`id="download"`,
		`id="download-options"`,
		`id="download-md"`,
		"Download",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page is missing %s", want)
		}
	}
	for _, want := range []string{
		`byId("download-md").href = markdown || "#";`,
		`labels.push("When", "Rows", "Columns", "Duration", "Shared", "File")`,
		`formatMs(run.duration_ms)`,
		`result.download_md`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
}
