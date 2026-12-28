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

// Query plan checks for Shape searches and summaries. The endpoint is read
// only: it runs find/aggregate with explain("executionStats") through the same
// guard, job queue and timeout rules as an export. Index suggestions are text
// for the user to copy; this file never sends an index command.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Roaphy/mongoscoop/internal/config"
	"github.com/Roaphy/mongoscoop/internal/connect"
	"github.com/Roaphy/mongoscoop/internal/mongosh"
)

const (
	explainMaxRawBytes      = 256 << 10
	explainMaxDepth         = 12
	explainMaxStages        = 30
	explainMaxLabelRunes    = 120
	explainMaxScriptPlan    = 64 << 10
	explainRunTimeout       = 15 * time.Second
	explainDescriptionLimit = 200
)

// planDescriptor is the structured query saved beside a Shape-generated
// script, or sent by the page for the current Shape search or summary. A
// free-form script has no descriptor and never needs a plan check.
type planDescriptor struct {
	Kind       string          `json:"kind"`
	Database   string          `json:"database"`
	Collection string          `json:"collection"`
	Filters    []summaryFilter `json:"filters,omitempty"`
	Join       string          `json:"join,omitempty"`
	SortPath   string          `json:"sort_path,omitempty"`
	SortDir    int             `json:"sort_dir,omitempty"`
	Limit      int             `json:"limit,omitempty"`
	Summary    *summarySpec    `json:"summary,omitempty"`
}

type explainBody struct {
	ConnectionID string          `json:"connection_id"`
	Descriptor   *planDescriptor `json:"descriptor"`
}

// explainPlan is the parsed winning plan and the numbers the page shows.
// RawJSON stays in a collapsed Technical details block.
type explainPlan struct {
	WinningPlan       string   `json:"winning_plan"`
	Stages            []string `json:"stages"`
	IndexName         string   `json:"index_name"`
	DocsExamined      int64    `json:"docs_examined"`
	KeysExamined      int64    `json:"keys_examined"`
	RowsReturned      int64    `json:"rows_returned"`
	ExecutionTimeMS   int64    `json:"execution_time_ms"`
	CollectionScan    bool     `json:"collection_scan"`
	BlockingSort      bool     `json:"blocking_sort"`
	StatsAvailable    bool     `json:"stats_available"`
	Threshold         int      `json:"threshold"`
	ThresholdExceeded bool     `json:"threshold_exceeded"`
	Warnings          []string `json:"warnings"`
	IndexSuggestion   string   `json:"index_suggestion,omitempty"`
	RawJSON           string   `json:"raw_json"`
}

func validPlanName(kind, value string) error {
	if value == "" {
		return fmt.Errorf("the plan needs a %s", kind)
	}
	if utf8.RuneCountInString(value) > explainDescriptionLimit {
		return fmt.Errorf("the %s name is too long", kind)
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("the %s name holds a control character", kind)
		}
	}
	return nil
}

