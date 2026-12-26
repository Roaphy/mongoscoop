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
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Roaphy/mongoscoop/internal/config"
)

const indexedExplainJSON = `{
  "queryPlanner": {"winningPlan": {"stage": "FETCH", "inputStage": {"stage": "IXSCAN", "indexName": "status_1", "keyPattern": {"status": 1}}}},
  "executionStats": {"nReturned": 3, "executionTimeMillis": 1, "totalKeysExamined": 3, "totalDocsExamined": 3}
}`

const collscanExplainJSON = `{
  "queryPlanner": {"winningPlan": {"stage": "COLLSCAN", "direction": "forward"}},
  "executionStats": {"nReturned": 2, "executionTimeMillis": 5, "totalKeysExamined": 0, "totalDocsExamined": 250000}
}`

const sortExplainJSON = `{
  "queryPlanner": {"winningPlan": {"stage": "SORT", "sortPattern": {"created_at": -1}, "inputStage": {"stage": "COLLSCAN"}}},
  "executionStats": {"nReturned": 5, "executionTimeMillis": 9, "totalKeysExamined": 0, "totalDocsExamined": 120}
}`

const missingStatsExplainJSON = `{
  "queryPlanner": {"winningPlan": {"stage": "FETCH", "inputStage": {"stage": "IXSCAN", "indexName": "status_1"}}}
}`

func TestParseExplainPlanIndexed(t *testing.T) {
	d := &planDescriptor{Kind: "search", Database: "sales", Collection: "orders", SortPath: "created_at"}
	plan, err := parseExplainPlan(indexedExplainJSON, 100000, d)
	if err != nil {
		t.Fatal(err)
	}
	if plan.WinningPlan != "FETCH ← IXSCAN" || plan.IndexName != "status_1" {
		t.Errorf("plan = %+v", plan)
	}
	if plan.DocsExamined != 3 || plan.KeysExamined != 3 || plan.RowsReturned != 3 || plan.ExecutionTimeMS != 1 {
		t.Errorf("stats = %+v", plan)
	}
	if !plan.StatsAvailable || plan.CollectionScan || plan.BlockingSort || len(plan.Warnings) != 0 {
		t.Errorf("indexed plan should be clean: %+v", plan)
	}
	if plan.IndexSuggestion != "" {
		t.Errorf("indexed plan suggested an index: %q", plan.IndexSuggestion)
	}
}

func TestParseExplainPlanCollectionScanAndSuggestion(t *testing.T) {
	d := &planDescriptor{
		Kind: "search", Database: "sales", Collection: "orders",
		Filters: []summaryFilter{{Path: "status", Kind: "choice", Operator: "is", Value: "paid"}},
	}
	plan, err := parseExplainPlan(collscanExplainJSON, 100000, d)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.CollectionScan || plan.BlockingSort {
		t.Errorf("scan flags = %+v", plan)
	}
	if !containsText(plan.Warnings, "COLLSCAN") {
		t.Errorf("warnings = %v, want a COLLSCAN warning", plan.Warnings)
	}
	if !strings.Contains(plan.IndexSuggestion, "createIndex") || !strings.Contains(plan.IndexSuggestion, `"status": 1`) {
		t.Errorf("suggestion = %q", plan.IndexSuggestion)
	}
	if strings.Contains(plan.IndexSuggestion, "exec") || strings.Contains(plan.IndexSuggestion, "db.runCommand") {
		t.Errorf("suggestion should be a plain copyable createIndex command: %q", plan.IndexSuggestion)
	}
}

func TestParseExplainPlanBlockingSort(t *testing.T) {
	d := &planDescriptor{Kind: "search", Database: "sales", Collection: "orders", SortPath: "created_at", SortDir: -1}
	plan, err := parseExplainPlan(sortExplainJSON, 100000, d)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.BlockingSort || !plan.CollectionScan {
		t.Errorf("sort flags = %+v", plan)
	}
	if !containsText(plan.Warnings, "Blocking sort") {
		t.Errorf("warnings = %v", plan.Warnings)
	}
	if !strings.Contains(plan.IndexSuggestion, `"created_at": -1`) {
		t.Errorf("suggestion = %q, want the sort field descending", plan.IndexSuggestion)
	}
}

