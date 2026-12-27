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

package export

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"io"
	"strings"
	"testing"
)

// readCSV gives the rows a spreadsheet would read.
func readCSV(t *testing.T, body []byte) [][]string {
	t.Helper()
	reader := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(body, []byte("\ufeff"))))
	records, err := reader.ReadAll()
	if err != nil {
		t.Fatalf("the CSV does not read back: %v", err)
	}
	return records
}

// A cell that starts like a formula is written with a leading apostrophe, so a
// spreadsheet shows the text and runs nothing. A number keeps its sign.
func TestCsvCellsCannotStartAFormula(t *testing.T) {
	columns := []string{"formula", "at", "plus", "minus_number", "minus_text", "tab", "plain"}
	rows := []map[string]any{{
		"formula":      "=SUM(A1:A2)",
		"at":           "@cmd",
		"plus":         "+hello",
		"minus_number": -5,
		"minus_text":   "-hello",
		"tab":          "\tindent",
		"plain":        "paid",
	}}

	var body bytes.Buffer
	if err := Write(&body, columns, rows, false); err != nil {
		t.Fatal(err)
	}
	records := readCSV(t, body.Bytes())
	if len(records) != 2 {
		t.Fatalf("the file holds %d lines", len(records))
	}
	want := map[string]string{
		"formula":      "'=SUM(A1:A2)",
		"at":           "'@cmd",
		"plus":         "'+hello",
		"minus_number": "-5",
		"minus_text":   "'-hello",
		"tab":          "'\tindent",
		"plain":        "paid",
	}
	for i, column := range columns {
		if got := records[1][i]; got != want[column] {
			t.Errorf("%s = %q, want %q", column, got, want[column])
		}
	}
}

// A renamed header that starts like a formula is protected the same way as a
// cell, so a CSV opened in a spreadsheet runs nothing from the header row.
func TestCsvHeadersCannotStartAFormula(t *testing.T) {
	columns := []string{"=SUM(A1:A2)", "@header", "plain"}
	rows := []map[string]any{{"=SUM(A1:A2)": "1", "@header": "2", "plain": "3"}}

	var body bytes.Buffer
	if err := Write(&body, columns, rows, false); err != nil {
		t.Fatal(err)
	}
	records := readCSV(t, body.Bytes())
	if len(records) != 2 {
		t.Fatalf("the CSV holds %d lines", len(records))
	}
	want := []string{"'=SUM(A1:A2)", "'@header", "plain"}
	if strings.Join(records[0], "|") != strings.Join(want, "|") {
		t.Errorf("header = %v, want %v", records[0], want)
	}
}

// The Excel-friendly file keeps its own rule as well: a code with a leading zero
// stays text, and a formula-looking value is still stopped.
func TestExcelFileKeepsZerosAndStopsFormulas(t *testing.T) {
	columns := []string{"code", "formula"}
	rows := []map[string]any{{"code": "007", "formula": "=1+1"}}

	var body bytes.Buffer
	if err := Write(&body, columns, rows, true); err != nil {
		t.Fatal(err)
	}
	records := readCSV(t, body.Bytes())
	if got := records[1][0]; got != `="007"` {
		t.Errorf("the code = %q", got)
	}
	if got := records[1][1]; got != `'=1+1` {
		t.Errorf("the formula-looking value = %q", got)
	}
}

// The Excel file itself holds every value as text, so it needs no apostrophe:
// the cell is an inline string, never a formula.
func TestExcelWorkbookHoldsTextCells(t *testing.T) {
	var body bytes.Buffer
	err := WriteXLSX(&body, []string{"formula"}, []map[string]any{{"formula": `=HYPERLINK("http://x")`}})
	if err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(body.Bytes()), int64(body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range archive.File {
		if file.Name != "xl/worksheets/sheet1.xml" {
			continue
		}
		reader, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		_ = reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		sheet := string(data)
		if strings.Contains(sheet, "<f>") {
			t.Error("the sheet holds a formula element")
		}
		if !strings.Contains(sheet, `t="inlineStr"`) {
			t.Error("the cell is not an inline string")
		}
		if !strings.Contains(sheet, "HYPERLINK") {
			t.Error("the value is missing from the sheet")
		}
		return
	}
	t.Fatal("the sheet is missing from the file")
}