// planFingerprint changes when the collection, filters, sort, limit or summary
// pipeline changes. The page keeps the checked fingerprint with its descriptor
// and warns when it no longer matches.
func planFingerprint(d *planDescriptor, weekStart string) string {
	payload := struct {
		Descriptor planDescriptor `json:"descriptor"`
		WeekStart  string         `json:"week_start,omitempty"`
	}{Descriptor: *d}
	if d.Kind == "summary" {
		payload.WeekStart = weekStart
	}
	data, _ := json.Marshal(payload)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// buildExplainScript checks the descriptor and writes the read-only explain
// script. It returns the normalized descriptor and its fingerprint.
func buildExplainScript(d *planDescriptor, weekStart string, conn config.Connection) (*planDescriptor, string, string, error) {
	if d == nil {
		return nil, "", "", errors.New("plan not available for this script")
	}
	kind := strings.ToLower(strings.TrimSpace(d.Kind))
	if kind == "" {
		if d.Summary != nil {
			kind = "summary"
		} else {
			kind = "search"
		}
	}
	switch kind {
	case "summary":
		if d.Summary == nil {
			return nil, "", "", errors.New("the summary plan descriptor has no summary")
		}
		spec := *d.Summary
		spec.Database = strings.TrimSpace(spec.Database)
		if spec.Database == "" {
			spec.Database = conn.DatabaseName()
		}
		plan, err := buildSummaryWithWeekStart(spec, weekStart)
		if err != nil {
			return nil, "", "", err
		}
		norm := &planDescriptor{
			Kind:       "summary",
			Database:   spec.Database,
			Collection: spec.Collection,
			Summary:    &spec,
		}
		return norm, plan.ExplainScript, planFingerprint(norm, weekStart), nil
	case "search":
		database := strings.TrimSpace(d.Database)
		if database == "" {
			database = conn.DatabaseName()
		}
		collection := strings.TrimSpace(d.Collection)
		if err := validPlanName("database", database); err != nil {
			return nil, "", "", err
		}
		if err := validPlanName("collection", collection); err != nil {
			return nil, "", "", err
		}
		if len(d.Filters) > summaryMaxFilters {
			return nil, "", "", fmt.Errorf("use at most %d Search conditions", summaryMaxFilters)
		}
		join := strings.TrimSpace(d.Join)
		if join == "" {
			join = "$and"
		}
		if join != "$and" && join != "$or" {
			return nil, "", "", errors.New("the Search conditions must combine with AND or OR")
		}
		sortPath := strings.TrimSpace(d.SortPath)
		sortDir := d.SortDir
		if sortPath != "" {
			if err := validSummaryPath(sortPath); err != nil {
				return nil, "", "", fmt.Errorf("sort field: %w", err)
			}
			if sortDir == 0 {
				sortDir = 1
			}
			if sortDir != 1 && sortDir != -1 {
				return nil, "", "", errors.New("the sort direction must be ascending or descending")
			}
		} else {
			sortDir = 0
		}
		limit := d.Limit
		if limit < 0 || limit > summaryMaxLimit {
			return nil, "", "", fmt.Errorf("the row limit must be between 1 and %d rows", summaryMaxLimit)
		}
		match, used, err := buildSummaryMatch(d.Filters, join)
		if err != nil {
			return nil, "", "", err
		}
		norm := &planDescriptor{
			Kind:       "search",
			Database:   database,
			Collection: collection,
			Filters:    d.Filters,
			Join:       join,
			SortPath:   sortPath,
			SortDir:    sortDir,
			Limit:      limit,
		}
		var script strings.Builder
		script.WriteString("// mongoscoop explain — read only\n")
		script.WriteString("const database = db.getSiblingDB(" + summaryJSString(database) + ");\n")
		script.WriteString("const query = ")
		if used {
			writeSummaryJS(&script, match, 0)
		} else {
			script.WriteString("{}")
		}
		script.WriteString(";\n")
		script.WriteString("let cursor = database.getCollection(" + summaryJSString(collection) + ").find(query, { _id: 0 });\n")
		if sortPath != "" {
			script.WriteString("const sort = ")
			writeSummaryJS(&script, jsObj{{Key: sortPath, Value: sortDir}}, 0)
			script.WriteString(";\n")
			script.WriteString("cursor = cursor.sort(sort);\n")
		}
		if limit > 0 {
			script.WriteString("cursor = cursor.limit(" + strconv.Itoa(limit) + ");\n")
		}
		script.WriteString("const plan = cursor.explain(\"executionStats\");\n")
		script.WriteString("emit([{ plan: JSON.stringify(plan) }]);\n")
		return norm, script.String(), planFingerprint(norm, ""), nil
	default:
		return nil, "", "", errors.New("the plan descriptor must describe a search or a summary")
	}
}

// explainIndexFields picks the fields a createIndex suggestion names.
func explainIndexFields(d *planDescriptor) []string {
	seen := map[string]bool{}
	fields := []string{}
	add := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" || seen[path] {
			return
		}
		seen[path] = true
		fields = append(fields, path)
	}
	switch d.Kind {
	case "summary":
		if d.Summary != nil {
			for _, filter := range d.Summary.Filters {
				if filter.Operator == "empty" || filter.Operator == "not" || filter.Value != "" {
					add(filter.Path)
				}
			}
			if len(fields) == 0 {
				for _, group := range d.Summary.Groups {
					add(group.Path)
				}
			}
		}
	default:
		for _, filter := range d.Filters {
			if filter.Operator == "empty" || filter.Operator == "not" || filter.Value != "" {
				add(filter.Path)
			}
		}
		add(d.SortPath)
	}
	if len(fields) == 0 {
		fields = []string{"_id"}
	}
	if len(fields) > 4 {
		fields = fields[:4]
	}
	return fields
}

