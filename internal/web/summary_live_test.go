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

package web

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Roaphy/mongoscoop/internal/export"
	"github.com/Roaphy/mongoscoop/internal/mongosh"
)

// TestSummaryLiveMongoDB runs the generated scripts through the real mongosh
// against a live MongoDB. Set MONGOSCOOP_LIVE_URI to a database the test may
// seed in a temporary database. It is skipped in the normal unit test run.
func TestSummaryLiveMongoDB(t *testing.T) {
	uri := strings.TrimSpace(os.Getenv("MONGOSCOOP_LIVE_URI"))
	if uri == "" {
		t.Skip("set MONGOSCOOP_LIVE_URI to run the live MongoDB summary test")
	}
	bin := strings.TrimSpace(os.Getenv("MONGOSCOOP_LIVE_MONGOSH"))
	if bin == "" {
		bin = "mongosh"
	}
	if _, err := exec.LookPath(bin); err != nil && !filepath.IsAbs(bin) {
		t.Fatalf("mongosh binary %q not found: %v", bin, err)
	}
	database := fmt.Sprintf("mongoscoop_summary_live_%d", time.Now().UnixNano())

	runLiveScript(t, bin, fmt.Sprintf(`
const target = connect(%s);
const c = target.getSiblingDB(%s).orders;
c.drop();
c.insertMany([
  { status: "paid", total: NumberInt(10), created_at: ISODate("2026-01-01T23:30:00Z") },
  { status: "paid", total: NumberLong("20"), created_at: ISODate("2026-01-02T00:30:00Z") },
  { status: "paid", total: Decimal128("7.5"), created_at: ISODate("2026-01-04T12:00:00Z") },
  { status: "paid", total: null, created_at: ISODate("2026-01-05T01:00:00Z") },
  { status: "paid" },
  { status: "new", total: NumberInt(5), created_at: ISODate("2026-01-06T10:00:00Z") },
  { status: null, total: Double(2.5), created_at: ISODate("2026-01-07T10:00:00Z") },
  { total: NumberInt(4), created_at: ISODate("2026-02-01T10:00:00Z") }
]);
print("seeded=" + c.countDocuments({}) + " version=" + target.version());
`, summaryJSString(uri), summaryJSString(database)))
	t.Cleanup(func() {
		runLiveScript(t, bin, fmt.Sprintf(`
const target = connect(%s);
target.getSiblingDB(%s).dropDatabase();
`, summaryJSString(uri), summaryJSString(database)))
	})

	run := func(t *testing.T, spec summarySpec) (*mongosh.Output, string) {
		t.Helper()
		spec.Database = database
		spec.Collection = "orders"
		plan, err := buildSummary(spec)
		if err != nil {
			t.Fatalf("buildSummary: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		out, err := mongosh.Runner{Bin: bin}.Run(ctx, uri, plan.Script)
		if err != nil {
			t.Fatalf("live summary failed: %v\nscript:\n%s", err, plan.Script)
		}
		return out, plan.Script
	}

	// Counts and every numeric metric, including null and missing values.
	metricsSpec := summarySpec{
		Groups: []summaryGroup{{Path: "status", Kind: "choice"}},
		Metrics: []summaryMetric{
			{Op: "count"},
			{Op: "sum", Path: "total", Kind: "number"},
			{Op: "avg", Path: "total", Kind: "number"},
			{Op: "min", Path: "total", Kind: "number"},
			{Op: "max", Path: "total", Kind: "number"},
		},
		Sort:  []summarySort{{Key: "status", Dir: 1}},
		Limit: 100,
	}
	out, script := run(t, metricsSpec)
	keys := []string{"status", "count", "sum_total", "avg_total", "min_total", "max_total"}
	rows := export.Records(out.Rows, keys, 0)
	byGroup := map[string][]string{}
	for _, row := range rows {
		byGroup[row[0]] = row
	}
	if len(rows) != 3 {
		t.Fatalf("grouped rows = %v, want paid, new and the missing/null group\nscript:\n%s", rows, script)
	}
	checkLiveCount(t, byGroup["paid"], 5, "paid")
	checkLiveNumber(t, byGroup["paid"], 2, "sum", 37.5)
	checkLiveNumber(t, byGroup["paid"], 3, "avg", 12.5)
	checkLiveNumber(t, byGroup["paid"], 4, "min", 7.5)
	checkLiveNumber(t, byGroup["paid"], 5, "max", 20)
	checkLiveCount(t, byGroup["new"], 1, "new")
	checkLiveNumber(t, byGroup["new"], 2, "sum", 5)
	// status null and status missing become one group, like MongoDB grouping.
	checkLiveCount(t, byGroup[""], 2, "missing/null status")
	checkLiveNumber(t, byGroup[""], 2, "sum", 6.5)
	checkLiveNumber(t, byGroup[""], 3, "avg", 3.25)
	checkLiveNumber(t, byGroup[""], 4, "min", 2.5)
	checkLiveNumber(t, byGroup[""], 5, "max", 4)

	// UTC day, Monday-based week, and month buckets, with the missing date in
	// its own null group.
	dateCases := []struct {
		bucket string
		want   map[string]string
	}{
		{"day", map[string]string{
			"2026-01-01T00:00:00.000Z": "1",
			"2026-01-02T00:00:00.000Z": "1",
			"2026-01-04T00:00:00.000Z": "1",
			"2026-01-05T00:00:00.000Z": "1",
			"":                         "1",
		}},
		{"week", map[string]string{
			"2025-12-29T00:00:00.000Z": "3",
			"2026-01-05T00:00:00.000Z": "1",
			"":                         "1",
		}},
		{"month", map[string]string{
			"2026-01-01T00:00:00.000Z": "4",
			"":                         "1",
		}},
	}
	for _, tc := range dateCases {
		t.Run("bucket_"+tc.bucket, func(t *testing.T) {
			spec := summarySpec{
				Groups: []summaryGroup{
					{Path: "status", Kind: "choice"},
					{Path: "created_at", Kind: "date", Bucket: tc.bucket},
				},
				Metrics: []summaryMetric{{Op: "count"}},
				Filters: []summaryFilter{{Path: "status", Kind: "choice", Operator: "is", Value: "paid"}},
				Sort:    []summarySort{{Key: "created_at_" + tc.bucket, Dir: 1}},
				Limit:   100,
			}
			got, dateScript := run(t, spec)
			gotRows := export.Records(got.Rows, []string{"status", "created_at_" + tc.bucket, "count"}, 0)
			counts := map[string]string{}
			for _, row := range gotRows {
				if row[0] != "paid" {
					t.Errorf("status group = %q, want paid\nscript:\n%s", row[0], dateScript)
				}
				counts[row[1]] = row[2]
			}
			for bucket, want := range tc.want {
				if counts[bucket] != want {
					t.Errorf("bucket %q count = %q, want %q; all = %v\nscript:\n%s", bucket, counts[bucket], want, counts, dateScript)
				}
			}
			if len(counts) != len(tc.want) {
				t.Errorf("bucket counts = %v, want %v\nscript:\n%s", counts, tc.want, dateScript)
			}
		})
	}

	// A reused Search condition becomes the optional $match.
	filterSpec := summarySpec{
		Groups:  []summaryGroup{{Path: "status", Kind: "choice"}},
		Metrics: []summaryMetric{{Op: "count"}, {Op: "sum", Path: "total", Kind: "number"}},
		Filters: []summaryFilter{{Path: "total", Kind: "number", Operator: "gt", Value: "4"}},
		Sort:    []summarySort{{Key: "status", Dir: 1}},
		Limit:   100,
	}
	got, _ := run(t, filterSpec)
	filterRows := export.Records(got.Rows, []string{"status", "count", "sum_total"}, 0)
	filtered := map[string][]string{}
	for _, row := range filterRows {
		filtered[row[0]] = row
	}
	if len(filterRows) != 2 {
		t.Fatalf("filtered rows = %v, want paid and new", filterRows)
	}
	checkLiveCount(t, filtered["paid"], 3, "paid with total > 4")
	checkLiveNumber(t, filtered["paid"], 2, "sum", 37.5)
	checkLiveCount(t, filtered["new"], 1, "new with total > 4")
}

func runLiveScript(t *testing.T, bin, script string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "live.js")
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "--nodb", "--quiet", "--file", path)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("mongosh live setup failed: %v\n%s", err, out)
	}
	return string(out)
}

func checkLiveCount(t *testing.T, row []string, want int, label string) {
	t.Helper()
	if len(row) < 2 {
		t.Fatalf("%s row = %v, want a count column", label, row)
	}
	if row[1] != strconv.Itoa(want) {
		t.Errorf("%s count = %q, want %d (row %v)", label, row[1], want, row)
	}
}

func checkLiveNumber(t *testing.T, row []string, index int, label string, want float64) {
	t.Helper()
	if len(row) <= index {
		t.Fatalf("%s row = %v, missing column %d", label, row, index)
	}
	got, err := strconv.ParseFloat(strings.TrimSpace(row[index]), 64)
	if err != nil {
		t.Fatalf("%s %s = %q, not a number: %v (row %v)", label, label, row[index], err, row)
	}
	if diff := got - want; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("%s %s = %v, want %v (row %v)", label, label, got, want, row)
	}
}