func TestParseExplainPlanThreshold(t *testing.T) {
	d := &planDescriptor{Kind: "search", Database: "sales", Collection: "orders"}
	plan, err := parseExplainPlan(collscanExplainJSON, 100000, d)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.ThresholdExceeded || !containsText(plan.Warnings, "over the warning threshold") {
		t.Errorf("threshold warning missing: %+v", plan)
	}
	plan, err = parseExplainPlan(collscanExplainJSON, 0, d)
	if err != nil {
		t.Fatal(err)
	}
	if plan.ThresholdExceeded || containsText(plan.Warnings, "warning threshold") {
		t.Errorf("threshold 0 should disable the count warning: %+v", plan)
	}
	if plan.CollectionScan != true || len(plan.Warnings) == 0 {
		t.Errorf("disabled threshold must still show the scan warning: %+v", plan)
	}
}

func TestParseExplainPlanMissingStatsMalformedAndEmpty(t *testing.T) {
	d := &planDescriptor{Kind: "search", Database: "sales", Collection: "orders"}
	plan, err := parseExplainPlan(missingStatsExplainJSON, 100000, d)
	if err != nil {
		t.Fatal(err)
	}
	if plan.StatsAvailable || !containsText(plan.Warnings, "Execution statistics") {
		t.Errorf("missing stats plan = %+v", plan)
	}
	for _, raw := range []string{"", "{not json", "null", `{"queryPlanner":{}}`} {
		if _, err := parseExplainPlan(raw, 100000, d); err == nil {
			t.Errorf("parseExplainPlan(%q) accepted a bad plan", raw)
		}
	}
	big := `{"queryPlanner":{"winningPlan":{"stage":"COLLSCAN"}},"pad":"` + strings.Repeat("x", explainMaxRawBytes) + `"}`
	if _, err := parseExplainPlan(big, 100000, d); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("large plan error = %v", err)
	}
}

func containsText(list []string, want string) bool {
	for _, item := range list {
		if strings.Contains(item, want) {
			return true
		}
	}
	return false
}