func explainIndexSuggestion(d *planDescriptor) string {
	fields := explainIndexFields(d)
	parts := make([]string, 0, len(fields))
	for _, field := range fields {
		dir := 1
		if d.Kind == "search" && field == d.SortPath && d.SortDir == -1 {
			dir = -1
		}
		parts = append(parts, summaryJSString(field)+": "+strconv.Itoa(dir))
	}
	return "db.getSiblingDB(" + summaryJSString(d.Database) + ").getCollection(" +
		summaryJSString(d.Collection) + ").createIndex({ " + strings.Join(parts, ", ") + " });"
}

func asInt64(value any) (int64, bool) {
	switch v := value.(type) {
	case json.Number:
		n, err := v.Int64()
		if err == nil {
			return n, true
		}
		f, err := v.Float64()
		if err == nil {
			return int64(f), true
		}
	case float64:
		return int64(v), true
	case int:
		return int64(v), true
	case int64:
		return v, true
	}
	return 0, false
}

func truncateLabel(value string, max int) string {
	if utf8.RuneCountInString(value) <= max {
		return value
	}
	runes := []rune(value)
	return string(runes[:max]) + "…"
}

// walkExplainPlan collects stage names and index names from one plan tree.
// Depth and count are capped so a deeply nested plan cannot fill the page.
func walkExplainPlan(value any, depth int, stages *[]string, indexes map[string]bool) {
	if depth > explainMaxDepth || len(*stages) >= explainMaxStages {
		return
	}
	switch node := value.(type) {
	case map[string]any:
		if raw, ok := node["stage"].(string); ok && strings.TrimSpace(raw) != "" {
			stage := strings.ToUpper(truncateLabel(strings.TrimSpace(raw), 60))
			if len(*stages) == 0 || (*stages)[len(*stages)-1] != stage {
				*stages = append(*stages, stage)
			}
		}
		if raw, ok := node["indexName"].(string); ok && strings.TrimSpace(raw) != "" {
			indexes[truncateLabel(strings.TrimSpace(raw), explainMaxLabelRunes)] = true
		}
		for _, key := range []string{"inputStage", "winningPlan", "executionStages"} {
			if child, ok := node[key]; ok {
				walkExplainPlan(child, depth+1, stages, indexes)
			}
		}
		if children, ok := node["inputStages"].([]any); ok {
			for _, child := range children {
				walkExplainPlan(child, depth+1, stages, indexes)
			}
		}
		if shards, ok := node["shards"].(map[string]any); ok {
			names := make([]string, 0, len(shards))
			for name := range shards {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				walkExplainPlan(shards[name], depth+1, stages, indexes)
			}
		}
	case []any:
		for _, child := range node {
			walkExplainPlan(child, depth+1, stages, indexes)
		}
	}
}

func hasStage(stages []string, want string) bool {
	for _, stage := range stages {
		if stage == want {
			return true
		}
	}
	return false
}

