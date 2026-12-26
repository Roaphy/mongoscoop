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

package mongosh

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestTimeoutStopsMongosh(t *testing.T) {
	service := runner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := service.Run(ctx, "mongodb://localhost/", "// FAKE_SLOW")
	if err == nil {
		t.Fatal("a query past its deadline has to fail")
	}
	if !strings.Contains(err.Error(), "time limit") {
		t.Errorf("error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("the deadline did not stop it: %s", elapsed)
	}
}

func TestParseKeepsTheScriptOutputSeparate(t *testing.T) {
	stdout := strings.Join([]string{
		"connected",
		markerColumns + `["name","total"]`,
		markerRows + `[{"name":"ana","total":12.5}]`,
		"done",
	}, "\n")

	columns, rows, logLines, err := parse(stdout)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(columns, ",") != "name,total" {
		t.Errorf("columns = %v", columns)
	}
	if len(rows) != 1 || rows[0]["name"] != "ana" {
		t.Errorf("rows = %v", rows)
	}
	if len(logLines) != 2 || logLines[0] != "connected" || logLines[1] != "done" {
		t.Errorf("log = %v", logLines)
	}
}

func TestParseReadsObjectsOnePerLine(t *testing.T) {
	_, rows, _, err := parse("{\"a\":1}\n{\"a\":2}\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || fmt.Sprint(rows[1]["a"]) != "2" {
		t.Errorf("rows = %v", rows)
	}
}

func TestParseReadsASingleObject(t *testing.T) {
	_, rows, _, err := parse(`{"total":3}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %v", rows)
	}
}

func TestParseReportsBrokenRows(t *testing.T) {
	_, _, _, err := parse(markerRows + "not json at all")
	if err == nil || !strings.Contains(err.Error(), "cannot read the rows") {
		t.Fatalf("error = %v", err)
	}
}

func TestParseIgnoresEmptyOutput(t *testing.T) {
	columns, rows, logLines, err := parse("\n\n")
	if err != nil || len(columns) != 0 || len(rows) != 0 || len(logLines) != 0 {
		t.Fatalf("columns=%v rows=%v log=%v err=%v", columns, rows, logLines, err)
	}
}