func explainRequestJSON(t *testing.T, connectionID string, d planDescriptor) string {
	t.Helper()
	data, err := json.Marshal(explainBody{ConnectionID: connectionID, Descriptor: &d})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func searchPlanDescriptor() planDescriptor {
	return planDescriptor{
		Kind: "search", Database: "sales", Collection: "orders",
		Filters: []summaryFilter{{Path: "status", Kind: "choice", Operator: "is", Value: "paid"}},
		Join:    "$and", SortPath: "created_at", SortDir: -1, Limit: 100,
	}
}

type explainAnswer struct {
	OK           bool        `json:"ok"`
	JobID        string      `json:"job_id"`
	Error        string      `json:"error"`
	ErrorKind    string      `json:"error_kind"`
	ErrorTitle   string      `json:"error_title"`
	Remedy       string      `json:"remedy"`
	Fingerprint  string      `json:"fingerprint"`
	Plan         explainPlan `json:"plan"`
	NeedsConfirm bool        `json:"needs_plan_confirmation"`
}

func TestExplainEndpointSuccessAndFingerprint(t *testing.T) {
	handler := newServer(t, "")
	id := saveConnection(t, handler)
	base := searchPlanDescriptor()
	rec := post(t, handler, "/api/explain", explainRequestJSON(t, id, base))
	if rec.Code != http.StatusOK {
		t.Fatalf("explain: %d %s", rec.Code, rec.Body)
	}
	var answer explainAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if !answer.OK || answer.Plan.WinningPlan != "FETCH ← IXSCAN" || answer.Plan.IndexName != "status_1" || answer.Fingerprint == "" {
		t.Fatalf("explain answer = %s", rec.Body)
	}
	if !strings.Contains(string(rec.Body.Bytes()), `"raw_json"`) {
		t.Errorf("plan answer lacks raw JSON for the collapsed details: %s", rec.Body)
	}
	again := post(t, handler, "/api/explain", explainRequestJSON(t, id, base))
	var second explainAnswer
	_ = json.Unmarshal(again.Body.Bytes(), &second)
	if second.Fingerprint != answer.Fingerprint {
		t.Errorf("same descriptor gave different fingerprints: %q %q", answer.Fingerprint, second.Fingerprint)
	}
	// Stale-plan detection: each of collection, filter, sort, limit changes the
	// fingerprint, so the page knows the checked plan no longer matches.
	changes := []struct {
		name string
		edit func(*planDescriptor)
	}{
		{"collection", func(d *planDescriptor) { d.Collection = "invoices" }},
		{"filter", func(d *planDescriptor) { d.Filters[0].Value = "new" }},
		{"filter path", func(d *planDescriptor) { d.Filters[0].Path = "region" }},
		{"sort", func(d *planDescriptor) { d.SortPath = "total" }},
		{"limit", func(d *planDescriptor) { d.Limit = 50 }},
	}
	for _, tc := range changes {
		t.Run(tc.name, func(t *testing.T) {
			changed := searchPlanDescriptor()
			tc.edit(&changed)
			rec := post(t, handler, "/api/explain", explainRequestJSON(t, id, changed))
			if rec.Code != http.StatusOK {
				t.Fatalf("changed explain: %d %s", rec.Code, rec.Body)
			}
			var got explainAnswer
			_ = json.Unmarshal(rec.Body.Bytes(), &got)
			if got.Fingerprint == answer.Fingerprint {
				t.Errorf("%s changed but the fingerprint stayed the same", tc.name)
			}
		})
	}
}

func TestExplainEndpointWarningsAndReadOnlyScripts(t *testing.T) {
	t.Setenv("FAKE_EXPLAIN", "collscan")
	handler := newServer(t, "")
	id := saveConnection(t, handler)
	rec := post(t, handler, "/api/explain", explainRequestJSON(t, id, searchPlanDescriptor()))
	var answer explainAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if !answer.OK || !answer.Plan.CollectionScan || !containsText(answer.Plan.Warnings, "COLLSCAN") {
		t.Fatalf("collscan answer = %s", rec.Body)
	}
	if !strings.Contains(answer.Plan.IndexSuggestion, "createIndex") {
		t.Errorf("collscan has no index suggestion: %+v", answer.Plan)
	}

	conn := configForExplainTest()
	_, script, _, err := buildExplainScript(&planDescriptor{
		Kind: "search", Database: "sales", Collection: "orders",
		Filters: []summaryFilter{{Path: "status", Kind: "choice", Operator: "is", Value: "paid"}},
	}, "monday", conn)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, ".find(") || !strings.Contains(script, `.explain("executionStats")`) {
		t.Errorf("search explain script = %s", script)
	}
	for _, forbidden := range []string{"createIndex", "insert(", "update(", "delete(", "drop(", "$out", "$merge"} {
		if strings.Contains(script, forbidden) {
			t.Errorf("explain script contains write-like text %q: %s", forbidden, script)
		}
	}
	summary := previewSummarySpec()
	summary.Database, summary.Collection = "sales", "orders"
	summaryPlan, err := buildSummaryWithWeekStart(summary, "monday")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summaryPlan.ExplainScript, ".aggregate(pipeline).explain(\"executionStats\")") {
		t.Errorf("summary explain script = %s", summaryPlan.ExplainScript)
	}
	for _, forbidden := range []string{"createIndex", "insert(", "update(", "delete(", "drop(", "$out", "$merge"} {
		if strings.Contains(summaryPlan.ExplainScript, forbidden) {
			t.Errorf("summary explain script contains write-like text %q", forbidden)
		}
	}
}

func configForExplainTest() config.Connection {
	return config.Connection{Database: "sales"}
}

func TestExplainEndpointTimeoutUsesRemedy(t *testing.T) {
	t.Setenv("FAKE_EXPLAIN", "slow")
	server, handler := newTestServer(t, "")
	id := saveConnection(t, handler)
	server.cfg.TimeoutSeconds = 1
	rec := post(t, handler, "/api/explain", explainRequestJSON(t, id, searchPlanDescriptor()))
	if rec.Code != http.StatusOK {
		t.Fatalf("slow explain: %d %s", rec.Code, rec.Body)
	}
	var answer explainAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.OK || !strings.Contains(strings.ToLower(answer.Error), "time limit") {
		t.Fatalf("timeout answer = %s", rec.Body)
	}
	if answer.ErrorKind != "timeout" || answer.ErrorTitle == "" || answer.Remedy == "" {
		t.Errorf("timeout lacks the remedy surface: %s", rec.Body)
	}
}