// parseExplainPlan reads queryPlanner.winningPlan and executionStats. Missing
// executionStats is not an error: the plan is shown with stats_available
// false, and the warning says so.
func parseExplainPlan(raw string, threshold int, d *planDescriptor) (*explainPlan, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("the explain command returned no plan")
	}
	if len(trimmed) > explainMaxRawBytes {
		return nil, errors.New("the query plan is too large to display")
	}
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	decoder.UseNumber()
	var doc map[string]any
	if err := decoder.Decode(&doc); err != nil {
		return nil, fmt.Errorf("the query plan is not valid JSON: %w", err)
	}
	if doc == nil {
		return nil, errors.New("the query plan is empty")
	}
	queryPlanner, _ := doc["queryPlanner"].(map[string]any)
	executionStats, _ := doc["executionStats"].(map[string]any)
	var winningPlan map[string]any
	if queryPlanner != nil {
		winningPlan, _ = queryPlanner["winningPlan"].(map[string]any)
	}
	executionStages, _ := executionStats["executionStages"].(map[string]any)
	var root any
	if winningPlan != nil {
		root = winningPlan
	} else if executionStages != nil {
		root = executionStages
	}
	if root == nil {
		return nil, errors.New("the query plan has no winning plan")
	}

	displayStages := []string{}
	indexes := map[string]bool{}
	walkExplainPlan(root, 0, &displayStages, indexes)
	if len(displayStages) == 0 {
		return nil, errors.New("the query plan has no stages")
	}
	allStages := append([]string{}, displayStages...)
	if executionStages != nil {
		execStages := []string{}
		execIndexes := map[string]bool{}
		walkExplainPlan(executionStages, 0, &execStages, execIndexes)
		allStages = append(allStages, execStages...)
		for name := range execIndexes {
			indexes[name] = true
		}
	}
	indexNames := make([]string, 0, len(indexes))
	for name := range indexes {
		indexNames = append(indexNames, name)
	}
	sort.Strings(indexNames)

	plan := &explainPlan{
		WinningPlan:    strings.Join(displayStages, " ← "),
		Stages:         displayStages,
		IndexName:      truncateLabel(strings.Join(indexNames, ", "), 240),
		CollectionScan: hasStage(allStages, "COLLSCAN"),
		BlockingSort:   hasStage(allStages, "SORT"),
		Threshold:      threshold,
		RawJSON:        trimmed,
	}
	if executionStats != nil {
		if n, ok := asInt64(executionStats["nReturned"]); ok {
			plan.RowsReturned, plan.StatsAvailable = n, true
		}
		if n, ok := asInt64(executionStats["totalDocsExamined"]); ok {
			plan.DocsExamined, plan.StatsAvailable = n, true
		}
		if n, ok := asInt64(executionStats["totalKeysExamined"]); ok {
			plan.KeysExamined, plan.StatsAvailable = n, true
		}
		if n, ok := asInt64(executionStats["executionTimeMillis"]); ok {
			plan.ExecutionTimeMS, plan.StatsAvailable = n, true
		}
	}
	plan.Warnings = []string{}
	if plan.CollectionScan {
		plan.Warnings = append(plan.Warnings, "Collection scan (COLLSCAN): MongoDB must read the whole collection for this query.")
	}
	if plan.BlockingSort {
		plan.Warnings = append(plan.Warnings, "Blocking sort (SORT): MongoDB must sort the rows before it returns them.")
	}
	if threshold > 0 && plan.DocsExamined > int64(threshold) {
		plan.ThresholdExceeded = true
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("The plan examined %s documents, over the warning threshold of %s.", formatCount(plan.DocsExamined), formatCount(int64(threshold))))
	}
	if !plan.StatsAvailable {
		plan.Warnings = append(plan.Warnings, "Execution statistics were not reported for this plan.")
	}
	if plan.CollectionScan || plan.BlockingSort {
		plan.IndexSuggestion = explainIndexSuggestion(d)
	}
	return plan, nil
}

