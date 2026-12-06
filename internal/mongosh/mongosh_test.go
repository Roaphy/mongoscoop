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

	out, err := runner(t).Run(ctx, "mongodb://localhost:27018/", "// FAKE_ROWS\nemit(db.c.find().toArray());")
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(out.Rows))
	}
	if out.Rows[1]["name"] != "bo" {
		t.Errorf("second row name = %v", out.Rows[1]["name"])
	}
	if got := strings.Join(out.Columns, ","); got != "name,total,customer.name" {
		t.Errorf("columns = %s", got)
	}
	if len(out.Log) != 1 || out.Log[0] != "read 2 documents" {
		t.Errorf("log = %v", out.Log)
	}
	if out.TextFallback {
		t.Error("a script with rows is not a text fallback")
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
