package web

import (
	"strings"
	"testing"
)

// The finished run and History have a Columns control that opens a picker to
// select, reorder, and rename columns without running the query again.
func TestColumnPickerUI(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	script := boss.get(t, "/assets/app.js").Body.String()
	style := boss.get(t, "/assets/style.css").Body.String()

	for _, want := range []string{
		`id="columns-dialog"`,
		`id="columns-table"`,
		`id="columns-save"`,
		`id="columns-cancel"`,
		`id="columns-close"`,
		`id="columns-status"`,
		`id="run-columns"`,
		"Choose columns",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html does not hold %s", want)
		}
	}
	for _, want := range []string{
		`function openColumnsEditor(run, result)`,
		`function renderColumnsEditor(focus)`,
		`async function saveColumnsEditor()`,
		`api("/api/runs/columns", {`,
		`Array.isArray(run.column_layout)`,
		`run.available_columns`,
		`check.setAttribute("aria-label", "Include " + column.source)`,
		`name.setAttribute("aria-label", "Header name for " + column.source)`,
		`up.setAttribute("aria-label", "Move " + column.source + " up")`,
		`down.setAttribute("aria-label", "Move " + column.source + " down")`,
		`[editor.columns[index - 1], editor.columns[index]]`,
		`[editor.columns[index + 1], editor.columns[index]]`,
		`byId("run-columns").classList.toggle("hidden", !layout.length)`,
		`columnLayoutOf(run).length`,
		`byId("run-columns").addEventListener("click"`,
		`byId("columns-save").addEventListener("click", saveColumnsEditor)`,
		`Choose columns for `,
		`Columns updated. The download uses the new layout.`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
	for _, want := range []string{
		`.columns-dialog`,
		`.columns-dialog::backdrop`,
		`.columns-table input[type="text"]`,
		`.columns-table .column-source`,
		`.column-move`,
	} {
		if !strings.Contains(style, want) {
			t.Errorf("style.css does not hold %s", want)
		}
	}
}