func formatCount(n int64) string {
	// A small helper keeps warning text readable without importing locale data.
	raw := strconv.FormatInt(n, 10)
	negative := strings.HasPrefix(raw, "-")
	if negative {
		raw = raw[1:]
	}
	var b strings.Builder
	for i, r := range raw {
		if i > 0 && (len(raw)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if negative {
		return "-" + b.String()
	}
	return b.String()
}

func (s *Server) explainThreshold() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.ExplainThreshold < 0 {
		return config.DefaultExplainThreshold
	}
	return s.cfg.ExplainThreshold
}

// handleExplain checks a structured Shape query with explain("executionStats").
// It respects the job queue, the read-only guard and a short bounded timeout.
func (s *Server) handleExplain(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body explainBody
	if !decodeJSON(w, r, &body) {
		return
	}
	me := viewerOf(r)
	conn, bin, ok := s.connection(body.ConnectionID)
	if !ok || !canUseConnection(me, conn) {
		writeError(w, http.StatusNotFound, "pick a data source first")
		return
	}
	if body.Descriptor == nil {
		writeError(w, http.StatusBadRequest, "plan not available for this script")
		return
	}
	if _, err := conn.URI(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	norm, script, fingerprint, err := buildExplainScript(body.Descriptor, s.weekStart(), conn)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	lim := s.jobLimits()
	label := "Explain " + norm.Database + "." + norm.Collection
	jb, err := s.jobs.submit(me.Username, "explain", label, conn.Name, lim)
	if err != nil {
		code, message, retry := queueProblem(err, lim)
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		payload := withHelp(map[string]any{"ok": false, "error": message}, message)
		if errors.Is(err, errUserBusy) {
			payload["reason"] = queueBusyReason
		}
		writeJSON(w, code, payload)
		return
	}
	finalState := jobFailed
	defer func() { s.jobs.finish(jb, finalState) }()
	if err2 := s.jobs.waitForStart(jb, lim.maxWait); err2 != nil {
		if errors.Is(err2, errQueueWait) {
			finalState = jobExpired
			code, message, retry := queueProblem(err2, lim)
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeJSON(w, code, withHelp(map[string]any{"ok": false, "error": message}, message))
			return
		}
		finalState = jobCancelled
		raw := errJobCancelled.Error()
		writeJSON(w, http.StatusOK, withHelp(map[string]any{"ok": false, "error": raw, "job_id": jb.ID, "cancelled": true}, raw))
		return
	}

	timeout := explainRunTimeout
	if configured := s.timeout(); configured < timeout {
		timeout = configured
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), timeout)
	defer cancel()
	s.jobs.setCancel(jb, cancel)
	s.jobs.setPhase(jb, "running", 0)

	started := time.Now()
	uri, release, openErr := connect.MongoURI(ctx, conn, bin)
	if openErr != nil {
		raw := openErr.Error()
		payload := withHelp(map[string]any{
			"ok":          false,
			"error":       raw,
			"job_id":      jb.ID,
			"duration_ms": time.Since(started).Milliseconds(),
		}, raw)
		writeJSON(w, http.StatusOK, payload)
		return
	}
	out, runErr := mongosh.Runner{Bin: bin, ReadOnly: conn.ReadOnly}.RunText(ctx, uri, script, mongosh.TextAuto)
	release()
	if runErr != nil {
		cancelled := errors.Is(runErr, mongosh.ErrCancelled)
		if cancelled {
			finalState = jobCancelled
		}
		raw := runErr.Error()
		payload := withHelp(map[string]any{
			"ok":          false,
			"error":       raw,
			"job_id":      jb.ID,
			"duration_ms": time.Since(started).Milliseconds(),
		}, raw)
		if cancelled {
			payload["cancelled"] = true
		}
		writeJSON(w, http.StatusOK, payload)
		return
	}
	rawPlan := ""
	for _, row := range out.Rows {
		if value, ok := row["plan"].(string); ok {
			rawPlan = value
			break
		}
	}
	plan, err := parseExplainPlan(rawPlan, s.explainThreshold(), norm)
	if err != nil {
		raw := err.Error()
		writeJSON(w, http.StatusOK, withHelp(map[string]any{
			"ok":          false,
			"error":       raw,
			"job_id":      jb.ID,
			"duration_ms": time.Since(started).Milliseconds(),
			"log":         logOf(out),
		}, raw))
		return
	}
	finalState = jobDone
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"job_id":      jb.ID,
		"plan":        plan,
		"fingerprint": fingerprint,
		"duration_ms": time.Since(started).Milliseconds(),
	})
}
