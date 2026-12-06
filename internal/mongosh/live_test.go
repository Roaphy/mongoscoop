package mongosh_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Roaphy/mongoscoop/internal/export"
	"github.com/Roaphy/mongoscoop/internal/mongosh"
)

// TestLiveServer is the only test that talks to a real MongoDB through the real
// mongosh binary. It is skipped unless MONGOSCOOP_LIVE_URI is set, so the normal
// suite stays hermetic; CI sets it against a throwaway mongo:7 container.
//
//	MONGOSCOOP_LIVE_URI='mongodb://testuser:testpass@localhost:27018/?authSource=admin' \
//	  go test ./internal/mongosh -run TestLiveServer -v
func TestLiveServer(t *testing.T) {
	uri := os.Getenv("MONGOSCOOP_LIVE_URI")
	if strings.TrimSpace(uri) == "" {
		t.Skip("set MONGOSCOOP_LIVE_URI to a MongoDB this test may write to")
	}
	if _, err := exec.LookPath("mongosh"); err != nil {
		t.Skip("mongosh is not installed")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	// BSON types on purpose: they are what a real query returns and what the
	// CSV conversion has to unwrap.
	seed := `
const target = db.getSiblingDB("mongoscoop_test").widgets;
target.drop();
target.insertMany([
  { name: "ana", price: NumberDecimal("1.50"), meta: { region: "eg" }, born: new Date("2026-01-02T00:00:00Z") },
  { name: "bo", price: NumberDecimal("2.25"), meta: { region: "de" } }
]);
emit(target.find({}, { _id: 0 }).sort({ name: 1 }).toArray());
`
	out, err := mongosh.Runner{}.Run(ctx, uri, seed)
	if err != nil {
		t.Fatalf("the live query failed: %v\nstdout: %s\nstderr: %s", err, out.Stdout, out.Stderr)
	}
	if len(out.Rows) != 2 {
		t.Fatalf("rows = %d, want 2 (%v)", len(out.Rows), out.Rows)
	}

	columns := export.Columns(out.Rows, out.Columns)
	if got := strings.Join(columns, ","); got != "name,price,meta.region,born" {
		t.Errorf("columns = %s", got)
	}

	var csv bytes.Buffer
	if err := export.Write(&csv, columns, out.Rows, false); err != nil {
		t.Fatal(err)
	}
	want := "name,price,meta.region,born\nana,1.50,eg,2026-01-02T00:00:00.000Z\nbo,2.25,de,\n"
	if csv.String() != want {
		t.Errorf("csv =\n%q\nwant\n%q", csv.String(), want)
	}

	if _, err := (mongosh.Runner{}).Run(ctx, uri, `db.getSiblingDB("mongoscoop_test").dropDatabase();`); err != nil {
		t.Logf("cleanup: %v", err)
	}
}

// TestLiveDatabases checks the picker's query against the same server.
func TestLiveDatabases(t *testing.T) {
	uri := os.Getenv("MONGOSCOOP_LIVE_URI")
	if strings.TrimSpace(uri) == "" {
		t.Skip("set MONGOSCOOP_LIVE_URI to a MongoDB this test may read")
	}
	if _, err := exec.LookPath("mongosh"); err != nil {
		t.Skip("mongosh is not installed")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	names, err := mongosh.Runner{}.Databases(ctx, uri)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, name := range names {
		if name == "admin" {
			found = true
		}
	}
	if !found {
		t.Errorf("admin is missing from %v", names)
	}
}
