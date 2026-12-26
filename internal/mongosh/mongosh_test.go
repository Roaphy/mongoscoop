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
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Roaphy/mongoscoop/internal/testfake"
)

func TestMain(m *testing.M) {
	if testfake.Enabled() {
		os.Exit(testfake.Main())
	}
	os.Exit(m.Run())
}

func runner(t *testing.T) Runner {
	t.Helper()
	t.Setenv(testfake.ModeEnv, "1")
	return Runner{Bin: os.Args[0]}
}

func TestRunCollectsRows(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// The guard fronts every run now, so the fake mongosh answers the guard
	// marker: one guard row, and no rows from the script itself.
	out, err := runner(t).Run(ctx, "mongodb://localhost:27018/", "// FAKE_ROWS FAKE_GUARD\nemit(db.c.find().toArray());")
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Rows) != 1 || out.Rows[0]["guard"] != "on" {
		t.Fatalf("rows = %v, want the guard to reach the script", out.Rows)
	}
}

func TestRunTextFallback(t *testing.T) {
	out, err := runner(t).Run(context.Background(), "mongodb://localhost/", "// FAKE_TEXT")
	if err != nil {
		t.Fatal(err)
	}
	if !out.TextFallback {
		t.Fatal("expected the text fallback")
	}
	if len(out.Rows) != 2 || out.Rows[0]["output"] != "first line" {
		t.Fatalf("rows = %v", out.Rows)
	}
}

func TestPrintedCSVLinesBecomeCells(t *testing.T) {
	out, err := runner(t).Run(context.Background(), "mongodb://localhost/", "// FAKE_CSV")
	if err != nil {
		t.Fatal(err)
	}
	if !out.TextFallback {
		t.Fatal("expected the text fallback")
	}
	if got := strings.Join(out.Columns, ","); got != "Date_created_at,transaction_id,amount" {
		t.Errorf("columns = %s", got)
	}
	if len(out.Rows) != 2 {
		t.Fatalf("rows = %v", out.Rows)
	}
	if out.Rows[0]["amount"] != "190.00" {
		t.Errorf("first row = %v", out.Rows[0])
	}
	// The quotes around the JSON value keep its commas inside one cell.
	if out.Rows[1]["amount"] != `{"LOGIN":"x","PIN":"y"}` {
		t.Errorf("the JSON cell = %v", out.Rows[1]["amount"])
	}
}

func TestPrintedHeaderBoxIsTrusted(t *testing.T) {
	lines := []string{"ID,#AMOUNT", "1,190.00"}

	// The box is ticked: the first line gives the column names, even when a
	// name holds a character that the guess on its own would refuse.
	columns, rows, ok := splitPrinted(lines, TextHeader)
	if !ok {
		t.Fatal("two lines of numbers have to split")
	}
	if got := strings.Join(columns, ","); got != "ID,#AMOUNT" {
		t.Errorf("columns = %s", got)
	}
	if len(rows) != 1 || rows[0]["#AMOUNT"] != "190.00" {
		t.Errorf("rows = %v", rows)
	}

	// The box is cleared: that same line is a row of data.
	columns, rows, ok = splitPrinted(lines, TextNoHeader)
	if !ok {
		t.Fatal("two lines of text have to split")
	}
	if got := strings.Join(columns, ","); got != "column_1,column_2" {
		t.Errorf("columns = %s", got)
	}
	if len(rows) != 2 || rows[0]["column_1"] != "ID" {
		t.Errorf("rows = %v", rows)
	}
}

// A script that prints only the header leaves the columns and no rows, which is
// better than a CSV with the header line as data.
func TestPrintedHeaderOnlyLineGivesColumns(t *testing.T) {
	columns, rows, ok := splitPrinted([]string{"id,amount"}, TextHeader)
	if !ok {
		t.Fatal("a header line has to split")
	}
	if got := strings.Join(columns, ","); got != "id,amount" {
		t.Errorf("columns = %s", got)
	}
	if len(rows) != 0 {
		t.Errorf("rows = %v", rows)
	}

	// An empty name in the header still gives a column the page can show.
	columns, _, ok = splitPrinted([]string{"id,", "1,2"}, TextHeader)
	if !ok {
		t.Fatal("two lines have to split")
	}
	if got := strings.Join(columns, ","); got != "id,column_2" {
		t.Errorf("columns = %s", got)
	}
}

func TestPrintedNumbersGetColumnNames(t *testing.T) {
	columns, rows, ok := splitPrinted([]string{"1,2,3", "4,5,6"}, TextAuto)
	if !ok {
		t.Fatal("two lines of numbers have to split")
	}
	if got := strings.Join(columns, ","); got != "column_1,column_2,column_3" {
		t.Errorf("columns = %s", got)
	}
	if len(rows) != 2 || rows[0]["column_2"] != "2" {
		t.Errorf("rows = %v", rows)
	}
}

func TestRunBareJSONArray(t *testing.T) {
	out, err := runner(t).Run(context.Background(), "mongodb://localhost/", "// FAKE_JSON")
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(out.Rows))
	}
	if out.Rows[0]["name"] != "cid" {
		t.Errorf("first row = %v", out.Rows[0])
	}
}

