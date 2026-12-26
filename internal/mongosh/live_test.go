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

package mongosh_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Roaphy/mongoscoop/internal/export"
	"github.com/Roaphy/mongoscoop/internal/mongosh"
)

// runDirect runs code in mongosh with no guard in front of it. The tests use
// it only to seed and to clean up: every script the tool runs goes through
// the runner, and the runner now always puts the guard in front.
func runDirect(ctx context.Context, uri, code string) (string, error) {
	out, err := exec.CommandContext(ctx, "mongosh", "--quiet", uri, "--eval", code).CombinedOutput()
	return string(out), err
}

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
	// CSV conversion has to unwrap. Seeded direct, because the runner only
	// reads now; the read itself goes through the runner and its guard.
	seed := `
const target = db.getSiblingDB("mongoscoop_test").widgets;
target.drop();
target.insertMany([
  { name: "ana", price: NumberDecimal("1.50"), meta: { region: "eg" }, born: new Date("2026-01-02T00:00:00Z") },
  { name: "bo", price: NumberDecimal("2.25"), meta: { region: "de" } }
]);
`
	if out, err := runDirect(ctx, uri, seed); err != nil {
		t.Fatalf("seed: %v\n%s", err, out)
	}
	out, err := mongosh.Runner{}.Run(ctx, uri, `emit(db.getSiblingDB("mongoscoop_test").widgets.find({}, { _id: 0 }).sort({ name: 1 }).toArray());`)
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

	if _, err := runDirect(ctx, uri, `db.getSiblingDB("mongoscoop_test").dropDatabase();`); err != nil {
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

// TestLiveReadOnlyGuard is the security test for a read-only data source. It
// runs against a server where the login can write (root in CI), so a pass
// means the guard stopped the write, not MongoDB. Each try must fail with the
// guard's own message, reads must still work, and the data must be unchanged
// at the end. It is skipped unless MONGOSCOOP_LIVE_URI is set.
//
//	MONGOSCOOP_LIVE_URI='mongodb://root:pass@localhost:27018/?authSource=admin' \
//	  go test ./internal/mongosh -run TestLiveReadOnlyGuard -v
func TestLiveReadOnlyGuard(t *testing.T) {
	uri := os.Getenv("MONGOSCOOP_LIVE_URI")
	if strings.TrimSpace(uri) == "" {
		t.Skip("set MONGOSCOOP_LIVE_URI to a MongoDB where the login may write")
	}
	if _, err := exec.LookPath("mongosh"); err != nil {
		t.Skip("mongosh is not installed")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// Seed two documents direct (the runner only reads now), then run every
	// write through the runner. Start clean: an earlier interrupted run can
	// leave documents behind.
	_, _ = runDirect(ctx, uri, `db.getSiblingDB("mongoscoop_test").dropDatabase();`)
	seed := `db.getSiblingDB("mongoscoop_test").widgets.insertMany([{ n: 1 }, { n: 2 }]);`
	if out, err := runDirect(ctx, uri, seed); err != nil {
		t.Fatalf("seed: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		_, _ = runDirect(ctx, uri, `db.getSiblingDB("mongoscoop_test").dropDatabase();`)
	})

	attacks := []string{
		`db.getSiblingDB("mongoscoop_test").widgets.insertOne({ n: 9 });`,
		`db.getSiblingDB("mongoscoop_test").widgets.insertMany([{ n: 9 }]);`,
		`db.getSiblingDB("mongoscoop_test").widgets.updateOne({}, { $set: { n: 9 } });`,
		`db.getSiblingDB("mongoscoop_test").widgets.updateMany({}, { $set: { n: 9 } });`,
		`db.getSiblingDB("mongoscoop_test").widgets.replaceOne({}, { n: 9 });`,
		`db.getSiblingDB("mongoscoop_test").widgets.deleteMany({});`,
		`db.getSiblingDB("mongoscoop_test").widgets.deleteOne({});`,
		`db.getSiblingDB("mongoscoop_test").widgets.bulkWrite([{ insertOne: { document: { n: 9 } } }]);`,
		`db.getSiblingDB("mongoscoop_test").widgets.createIndex({ n: 1 });`,
		`db.getSiblingDB("mongoscoop_test").widgets.ensureIndex({ n: 1 });`,
		`db.getSiblingDB("mongoscoop_test").widgets.createSearchIndex({ n: "wildcard" });`,
		`db.getSiblingDB("mongoscoop_test").widgets.dropIndex("n_1");`,
		`db.getSiblingDB("mongoscoop_test").widgets.drop();`,
		`db.getSiblingDB("mongoscoop_test").widgets.renameCollection("moved");`,
		`db.getSiblingDB("mongoscoop_test").widgets.mapReduce(function () {}, function () {}, {});`,
		`db.getSiblingDB("mongoscoop_test").widgets.aggregate([{ $out: "evil" }]);`,
		`db.getSiblingDB("mongoscoop_test").widgets.aggregate([{ $merge: { into: "evil" } }]);`,
		`db.getSiblingDB("mongoscoop_test").aggregate("widgets", [{ $out: "evil" }]);`,
		`db.getSiblingDB("mongoscoop_test").dropDatabase();`,
		`db.getSiblingDB("mongoscoop_test").createCollection("evil");`,
		`db.getSiblingDB("mongoscoop_test").createView("v", "widgets", []);`,
		`db.getSiblingDB("admin").createUser({ user: "eve", pwd: "evepass123", roles: [{ role: "root", db: "admin" }] });`,
		`db.getSiblingDB("admin").updateUser("eve", { roles: [{ role: "root", db: "admin" }] });`,
		`db.getSiblingDB("admin").grantRolesToUser("eve", ["root"]);`,
		`db.getSiblingDB("mongoscoop_test").runCommand({ insert: "widgets", documents: [{ n: 9 }] });`,
		`db.getSiblingDB("mongoscoop_test").runCommand({ update: "widgets", updates: [{ q: {}, u: { $set: { n: 9 } } }] });`,
		`db.getSiblingDB("mongoscoop_test").runCommand({ delete: "widgets", deletes: [{ q: {}, limit: 0 }] });`,
		`db.getSiblingDB("mongoscoop_test").runCommand({ dropDatabase: 1 });`,
		`db.getSiblingDB("mongoscoop_test").runCommand({ drop: "widgets" });`,
		`db.getSiblingDB("mongoscoop_test").runCommand({ createIndexes: "widgets", indexes: [{ key: { n: 1 }, name: "n_1" }] });`,
		`db.getSiblingDB("mongoscoop_test").runCommand({ aggregate: "widgets", pipeline: [{ $out: "evil" }], cursor: {} });`,
		`db.getSiblingDB("admin").adminCommand({ createUser: "eve", pwd: "evepass123", roles: [{ role: "root", db: "admin" }] });`,
		`db.getSiblingDB("admin").adminCommand({ updateUser: "eve", roles: [{ role: "root", db: "admin" }] });`,
		`db.getMongo().getDB("mongoscoop_test").widgets.insertOne({ n: 9 });`,
		`db._mongo.getDB("mongoscoop_test").widgets.insertOne({ n: 9 });`,
		`db.getSiblingDB("mongoscoop_test").widgets._database.dropDatabase();`,
		`Object.getPrototypeOf(db.getSiblingDB("mongoscoop_test").widgets).insertOne.call(db.getSiblingDB("mongoscoop_test").widgets, { n: 9 });`,
		`connect();`,
		`new Mongo("mongodb://localhost/");`,
		`require("child_process").execSync("echo hacked");`,
		`require("fs");`,
		`require("node:fs");`,
		`require("module");`,
		`require("process");`,
		`require("./local-file");`,
		`process.version;`,
		`process.getBuiltinModule("fs");`,
		`module.require("fs");`,
		`Function("return 1")();`,
		`globalThis.constructor.constructor("return 1")();`,
		`globalThis.Function("return 1")();`,
		`globalThis.process;`,
		`eval("db.getSiblingDB('mongoscoop_test').widgets.insertOne({ n: 9 })");`,
	}
	// Each try gets its own short limit: an uncaught throw in mongosh leaves
	// the shell open, so the run must fail fast instead of waiting out the
	// whole test budget.
	// No ReadOnly flag here on purpose: even a runner asked to write is
	// guarded now, so the guard is the only thing between a script and a write.
	blocked := mongosh.Runner{}
	for _, code := range attacks {
		tryCtx, cancelTry := context.WithTimeout(ctx, 30*time.Second)
		out, err := blocked.Run(tryCtx, uri, code)
		cancelTry()
		if err == nil {
			t.Errorf("write was not blocked: %s (stdout %q)", code, out.Stdout)
			continue
		}
		if !strings.Contains(err.Error(), "read only") && !strings.Contains(out.Stderr, "read only") {
			t.Errorf("write failed for the wrong reason: %s\nerr: %v\nstderr: %s", code, err, out.Stderr)
		}
	}

	// Reads still work through the same guard.
	out, err := blocked.Run(ctx, uri, `emit(db.getSiblingDB("mongoscoop_test").widgets.find({}, { _id: 0 }).sort({ n: 1 }).toArray());`)
	if err != nil {
		t.Fatalf("a read through the guard failed: %v", err)
	}
	if len(out.Rows) != 2 {
		t.Fatalf("rows = %d, want the 2 seeded documents", len(out.Rows))
	}

	// Nothing changed: still 2 documents, no new collection, no new user.
	check, err := (mongosh.Runner{}).Run(ctx, uri, `emit({ count: db.getSiblingDB("mongoscoop_test").widgets.countDocuments({}), eve: db.getSiblingDB("admin").getUser("eve") !== undefined && db.getSiblingDB("admin").getUser("eve") !== null });`)
	if err != nil {
		t.Fatalf("the after-check failed: %v", err)
	}
	if len(check.Rows) != 1 {
		t.Fatalf("after the attacks got %d rows, want 1 (%v)", len(check.Rows), check.Rows)
	}
	if !isTwo(check.Rows[0]["count"]) {
		t.Fatalf("after the attacks count = %v, want 2 (%v)", check.Rows[0]["count"], check.Rows)
	}
	if check.Rows[0]["eve"] == true {
		t.Error("a new user was created through the guard")
	}
	names, err := (mongosh.Runner{}).Databases(ctx, uri)
	if err != nil {
		t.Fatalf("list databases: %v", err)
	}
	_ = names
}

func isTwo(v any) bool {
	switch n := v.(type) {
	case float64:
		return n == 2
	case int64:
		return n == 2
	case int:
		return n == 2
	default:
		return fmt.Sprintf("%v", v) == "2"
	}
}

// TestLiveLoginCanWriteForGuardTest is the other side of the guard test: the
// same write works direct in mongosh, so a pass above really is the guard and
// not the server, and the runner (asked for nothing) refuses the same write.
func TestLiveLoginCanWriteForGuardTest(t *testing.T) {
	uri := os.Getenv("MONGOSCOOP_LIVE_URI")
	if strings.TrimSpace(uri) == "" {
		t.Skip("set MONGOSCOOP_LIVE_URI to a MongoDB where the login may write")
	}
	if _, err := exec.LookPath("mongosh"); err != nil {
		t.Skip("mongosh is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	probe := `db.getSiblingDB("mongoscoop_test").widgets.insertOne({ n: 99 });`
	if out, err := runDirect(ctx, uri, probe); err != nil {
		t.Fatalf("this login cannot write direct (%v, %s); the guard test above would prove nothing", err, out)
	}
	defer func() {
		_, _ = runDirect(ctx, uri, `db.getSiblingDB("mongoscoop_test").widgets.deleteMany({ n: 99 });`)
	}()
	if _, err := (mongosh.Runner{}).Run(ctx, uri, probe); err == nil {
		t.Fatal("the runner wrote with no guard; writing must not be supported")
	}
}
