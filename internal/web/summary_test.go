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
	"regexp"
	"strings"
	"testing"
)

func baseSummarySpec() summarySpec {
	return summarySpec{
		Database:   "sales",
		Collection: "orders",
		Groups:     []summaryGroup{{Path: "status", Kind: "choice"}},
		Metrics: []summaryMetric{
			{Op: "count"},
			{Op: "sum", Path: "total", Kind: "number"},
			{Op: "avg", Path: "total", Kind: "number"},
			{Op: "min", Path: "total", Kind: "number"},
			{Op: "max", Path: "total", Kind: "number"},
		},
		Sort:  []summarySort{{Key: "count", Dir: -1}},
		Limit: 500,
	}
}

var summaryStageLine = regexp.MustCompile(`(?m)^    "\$([A-Za-z]+)":`)

func summaryStages(script string) []string {
	matches := summaryStageLine.FindAllStringSubmatch(script, -1)
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		out = append(out, "$"+match[1])
	}
	return out
}

func TestSummaryGeneratedPipeline(t *testing.T) {
	plan, err := buildSummary(baseSummarySpec())
	if err != nil {
		t.Fatal(err)
	}
	script := plan.Script
	for _, want := range []string{
		`// mongoscoop summary`,
		`const database = db.getSiblingDB("sales");`,
		`"$sum": 1`,
		`"$sum": "$total"`,
		`"$avg": "$total"`,
		`"$min": "$total"`,
		`"$max": "$total"`,
		`"_id": 0`,
		`"status": "$_id.g0"`,
		`"count": 1`,
		`"sum_total": 1`,
		`"avg_total": 1`,
		`"min_total": 1`,
		`"max_total": 1`,
		`"count": -1`,
		`"$limit": 500`,
		`.aggregate(pipeline).toArray();`,
		`emit(rows);`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("summary script lacks %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, `"$match"`) {
		t.Errorf("a summary without Search conditions must not emit $match:\n%s", script)
	}
	stages := summaryStages(script)
	wantStages := []string{"$group", "$project", "$sort", "$limit"}
	if strings.Join(stages, ",") != strings.Join(wantStages, ",") {
		t.Errorf("stages = %v, want %v\n%s", stages, wantStages, script)
	}
	if len(plan.Columns) != 6 || plan.Columns[0].Key != "status" || plan.Columns[1].Key != "count" ||
		plan.Columns[2].Key != "sum_total" || plan.Columns[2].Label != "Sum of total" {
		t.Errorf("columns = %+v", plan.Columns)
	}
}

func TestSummaryMultipleGroupsAndDateBuckets(t *testing.T) {
	for _, bucket := range []string{"day", "week", "month"} {
		t.Run(bucket, func(t *testing.T) {
			spec := baseSummarySpec()
			spec.Groups = []summaryGroup{
				{Path: "status", Kind: "choice"},
				{Path: "created_at", Kind: "date", Bucket: bucket},
				{Path: "customer.region", Kind: "text"},
			}
			spec.Metrics = []summaryMetric{{Op: "count"}}
			spec.Sort = []summarySort{{Key: "count", Dir: -1}}
			plan, err := buildSummary(spec)
			if err != nil {
				t.Fatal(err)
			}
			script := plan.Script
			for _, want := range []string{
				`"unit": "` + bucket + `"`,
				`"timezone": "UTC"`,
				`"$dateTrunc"`,
				`"$customer.region"`,
				`"customer_region": "$_id.g2"`,
				`"_id": 0`,
			} {
				if !strings.Contains(script, want) {
					t.Errorf("script lacks %q:\n%s", want, script)
				}
			}
			if bucket == "week" && !strings.Contains(script, `"startOfWeek": "monday"`) {
				t.Errorf("weekly buckets must say they start on Monday by default:\n%s", script)
			}
			if bucket != "week" && strings.Contains(script, `"startOfWeek"`) {
				t.Errorf("startOfWeek must only be written for week buckets:\n%s", script)
			}
			if len(plan.Columns) != 4 {
				t.Fatalf("columns = %+v", plan.Columns)
			}
			dateCol := plan.Columns[1]
			wantLabel := "created_at (" + bucket + ", UTC)"
			if bucket == "week" {
				wantLabel = "created_at (week from Monday, UTC)"
			}
			if dateCol.Key != "created_at_"+bucket || dateCol.Label != wantLabel {
				t.Errorf("date column = %+v, want label %q", dateCol, wantLabel)
			}
		})
	}
}

func TestSummaryWeekStartOptions(t *testing.T) {
	for _, tc := range []struct {
		value, name, start string
	}{
		{"monday", "Monday", "monday"},
		{"sunday", "Sunday", "sunday"},
		{"saturday", "Saturday", "saturday"},
		{"friday", "Monday", "monday"},
	} {
		t.Run(tc.value, func(t *testing.T) {
			spec := baseSummarySpec()
			spec.Groups = []summaryGroup{{Path: "created_at", Kind: "date", Bucket: "week"}}
			spec.Metrics = []summaryMetric{{Op: "count"}}
			plan, err := buildSummaryWithWeekStart(spec, tc.value)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(plan.Script, `"startOfWeek": "`+tc.start+`"`) {
				t.Errorf("script does not use startOfWeek %q:\n%s", tc.start, plan.Script)
			}
			wantLabel := "created_at (week from " + tc.name + ", UTC)"
			if len(plan.Columns) == 0 || plan.Columns[0].Label != wantLabel {
				t.Errorf("columns = %+v, want label %q", plan.Columns, wantLabel)
			}
		})
	}
}

func TestSummaryDateBucketDefaultsToDay(t *testing.T) {
	spec := baseSummarySpec()
	spec.Groups = []summaryGroup{{Path: "created_at", Kind: "date"}}
	spec.Metrics = []summaryMetric{{Op: "count"}}
	plan, err := buildSummary(spec)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.Script, `"unit": "day"`) || plan.Columns[0].Key != "created_at_day" {
		t.Errorf("a date group with no bucket should use UTC day: %+v\n%s", plan.Columns, plan.Script)
	}
}

