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

// Package export turns the rows mongosh returned into a CSV a business user can
// open in Excel: nested documents become dotted columns, arrays and anything
// else structured stay one cell of JSON, and BSON wrappers ($oid, $date,
// $numberDecimal) become the plain value.
package export

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
)

const maxDepth = 8

// Cell is one value as it goes into a CSV cell.
func Cell(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case json.Number:
		return typed.String()
	case bool:
		if typed {
			return "true"
		}
		return "false"
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(typed), 'f', -1, 64)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case map[string]any, []any:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return fmt.Sprint(typed)
		}
		return string(encoded)
	default:
		return fmt.Sprint(typed)
	}
}

// Row flattens one document into dotted keys.
func Row(doc map[string]any) map[string]string {
	out := make(map[string]string, len(doc))
	for key, value := range doc {
		flatten(key, value, out, 0)
	}
	return out
}

func flatten(prefix string, value any, out map[string]string, depth int) {
	value = unwrap(value)

	switch typed := value.(type) {
	case map[string]any:
		if depth >= maxDepth || len(typed) == 0 {
			out[prefix] = Cell(typed)
			return
		}
		for key, inner := range typed {
			flatten(prefix+"."+key, inner, out, depth+1)
		}
	case []any:
		out[prefix] = Cell(typed)
	default:
		out[prefix] = Cell(value)
	}
}

// unwrap turns mongosh's {$oid: "..."} style wrappers back into plain values.
func unwrap(value any) any {
	object, ok := value.(map[string]any)
	if !ok || len(object) != 1 {
		return value
	}
	var key string
	var inner any
	for k, v := range object {
		key, inner = k, v
	}
	switch key {
	case "$oid", "$numberDecimal", "$numberLong", "$numberInt", "$numberDouble", "$number", "$binary", "$timestamp", "$ts", "$uuid", "$symbol", "$key":
		return Cell(unwrap(inner))
	case "$date":
		return dateCell(unwrap(inner))
	default:
		return value
	}
}

// dateCell keeps a readable timestamp: a millisecond count becomes UTC ISO, an
// ISO string is left alone.
func dateCell(value any) string {
	text := Cell(value)
	if text == "" {
		return ""
	}
	if millis, err := strconv.ParseInt(text, 10, 64); err == nil {
		return time.UnixMilli(millis).UTC().Format("2006-01-02T15:04:05.000Z")
	}
	return text
}

// Columns is the header line: the order the script produced first, then
// whatever else turned up, alphabetically. Nested documents keep their parent's
// position with their sub-columns grouped under it.
func Columns(rows []map[string]any, hint []string) []string {
	union := map[string]bool{}
	for _, row := range rows {
		for key := range Row(row) {
			union[key] = true
		}
	}
	return ColumnsFromKeys(union, hint)
}

// ColumnsFromKeys is Columns for callers that collected the flattened keys
// without keeping every row, such as the streaming export path.
func ColumnsFromKeys(union map[string]bool, hint []string) []string {
	// A run with no rows still hands the page a list, not a missing value:
	// the page reads its length.
	order := make([]string, 0, len(hint)+len(union))
	seen := map[string]bool{}
	add := func(key string) {
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		order = append(order, key)
	}

	for _, parent := range hint {
		var children []string
		for key := range union {
			if key == parent || strings.HasPrefix(key, parent+".") {
				children = append(children, key)
			}
		}
		sort.Strings(children)
		if len(children) == 0 {
			// hinted but empty in every row: still worth a column
			add(parent)
			continue
		}
		for _, child := range children {
			add(child)
		}
	}

	rest := make([]string, 0, len(union))
	for key := range union {
		if !seen[key] {
			rest = append(rest, key)
		}
	}
	sort.Strings(rest)
	for _, key := range rest {
		add(key)
	}
	return order
}

// Records is the CSV body as strings, for the preview table in the browser.
// limit of 0 means everything.
func Records(rows []map[string]any, columns []string, limit int) [][]string {
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([][]string, 0, len(rows))
	for _, row := range rows {
		flat := Row(row)
		line := make([]string, len(columns))
		for i, column := range columns {
			line[i] = flat[column]
		}
		out = append(out, line)
	}
	return out
}