func TestExplainEndpointValidationAndThresholdSetting(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	if rec := post(t, handler, "/api/explain", `{"connection_id":"`+id+`"}`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "plan not available") {
		t.Errorf("missing descriptor = %d %s", rec.Code, rec.Body)
	}
	if rec := get(t, handler, "/api/explain"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET explain = %d", rec.Code)
	}
	bad := searchPlanDescriptor()
	bad.Kind = "other"
	if rec := post(t, handler, "/api/explain", explainRequestJSON(t, id, bad)); rec.Code != http.StatusBadRequest {
		t.Errorf("bad kind = %d %s", rec.Code, rec.Body)
	}

	if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"explain_threshold":100000`) {
		t.Errorf("state lacks the default explain_threshold: %s", state)
	}
	for _, badValue := range []string{"-1", "10000001", `"many"`} {
		rec := boss.post(t, "/api/settings", `{"explain_threshold":`+badValue+`}`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("threshold %s = %d %s", badValue, rec.Code, rec.Body)
		}
	}
	if rec := boss.post(t, "/api/settings", `{"explain_threshold":0}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"explain_threshold":0`) {
		t.Fatalf("threshold 0 = %d %s", rec.Code, rec.Body)
	}
	if server.explainThreshold() != 0 {
		t.Errorf("threshold 0 was not saved: %d", server.explainThreshold())
	}
	if rec := boss.post(t, "/api/settings", `{"explain_threshold":50000}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"explain_threshold":50000`) {
		t.Fatalf("threshold 50000 = %d %s", rec.Code, rec.Body)
	}
	if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"explain_threshold":50000`) {
		t.Errorf("state lacks saved threshold: %s", state)
	}
	standard := savedUser(t, handler, "sara", "public")
	if rec := standard.post(t, "/api/settings", `{"explain_threshold":10}`); rec.Code != http.StatusForbidden {
		t.Errorf("standard user threshold = %d %s", rec.Code, rec.Body)
	}
}

func TestExplainPlanConfirmationGateAndFreeFormBypass(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	id := saveConnection(t, handler)
	descriptor, _ := json.Marshal(searchPlanDescriptor())
	baseRun := `{"connection_id":"` + id + `","code":"// FAKE_ROWS","label":"shape run"`
	gated := baseRun + `,"plan_descriptor":` + string(descriptor) + `}`
	rec := boss.post(t, "/api/run", gated)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "needs_plan_confirmation") {
		t.Fatalf("unconfirmed Shape run = %d %s", rec.Code, rec.Body)
	}
	confirmed := baseRun + `,"plan_descriptor":` + string(descriptor) + `,"plan_confirmed":true}`
	if rec := boss.post(t, "/api/run", confirmed); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("confirmed Shape run = %d %s", rec.Code, rec.Body)
	}
	if rec := boss.post(t, "/api/run", baseRun+`}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("free-form run = %d %s", rec.Code, rec.Body)
	}
}

func TestShapeScriptKeepsPlanDescriptor(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	descriptor, _ := json.Marshal(searchPlanDescriptor())
	body, _ := json.Marshal(map[string]any{
		"name": "orders — search", "code": "emit([]);", "plan_descriptor": json.RawMessage(descriptor),
	})
	rec := boss.post(t, "/api/script", string(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("save script with plan: %d %s", rec.Code, rec.Body)
	}
	var saved struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	state := boss.get(t, "/api/state").Body.String()
	if !strings.Contains(state, `"plan_descriptor"`) || !strings.Contains(state, `"kind":"search"`) {
		t.Errorf("state lost the saved plan descriptor: %s", state)
	}
	// A free-form save without a descriptor clears it, so an edited script
	// cannot keep checking an outdated plan.
	rec = boss.post(t, "/api/script", `{"id":"`+saved.ID+`","name":"orders — search","code":"emit([]);"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("save free-form script: %d %s", rec.Code, rec.Body)
	}
	if state := boss.get(t, "/api/state").Body.String(); !strings.Contains(state, `"plan_descriptor":null`) {
		t.Errorf("free-form script kept a plan descriptor: %s", state)
	}
	if rec := boss.post(t, "/api/script", `{"name":"bad","code":"emit([]);","plan_descriptor":]}`); rec.Code != http.StatusBadRequest {
		t.Errorf("bad plan descriptor save = %d %s", rec.Code, rec.Body)
	}
}