func TestSummaryFilterReuseAndEscaping(t *testing.T) {
	spec := baseSummarySpec()
	spec.Groups = []summaryGroup{{Path: `customer"name`, Kind: "text"}}
	spec.Metrics = []summaryMetric{{Op: "count"}}
	spec.Filters = []summaryFilter{
		{Path: "status", Kind: "text", Operator: "is", Value: `paid"); db.dropDatabase(); //`},
		{Path: "customer.name", Kind: "text", Operator: "contains", Value: "a.b[c]"},
		{Path: "total", Kind: "number", Operator: "gt", Value: "4.5"},
		{Path: "created_at", Kind: "date", Operator: "on", Value: "2026-01-31"},
		{Path: "active", Kind: "boolean", Operator: "not", Value: ""},
		{Path: "status", Kind: "text", Operator: "is", Value: ""}, // inactive: no value
	}
	spec.Sort = nil
	plan, err := buildSummary(spec)
	if err != nil {
		t.Fatal(err)
	}
	script := plan.Script
	for _, want := range []string{
		`"$match"`,
		`"$and"`,
		`"status": "paid\"); db.dropDatabase(); //"`,
		`"customer.name": {`,
		`"$regex": "a\\.b\\[c\\]"`,
		`"$options": "i"`,
		`"total": {`,
		`"$gt": 4.5`,
		`"created_at": {`,
		`ISODate("2026-01-31T00:00:00Z")`,
		`ISODate("2026-02-01T00:00:00Z")`,
		`"active": false`,
		`"$customer\"name"`,
		`"customer_name": "$_id.g0"`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script lacks %q:\n%s", want, script)
		}
	}
	if strings.Count(script, `"status":`) != 1 {
		t.Errorf("the empty Search condition was not skipped:\n%s", script)
	}
	stages := summaryStages(script)
	wantStages := []string{"$match", "$group", "$project", "$limit"}
	if strings.Join(stages, ",") != strings.Join(wantStages, ",") {
		t.Errorf("stages = %v, want %v\n%s", stages, wantStages, script)
	}
}

func TestSummaryFilterOrAndSingle(t *testing.T) {
	spec := baseSummarySpec()
	spec.Metrics = []summaryMetric{{Op: "count"}}
	spec.Filters = []summaryFilter{
		{Path: "status", Kind: "text", Operator: "is", Value: "paid"},
		{Path: "status", Kind: "text", Operator: "not", Value: "void"},
	}
	spec.Join = "$or"
	plan, err := buildSummary(spec)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.Script, `"$or"`) {
		t.Errorf("OR filter did not become $or:\n%s", plan.Script)
	}
	spec.Filters = spec.Filters[:1]
	plan, err = buildSummary(spec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plan.Script, `"$or"`) || strings.Contains(plan.Script, `"$and"`) {
		t.Errorf("one filter should be a plain query object:\n%s", plan.Script)
	}
}

