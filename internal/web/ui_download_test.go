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

// The Run result has one direct Download link in the format chosen in Run, with
// no second format menu, and the History table shows the column count and duration.
func TestDownloadMenuAndHistoryColumns(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	script := boss.get(t, "/assets/app.js").Body.String()
	for _, want := range []string{
		`id="download-menu"`,
		`id="download"`,
		`class="button" href="#" download`,
		"Download",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page is missing %s", want)
		}
	}
	for _, unwanted := range []string{
		`id="download-options"`,
		`id="download-xlsx"`,
		`id="download-csv"`,
		`id="download-md"`,
		"Markdown file",
		"download_md",
	} {
		if strings.Contains(page, unwanted) {
			t.Errorf("the page still holds %s", unwanted)
		}
	}
	for _, unwanted := range []string{
		`download-options`,
		`download-xlsx`,
		`download-csv`,
		`download-md`,
		"download_md",
		"result.markdown",
	} {
		if strings.Contains(script, unwanted) {
			t.Errorf("app.js still holds %s", unwanted)
		}
	}
	for _, want := range []string{
		`download.textContent = excel ? "Download Excel" : "Download CSV"`,
		`download.href = result.download || "#"`,
		`{ label: "When", className: "col-when" }`,
		`formatMs(run.duration_ms)`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
}

// The History File column is one quiet format-download control per row with
// hover, focus, active, loading, and clear screen-reader names.
func TestHistoryFileDownloadControl(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	script := boss.get(t, "/assets/app.js").Body.String()
	style := boss.get(t, "/assets/style.css").Body.String()
	for _, want := range []string{
		"function fileDownloadControl(run)",
		`link.className = "file-download " + (excel ? "file-download--excel" : "file-download--csv")`,
		`link.setAttribute("aria-label", "Download " + format + " file")`,
		`link.setAttribute("download", "")`,
		`link.classList.add("is-loading")`,
		`link.setAttribute("aria-busy", "true")`,
		`link.removeAttribute("aria-busy")`,
		`fileBox.append(link)`,
		`FILE_SPREADSHEET_SVG`,
		`FILE_TEXT_SVG`,
		`DOWNLOAD_ARROW_SVG`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
	for _, want := range []string{
		".file-download",
		".file-download--excel",
		".file-download--csv",
		".file-download:hover",
		".file-download:active",
		".file-download:focus-visible",
		".file-download.is-loading",
		".file-download-spinner",
		"prefers-reduced-motion",
	} {
		if !strings.Contains(style, want) {
			t.Errorf("style.css does not hold %s", want)
		}
	}
}
