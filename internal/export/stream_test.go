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
	"errors"
	"io"
	"testing"
)

func rowsSeq(rows []map[string]any) NextRow {
	i := 0
	return func() (map[string]any, bool, error) {
		if i >= len(rows) {
			return nil, false, nil
		}
		row := rows[i]
		i++
		return row, true, nil
	}
}

func TestStreamCSVMatchesWrite(t *testing.T) {
	columns := []string{"name", "total", "code"}
	rows := []map[string]any{
		{"name": "ana", "total": "12.5", "code": "007"},
		{"name": "bo", "total": "21", "code": "=CMD()"},
	}
	var want, got bytes.Buffer
	if err := Write(&want, columns, rows, true); err != nil {
		t.Fatal(err)
	}
	if err := StreamCSV(&got, columns, rowsSeq(rows), true); err != nil {
		t.Fatal(err)
	}
	if want.String() != got.String() {
		t.Fatalf("StreamCSV differs:\nwant %q\ngot  %q", want.String(), got.String())
	}
}

func TestStreamXLSXWritesZipAndStopsOnIteratorError(t *testing.T) {
	columns := []string{"name", "amount", "code"}
	rows := []map[string]any{
		{"name": "ana", "amount": "12.5", "code": "007"},
		{"name": "bo", "amount": "7", "code": "0042"},
	}
	var out bytes.Buffer
	if err := StreamXLSX(&out, columns, rowsSeq(rows)); err != nil {
		t.Fatal(err)
	}
	sheet := sheetXML(t, out.Bytes())
	for _, want := range []string{
		`<t xml:space="preserve">name</t>`,
		`<t xml:space="preserve">007</t>`,
		`<t xml:space="preserve">0042</t>`,
		`<c r="B2"><v>12.5</v></c>`,
	} {
		if !bytes.Contains([]byte(sheet), []byte(want)) {
			t.Errorf("streamed XLSX sheet lacks %s: %s", want, sheet)
		}
	}

	boom := errors.New("write failed")
	err := StreamCSV(io.Discard, columns, func() (map[string]any, bool, error) {
		return nil, false, boom
	}, false)
	if !errors.Is(err, boom) {
		t.Fatalf("StreamCSV did not return the iterator error: %v", err)
	}
	err = StreamXLSX(io.Discard, columns, func() (map[string]any, bool, error) {
		return nil, false, boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("StreamXLSX did not return the iterator error: %v", err)
	}
}