func TestSummaryRejectsUnsupportedChoices(t *testing.T) {
	cases := []struct {
		name string
		edit func(*summarySpec)
		want string
	}{
		{"no group", func(s *summarySpec) { s.Groups = nil }, "at least one group"},
		{"too many groups", func(s *summarySpec) {
			s.Groups = []summaryGroup{{Path: "a", Kind: "text"}, {Path: "b", Kind: "text"}, {Path: "c", Kind: "text"}, {Path: "d", Kind: "text"}}
		}, "at most 3"},
		{"array group", func(s *summarySpec) { s.Groups[0] = summaryGroup{Path: "tags", Kind: "list"} }, "array or object"},
		{"object group", func(s *summarySpec) { s.Groups[0] = summaryGroup{Path: "customer", Kind: "object"} }, "array or object"},
		{"group inside array", func(s *summarySpec) {
			s.Groups[0] = summaryGroup{Path: "items.sku", Kind: "text", InArray: true}
		}, "inside an array"},
		{"numeric group", func(s *summarySpec) { s.Groups[0] = summaryGroup{Path: "total", Kind: "number"} }, "numeric field"},
		{"bad bucket", func(s *summarySpec) {
			s.Groups[0] = summaryGroup{Path: "created_at", Kind: "date", Bucket: "year"}
		}, "date bucket"},
		{"bucket on text", func(s *summarySpec) { s.Groups[0].Bucket = "day" }, "do not apply"},
		{"duplicate group", func(s *summarySpec) {
			s.Groups = []summaryGroup{{Path: "status", Kind: "text"}, {Path: "status", Kind: "text"}}
		}, "only once"},
		{"dollar path", func(s *summarySpec) { s.Groups[0].Path = "customer.$where" }, "start with $"},
		{"empty path part", func(s *summarySpec) { s.Groups[0].Path = "customer..name" }, "empty part"},
		{"bracket path", func(s *summarySpec) { s.Groups[0].Path = "items[].sku" }, "without []"},
		{"no metric", func(s *summarySpec) { s.Metrics = nil }, "at least one metric"},
		{"too many metrics", func(s *summarySpec) {
			s.Metrics = make([]summaryMetric, 9)
			for i := range s.Metrics {
				s.Metrics[i] = summaryMetric{Op: "count"}
			}
		}, "at most 8"},
		{"distinct metric", func(s *summarySpec) { s.Metrics = []summaryMetric{{Op: "distinct", Path: "status", Kind: "text"}} }, "not supported"},
		{"bad metric op", func(s *summarySpec) { s.Metrics = []summaryMetric{{Op: "median", Path: "total", Kind: "number"}} }, "pick count"},
		{"sum text", func(s *summarySpec) { s.Metrics = []summaryMetric{{Op: "sum", Path: "status", Kind: "text"}} }, "not numeric"},
		{"sum in array", func(s *summarySpec) {
			s.Metrics = []summaryMetric{{Op: "sum", Path: "items.qty", Kind: "number", InArray: true}}
		}, "inside an array"},
		{"duplicate metric", func(s *summarySpec) {
			s.Metrics = []summaryMetric{{Op: "sum", Path: "total", Kind: "number"}, {Op: "sum", Path: "total", Kind: "number"}}
		}, "only once"},
		{"bad join", func(s *summarySpec) { s.Join = "$nor" }, "AND or OR"},
		{"unknown sort key", func(s *summarySpec) { s.Sort = []summarySort{{Key: "missing", Dir: 1}} }, "pick one of the summary columns"},
		{"bad sort direction", func(s *summarySpec) { s.Sort = []summarySort{{Key: "count", Dir: 0}} }, "ascending or descending"},
		{"sort too many", func(s *summarySpec) {
			s.Sort = []summarySort{{Key: "count", Dir: 1}, {Key: "status", Dir: 1}, {Key: "sum_total", Dir: 1}, {Key: "avg_total", Dir: 1}}
		}, "at most 3"},
		{"limit too big", func(s *summarySpec) { s.Limit = summaryMaxLimit + 1 }, "between 1"},
		{"negative limit", func(s *summarySpec) { s.Limit = -1 }, "between 1"},
		{"bad filter operator", func(s *summarySpec) {
			s.Filters = []summaryFilter{{Path: "status", Kind: "choice", Operator: "contains", Value: "x"}}
		}, "cannot be used"},
		{"bad filter kind", func(s *summarySpec) {
			s.Filters = []summaryFilter{{Path: "customer", Kind: "object", Operator: "is", Value: "x"}}
		}, "object field"},
		{"bad number", func(s *summarySpec) {
			s.Filters = []summaryFilter{{Path: "total", Kind: "number", Operator: "gt", Value: "many"}}
		}, "enter a number"},
		{"bad date", func(s *summarySpec) {
			s.Filters = []summaryFilter{{Path: "created_at", Kind: "date", Operator: "on", Value: "31/01/2026"}}
		}, "YYYY-MM-DD"},
		{"dollar filter path", func(s *summarySpec) {
			s.Filters = []summaryFilter{{Path: "$where", Kind: "text", Operator: "is", Value: "x"}}
		}, "start with $"},
		{"missing collection", func(s *summarySpec) { s.Collection = "" }, "collection"},
		{"missing database", func(s *summarySpec) { s.Database = "" }, "database"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := baseSummarySpec()
			spec.Sort = nil
			tc.edit(&spec)
			_, err := buildSummary(spec)
			if err == nil {
				t.Fatalf("buildSummary accepted unsupported choices: %+v", spec)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want %q", err, tc.want)
			}
		})
	}
}

