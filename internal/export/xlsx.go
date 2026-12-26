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
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// WriteXLSX writes the rows as one Excel sheet, with the column names on the
// first line.
//
// A CSV holds text only, so Excel guesses the type of every value: it reads the
// code 007 as the number 7, and the 19-digit number 13200001620261100021 as
// 1.32E+19 with the last digits lost. In this file every cell carries its type.
// A code, an identifier, a date and a long number stay the text they are, so
// Excel shows every character and a search finds the value itself. A plain
// amount stays a number, so a sum still works.
func WriteXLSX(w io.Writer, columns []string, rows []map[string]any) error {
	archive := zip.NewWriter(w)
	for _, part := range xlsxParts {
		file, err := archive.Create(part.name)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(file, part.body); err != nil {
			return err
		}
	}
	sheet, err := archive.Create("xl/worksheets/sheet1.xml")
	if err != nil {
		return err
	}
	out := bufio.NewWriter(sheet)
	if err := writeSheet(out, columns, rows); err != nil {
		return err
	}
	if err := out.Flush(); err != nil {
		return err
	}
	return archive.Close()
}

// StreamXLSX writes the same single-sheet workbook from a row iterator. Rows
// are written into the zip stream as they arrive, so the full row set never
// sits in memory. Column widths come from the headers instead of a sample of
// rows.
func StreamXLSX(w io.Writer, columns []string, next NextRow) error {
	archive := zip.NewWriter(w)
	for _, part := range xlsxParts {
		file, err := archive.Create(part.name)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(file, part.body); err != nil {
			return err
		}
	}
	sheet, err := archive.Create("xl/worksheets/sheet1.xml")
	if err != nil {
		return err
	}
	out := bufio.NewWriterSize(sheet, 64<<10)
	if _, err := io.WriteString(out, sheetHead); err != nil {
		return err
	}
	if err := writeHeaderColumns(out, columns); err != nil {
		return err
	}
	if _, err := io.WriteString(out, "<sheetData>"); err != nil {
		return err
	}
	if err := writeRow(out, 1, columns, true); err != nil {
		return err
	}
	line := make([]string, len(columns))
	for i := 0; ; i++ {
		row, ok, err := next()
		if err != nil {
			return err
		}
		if !ok {
			break
		}
		flat := Row(row)
		for j, column := range columns {
			line[j] = flat[column]
		}
		if err := writeRow(out, i+2, line, false); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(out, "</sheetData></worksheet>"); err != nil {
		return err
	}
	if err := out.Flush(); err != nil {
		return err
	}
	return archive.Close()
}

// writeHeaderColumns sets a conservative width from the header name when the
// rows cannot be sampled first.
func writeHeaderColumns(out *bufio.Writer, columns []string) error {
	if len(columns) == 0 {
		return nil
	}
	if _, err := io.WriteString(out, "<cols>"); err != nil {
		return err
	}
	for i, column := range columns {
		width := len(column)
		if width < 8 {
			width = 8
		}
		if width > 60 {
			width = 60
		}
		if _, err := fmt.Fprintf(out, `<col min="%d" max="%d" width="%d" customWidth="1"/>`, i+1, i+1, width+2); err != nil {
			return err
		}
	}
	_, err := io.WriteString(out, "</cols>")
	return err
}

// xlsxParts is the fixed part of the file: the package list, the workbook, the
// styles and the links between them. The sheet itself is streamed, because a
// run can hold many rows.
var xlsxParts = []struct{ name, body string }{
	{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/></Types>`},
	{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
	{"xl/workbook.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Result" sheetId="1" r:id="rId1"/></sheets></workbook>`},
	{"xl/_rels/workbook.xml.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`},
	// Two cell styles: the plain one, and a bold one for the column names.
	{"xl/styles.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><fonts count="2"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><name val="Calibri"/></font></fonts><fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills><borders count="1"><border/></borders><cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs><cellXfs count="2"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/><xf numFmtId="0" fontId="1" fillId="0" borderId="0" xfId="0" applyFont="1"/></cellXfs><cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`},
}

const sheetHead = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`

func writeSheet(out *bufio.Writer, columns []string, rows []map[string]any) error {
	if _, err := io.WriteString(out, sheetHead); err != nil {
		return err
	}
	if err := writeColumns(out, columns, rows); err != nil {
		return err
	}
	if _, err := io.WriteString(out, "<sheetData>"); err != nil {
		return err
	}
	if err := writeRow(out, 1, columns, true); err != nil {
		return err
	}
	line := make([]string, len(columns))
	for i, row := range rows {
		flat := Row(row)
		for j, column := range columns {
			line[j] = flat[column]
		}
		if err := writeRow(out, i+2, line, false); err != nil {
			return err
		}
	}
	_, err := io.WriteString(out, "</sheetData></worksheet>")
	return err
}

// writeColumns gives every column a width from what it holds, so a date and a
// long number open wide enough to be read whole.
func writeColumns(out *bufio.Writer, columns []string, rows []map[string]any) error {
	widths := make([]int, len(columns))
	for i, column := range columns {
		widths[i] = len(column)
	}
	sample := rows
	if len(sample) > 500 {
		sample = sample[:500]
	}
	for _, row := range sample {
		flat := Row(row)
		for i, column := range columns {
			if len(flat[column]) > widths[i] {
				widths[i] = len(flat[column])
			}
		}
	}
	if len(columns) == 0 {
		return nil
	}
	if _, err := io.WriteString(out, "<cols>"); err != nil {
		return err
	}
	for i, width := range widths {
		if width < 8 {
			width = 8
		}
		if width > 60 {
			width = 60
		}
		if _, err := fmt.Fprintf(out, `<col min="%d" max="%d" width="%d" customWidth="1"/>`, i+1, i+1, width+2); err != nil {
			return err
		}
	}
	_, err := io.WriteString(out, "</cols>")
	return err
}

func writeRow(out *bufio.Writer, line int, values []string, header bool) error {
	style := ""
	if header {
		style = ` s="1"`
	}
	if _, err := fmt.Fprintf(out, `<row r="%d">`, line); err != nil {
		return err
	}
	for i, value := range values {
		if value == "" {
			continue
		}
		ref := columnName(i) + strconv.Itoa(line)
		cell := textCell(ref, value, style)
		if !header && isNumberCell(value) {
			cell = `<c r="` + ref + `"` + style + `><v>` + value + `</v></c>`
		}
		if _, err := io.WriteString(out, cell); err != nil {
			return err
		}
	}
	_, err := io.WriteString(out, "</row>")
	return err
}

// textCell is a cell of type string: Excel keeps it as typed, without a formula
// and without a leading character, so the value is what a search looks for.
func textCell(ref, text, style string) string {
	return `<c r="` + ref + `"` + style + ` t="inlineStr"><is><t xml:space="preserve">` +
		escapeText(xmlSafe(text)) + `</t></is></c>`
}

// escapeText makes text safe for XML. A quote needs no escape inside an element,
// so a value like said "hi" stays readable in the file.
func escapeText(text string) string {
	if !strings.ContainsAny(text, "&<>") {
		return text
	}
	var out strings.Builder
	for _, r := range text {
		switch r {
		case '&':
			out.WriteString("&amp;")
		case '<':
			out.WriteString("&lt;")
		case '>':
			out.WriteString("&gt;")
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

// isNumberCell reports a value Excel should keep as a number, so a sum works.
// A code with a leading zero, a whole number of more than 15 digits (Excel drops
// the end of those), and anything that is not a plain decimal stay text.
func isNumberCell(text string) bool {
	if leadingZero(text) || longDigits(text) {
		return false
	}
	body := strings.TrimPrefix(text, "-")
	if dot := strings.IndexByte(body, '.'); dot >= 0 {
		whole, fraction := body[:dot], body[dot+1:]
		return whole != "" && fraction != "" && len(whole) <= 15 &&
			allDigits(whole) && allDigits(fraction)
	}
	return body != "" && len(body) <= 15 && allDigits(body)
}

// columnName is the Excel name of a column: A, B, … Z, AA, AB, …
func columnName(index int) string {
	name := ""
	for index >= 0 {
		name = string(rune('A'+index%26)) + name
		index = index/26 - 1
	}
	return name
}

// xmlSafe drops the control characters XML does not allow, and keeps tab, line
// feed and carriage return, which a cell may hold.
func xmlSafe(text string) string {
	if !strings.ContainsAny(text, "\x00\x01\x02\x03\x04\x05\x06\x07\x08\x0b\x0c\x0e\x0f\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f") {
		return text
	}
	var safe strings.Builder
	for _, r := range text {
		if r == '\t' || r == '\n' || r == '\r' || r >= 0x20 {
			safe.WriteRune(r)
		}
	}
	return safe.String()
}