func TestRunReportsTheError(t *testing.T) {
	_, err := runner(t).Run(context.Background(), "mongodb://localhost/", "// FAKE_FAIL")
	if err == nil {
		t.Fatal("a failing script has to return an error")
	}
	if !strings.Contains(err.Error(), "Authentication failed") {
		t.Errorf("error = %v", err)
	}
}

func TestRunMissingBinary(t *testing.T) {
	_, err := Runner{Bin: "definitely-not-mongosh-here"}.Run(context.Background(), "mongodb://localhost/", "emit([]);")
	if err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("error = %v", err)
	}
}

// A JSON null from the server is an empty list, so the page reads an array and
// not a missing value.
func TestDatabasesNullBecomesEmptyList(t *testing.T) {
	service := runner(t)
	t.Setenv("FAKE_DB_NULL", "1")
	names, err := service.Databases(context.Background(), "mongodb://localhost/")
	if err != nil {
		t.Fatal(err)
	}
	if names == nil {
		t.Fatal("a null list came back as nil, so the answer would say null")
	}
	if len(names) != 0 {
		t.Errorf("names = %v, want an empty list", names)
	}
}

// The password is hidden even when it holds a slash, which must not look like
// the start of the path.
func TestRedactCredentialsHandlesSlashInPassword(t *testing.T) {
	line := "failed for mongodb://user:pa/ss@10.0.0.5:27017/sales"
	got := redactCredentials(line)
	if strings.Contains(got, "pa/ss") {
		t.Errorf("redactCredentials = %q, still holds the password", got)
	}
	if !strings.Contains(got, "10.0.0.5:27017") {
		t.Errorf("redactCredentials = %q, lost the address", got)
	}
}

func TestPingAndDatabases(t *testing.T) {
	service := runner(t)
	answer, err := service.Ping(context.Background(), "mongodb://localhost/")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(answer, "8.0.4") {
		t.Errorf("ping answer = %q", answer)
	}

	names, err := service.Databases(context.Background(), "mongodb://localhost/")
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 3 || names[0] != "admin" {
		t.Errorf("databases = %v", names)
	}
}

func TestTimeout(t *testing.T) {
	t.Setenv(testfake.ModeEnv, "1")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Runner{Bin: os.Args[0]}.Run(ctx, "mongodb://localhost/", "emit([]);")
	if err == nil {
		t.Fatal("a cancelled run has to fail")
	}
}

func TestTimeoutNamesTheServer(t *testing.T) {
	t.Setenv(testfake.ModeEnv, "1")
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	_, err := Runner{Bin: os.Args[0]}.Run(ctx, "mongodb://testuser:s3cret@10.0.0.5:27017/sales", "// FAKE_SLOW")
	if err == nil {
		t.Fatal("a timed out run has to fail")
	}
	if !strings.Contains(err.Error(), "10.0.0.5:27017") {
		t.Errorf("error = %v, want the server address", err)
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error leaks the password: %v", err)
	}
}

func TestErrorNamesTheServerWithoutCredentials(t *testing.T) {
	_, err := runner(t).Run(context.Background(), "mongodb://testuser:s3cret@db.example:27017/sales", "// FAKE_FAIL")
	if err == nil {
		t.Fatal("a failing script has to return an error")
	}
	if !strings.Contains(err.Error(), "db.example:27017") {
		t.Errorf("error = %v, want the server address", err)
	}
	if !strings.Contains(err.Error(), "Authentication failed") {
		t.Errorf("error = %v, want mongosh's message", err)
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error leaks the password: %v", err)
	}
}

func TestFirstErrorLineSkipsThePreamble(t *testing.T) {
	stderr := "Current Mongosh Log ID: abc\nConnecting to: mongodb://10.0.0.5:27017/\nMongoServerSelectionError: Socket 'connect' timed out after 30001ms\n"
	if got := firstErrorLine(stderr, ""); !strings.Contains(got, "MongoServerSelectionError") {
		t.Errorf("firstErrorLine = %q, want the server selection error", got)
	}
}

func TestFirstErrorLineDoesNotLeakTheConnectionString(t *testing.T) {
	stderr := "Current Mongosh Log ID: abc\nConnecting to: mongodb://testuser:s3cret@10.0.0.5:27017/\n"
	if got := firstErrorLine(stderr, ""); got != "" {
		t.Errorf("firstErrorLine = %q, want no preamble", got)
	}
}

func TestFirstErrorLineRedactsCredentials(t *testing.T) {
	stderr := "MongoServerError: failed for mongodb://testuser:s3cret@10.0.0.5:27017/\n"
	got := firstErrorLine(stderr, "")
	if strings.Contains(got, "s3cret") {
		t.Errorf("firstErrorLine = %q, leaks the password", got)
	}
	if !strings.Contains(got, "10.0.0.5:27017") {
		t.Errorf("firstErrorLine = %q, want the address", got)
	}
}

// Every run goes through the guard now, asked for or not, so the fake
// mongosh (which answers the guard marker) must see it even from a plain
// runner that never set ReadOnly.
func TestReadOnlyGuardReachesScript(t *testing.T) {
	for _, r := range []Runner{runner(t), {Bin: os.Args[0], ReadOnly: true}} {
		out, err := r.Run(context.Background(), "mongodb://localhost/", "// FAKE_ROWS FAKE_GUARD")
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Rows) != 1 || out.Rows[0]["guard"] != "on" {
			t.Fatalf("rows = %v, want the guard to reach the script", out.Rows)
		}
	}
}