// Write writes the whole CSV. excel puts a UTF-8 byte order mark in front, which
// is what makes Excel open accented text correctly on Windows, and keeps a code
// like 007 from becoming the number 7.
func Write(w io.Writer, columns []string, rows []map[string]any, excel bool) error {
	if excel {
		if _, err := io.WriteString(w, "\ufeff"); err != nil {
			return err
		}
	}
	writer := csv.NewWriter(w)
	header := make([]string, len(columns))
	for i, column := range columns {
		cell := csvSafe(column)
		if excel {
			cell = excelText(cell)
		}
		header[i] = cell
	}
	if err := writer.Write(header); err != nil {
		return err
	}
	record := make([]string, len(columns))
	for _, row := range rows {
		flat := Row(row)
		for i, column := range columns {
			cell := csvSafe(flat[column])
			if excel {
				cell = excelText(cell)
			}
			record[i] = cell
		}
		if err := writer.Write(record); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

// NextRow returns the next canonical row, or ok=false at the end. A streaming
// writer asks for one row at a time so the full row set never sits in memory.
type NextRow func() (row map[string]any, ok bool, err error)

// StreamCSV writes CSV rows through a buffered writer as they arrive.
func StreamCSV(w io.Writer, columns []string, next NextRow, excel bool) error {
	if excel {
		if _, err := io.WriteString(w, "\ufeff"); err != nil {
			return err
		}
	}
	writer := csv.NewWriter(w)
	header := make([]string, len(columns))
	for i, column := range columns {
		cell := csvSafe(column)
		if excel {
			cell = excelText(cell)
		}
		header[i] = cell
	}
	if err := writer.Write(header); err != nil {
		return err
	}
	record := make([]string, len(columns))
	for {
		row, ok, err := next()
		if err != nil {
			return err
		}
		if !ok {
			break
		}
		flat := Row(row)
		for i, column := range columns {
			cell := csvSafe(flat[column])
			if excel {
				cell = excelText(cell)
			}
			record[i] = cell
		}
		if err := writer.Write(record); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

// csvSafe stops a spreadsheet from reading a value as a formula. A cell that
// starts with =, @, a tab or a return, or with + or - and is not a number, is
// written with a leading apostrophe: Excel shows the text, runs nothing, and
// keeps every character. A number such as -5 stays a number.
func csvSafe(cell string) string {
	if cell == "" {
		return cell
	}
	switch cell[0] {
	case '=', '@', '\t', '\r':
		return "'" + cell
	case '+', '-':
		if isDecimal(cell[1:]) {
			return cell
		}
		return "'" + cell
	}
	return cell
}

// isDecimal reports a plain number: digits, with at most one dot.
func isDecimal(text string) bool {
	if text == "" {
		return false
	}
	dot := false
	for _, r := range text {
		switch {
		case r >= '0' && r <= '9':
		case r == '.' && !dot:
			dot = true
		default:
			return false
		}
	}
	return true
}

// excelText stops Excel from changing a value it reads as a number. A cell
// holding 007 is opened as 7, and a cell holding 13200001620261100021 is opened
// as 1.32E+19 with the last digits lost. In the Excel-friendly file both are
// written as ="007" and ="13200001620261100021", which Excel shows as the text
// with every digit. A plain number such as 0.5, or any other value, is left
// alone, and a plain CSV keeps the raw value for the next tool.
func excelText(cell string) string {
	if !leadingZero(cell) && !longDigits(cell) {
		return cell
	}
	return `="` + strings.ReplaceAll(cell, `"`, `""`) + `"`
}

// longDigits reports a whole number of more than 15 digits, like a long
// transaction number. Excel keeps only 15 digits and shows the rest as an
// exponent, so such a value is written as text.
func longDigits(cell string) bool {
	return len(cell) > 15 && allDigits(cell)
}

// leadingZero reports a value Excel would read as a number and so lose a zero
// from: the part before the dot starts with 0 and has a second digit, like 007,
// 0042 or 007.5. A plain decimal such as 0.5 has no spare zero, so it is left
// as a number that Excel can sum.
func leadingZero(cell string) bool {
	whole, fraction := cell, ""
	if dot := strings.IndexByte(cell, '.'); dot >= 0 {
		whole, fraction = cell[:dot], cell[dot+1:]
		if fraction == "" || !allDigits(fraction) {
			return false
		}
	}
	return len(whole) > 1 && whole[0] == '0' && allDigits(whole)
}

func allDigits(text string) bool {
	for _, digit := range text {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}
