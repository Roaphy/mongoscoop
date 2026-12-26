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
	"bytes"
	"strings"
	"testing"
)

func TestDeepNestingStopsAtACell(t *testing.T) {
	doc := map[string]any{"top": "yes"}
	current := doc
	for i := 0; i < 12; i++ {
		next := map[string]any{"level": i}
		current["child"] = next
		current = next
	}

	flat := Row(doc)
	if flat["top"] != "yes" {
		t.Errorf("top = %q", flat["top"])
	}
	deepest := 0
	for key := range flat {
		if depth := strings.Count(key, "."); depth > deepest {
			deepest = depth
		}
	}
	if deepest > maxDepth {
		t.Errorf("a column %d levels deep: the cap is %d", deepest, maxDepth)
	}
	// the value that hits the cap is a JSON cell, not a dropped branch
	found := false
	for key, value := range flat {
		if strings.HasPrefix(value, "{") && strings.Contains(key, "child") {
			found = true
		}
	}
	if !found {
		t.Errorf("the capped branch is gone: %v", flat)
	}
}

func TestBigNumbersKeepEveryDigit(t *testing.T) {
	doc := row(t, `{"id":{"$numberLong":"9007199254740993"},"exact":{"$numberDecimal":"1.10"}}`)
	flat := Row(doc)
	if flat["id"] != "9007199254740993" {
		t.Errorf("id = %q", flat["id"])
	}
	if flat["exact"] != "1.10" {
		t.Errorf("exact = %q", flat["exact"])
	}
}

func TestColumnsAreUnique(t *testing.T) {
	rows := []map[string]any{row(t, `{"a":1,"b":2}`)}
	got := Columns(rows, []string{"a", "a", "a"})
	if strings.Join(got, ",") != "a,b" {
		t.Errorf("columns = %v", got)
	}
}

// A query that matches nothing still gives the page a list to read, so the
// browser does not meet a missing value where it expects columns.
func TestNoRowsGivesAnEmptyList(t *testing.T) {
	got := Columns(nil, nil)
	if got == nil {
		t.Fatal("columns = nil, want an empty list")
	}
	if len(got) != 0 {
		t.Errorf("columns = %v, want none", got)
	}
	if records := Records(nil, got, 100); records == nil {
		t.Error("rows = nil, want an empty list")
	}
}

func TestEmptyResultStillHasAHeader(t *testing.T) {
	var out bytes.Buffer
	if err := Write(&out, []string{"month", "total"}, nil, false); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "month,total\n" {
		t.Errorf("csv = %q", got)
	}
}

func TestArrayOfObjectsStaysOneCell(t *testing.T) {
	flat := Row(row(t, `{"lines":[{"sku":"a","qty":1},{"sku":"b","qty":2}]}`))
	want := `[{"qty":1,"sku":"a"},{"qty":2,"sku":"b"}]`
	if flat["lines"] != want {
		t.Errorf("lines = %q, want %q", flat["lines"], want)
	}
}

func TestMultilineValuesSurviveCSV(t *testing.T) {
	rows := []map[string]any{row(t, `{"note":"line one\nline two"}`)}
	var out bytes.Buffer
	if err := Write(&out, []string{"note"}, rows, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"line one`+"\n"+`line two"`) {
		t.Errorf("csv = %q", out.String())
	}
	records := Records(rows, []string{"note"}, 0)
	if len(records) != 1 || records[0][0] != "line one\nline two" {
		t.Errorf("records = %v", records)
	}
}