func TestSummaryGuardrailsOnlyReadStages(t *testing.T) {
	spec := baseSummarySpec()
	spec.Groups = []summaryGroup{
		{Path: "status", Kind: "choice"},
		{Path: "created_at", Kind: "date", Bucket: "month"},
		{Path: "customer.region", Kind: "text"},
	}
	spec.Metrics = []summaryMetric{
		{Op: "count"},
		{Op: "sum", Path: "total", Kind: "number"},
		{Op: "avg", Path: "total", Kind: "number"},
		{Op: "min", Path: "total", Kind: "number"},
		{Op: "max", Path: "total", Kind: "number"},
	}
	spec.Filters = []summaryFilter{
		{Path: "status", Kind: "text", Operator: "is", Value: "paid"},
		{Path: "total", Kind: "number", Operator: "gt", Value: "10"},
		{Path: "created_at", Kind: "date", Operator: "after", Value: "2026-01-01"},
	}
	spec.Sort = []summarySort{{Key: "count", Dir: -1}, {Key: "status", Dir: 1}, {Key: "sum_total", Dir: -1}}
	plan, err := buildSummary(spec)
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{"$match": true, "$group": true, "$project": true, "$sort": true, "$limit": true}
	stages := summaryStages(plan.Script)
	if len(stages) != 5 {
		t.Fatalf("stages = %v, want all five read stages", stages)
	}
	for _, stage := range stages {
		if !allowed[stage] {
			t.Errorf("generated a stage outside the read allow list: %s", stage)
		}
	}
	for _, forbidden := range []string{"$out", "$merge", "$function", "$where", "$accumulator"} {
		if strings.Contains(plan.Script, forbidden) {
			t.Errorf("generated script contains forbidden stage or operator %s:\n%s", forbidden, plan.Script)
		}
	}
	// The script must hand its rows to emit(), not run a write.
	for _, call := range []string{".insert(", ".insertOne(", ".insertMany(", ".update(", ".updateOne(", ".updateMany(", ".deleteOne(", ".deleteMany(", ".drop(", ".replaceOne(", ".findOneAnd"} {
		if strings.Contains(plan.Script, call) {
			t.Errorf("generated script contains a write call %q:\n%s", call, plan.Script)
		}
	}
}

func TestSummaryRejectsInjectedScriptThroughValues(t *testing.T) {
	spec := baseSummarySpec()
	spec.Metrics = []summaryMetric{{Op: "count"}}
	spec.Filters = []summaryFilter{
		{Path: "status", Kind: "text", Operator: "is", Value: "paid\"; db.getCollection(\"orders\").drop(); //"},
		{Path: "customer.name", Kind: "text", Operator: "contains", Value: ".*+?^${}()|[]\\"},
	}
	plan, err := buildSummary(spec)
	if err != nil {
		t.Fatal(err)
	}
	// The value stays inside one escaped string literal; no generated line
	// starts with the injected call.
	for _, line := range strings.Split(plan.Script, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), `db.getCollection("orders").drop`) {
			t.Fatalf("script injection broke out of a string literal:\n%s", plan.Script)
		}
	}
	if !strings.Contains(plan.Script, `"paid\"`+`; db.getCollection(\"orders\").drop(); //"`) {
		t.Errorf("value was not escaped as one string literal:\n%s", plan.Script)
	}
	if !strings.Contains(plan.Script, `"\\.\\*\\+\\?\\^\\$\\{\\}\\(\\)\\|\\[\\]\\\\"`) {
		t.Errorf("regular expression value was not escaped:\n%s", plan.Script)
	}
}
