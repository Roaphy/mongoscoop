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

// A summary is a small, read-only aggregation built from the Shape sample.
// The page sends the chosen fields and metrics as data; this file checks every
// choice and writes the mongosh script. Nothing from the request is pasted
// into the script without escaping.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Roaphy/mongoscoop/internal/config"
	"github.com/Roaphy/mongoscoop/internal/connect"
	"github.com/Roaphy/mongoscoop/internal/export"
	"github.com/Roaphy/mongoscoop/internal/mongosh"
)

const (
	summaryMaxGroups    = 3
	summaryMaxMetrics   = 8
	summaryMaxFilters   = 50
	summaryMaxSort      = 3
	summaryMaxLimit     = 100000
	summaryDefaultLimit = 1000
)

// summaryGroup is one field to group by, with an optional UTC date bucket.
type summaryGroup struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"`
	Bucket  string `json:"bucket,omitempty"`
	InArray bool   `json:"in_array,omitempty"`
}

// summaryMetric is one calculation per group. Count needs no field.
type summaryMetric struct {
	Op      string `json:"op"`
	Path    string `json:"path,omitempty"`
	Kind    string `json:"kind,omitempty"`
	InArray bool   `json:"in_array,omitempty"`
}

// summaryFilter is one Search condition reused as an optional $match.
type summaryFilter struct {
	Path     string `json:"path"`
	Kind     string `json:"kind"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
}

// summarySort is one output column and its direction (1 or -1).
type summarySort struct {
	Key string `json:"key"`
	Dir int    `json:"dir"`
}

// summarySpec is everything the page chooses for one summary.
type summarySpec struct {
	Database   string          `json:"database"`
	Collection string          `json:"collection"`
	Groups     []summaryGroup  `json:"groups"`
	Metrics    []summaryMetric `json:"metrics"`
	Filters    []summaryFilter `json:"filters"`
	Join       string          `json:"join"`
	Sort       []summarySort   `json:"sort"`
	Limit      int             `json:"limit"`
}

// summaryBody is the request body of the script and preview endpoints.
type summaryBody struct {
	ConnectionID string      `json:"connection_id"`
	Summary      summarySpec `json:"summary"`
}

func weekStartName(value string) string {
	switch config.NormalizeWeekStart(value) {
	case config.WeekStartSunday:
		return "Sunday"
	case config.WeekStartSaturday:
		return "Saturday"
	default:
		return "Monday"
	}
}

// summaryColumn tells the page the output key, its readable label and what
// kind of column it is (group or metric).
type summaryColumn struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Role  string `json:"role"`
}

// summaryPlan is a checked summary and the script that runs it.
type summaryPlan struct {
	Database      string
	Collection    string
	Script        string
	ExplainScript string
	Columns       []summaryColumn
	Limit         int
}

// jsObj is an ordered JavaScript object, so generated scripts are readable and
// do not change order between runs.
type jsObj []jsPair

type jsPair struct {
	Key   string
	Value any
}

// jsRaw is a checked piece of JavaScript, such as ISODate("..."), written as is.
type jsRaw string

// buildSummary checks the request and writes the read-only pipeline script.
func buildSummary(spec summarySpec) (*summaryPlan, error) {
	return buildSummaryWithWeekStart(spec, config.DefaultWeekStart)
}

// buildSummaryWithWeekStart is buildSummary with the administrator's chosen
// first day of a UTC week (monday, sunday, or saturday).
func buildSummaryWithWeekStart(spec summarySpec, weekStart string) (*summaryPlan, error) {
	weekStart = config.NormalizeWeekStart(weekStart)
	spec.Database = strings.TrimSpace(spec.Database)
	spec.Collection = strings.TrimSpace(spec.Collection)
	if spec.Database == "" {
		return nil, errors.New("pick a database first")
	}
	if spec.Collection == "" {
		return nil, errors.New("pick a collection first")
	}
	if len(spec.Groups) == 0 {
		return nil, errors.New("pick at least one group field")
	}
	if len(spec.Groups) > summaryMaxGroups {
		return nil, fmt.Errorf("group by at most %d fields", summaryMaxGroups)
	}
	if len(spec.Metrics) == 0 {
		return nil, errors.New("pick at least one metric: count, sum, average, minimum, or maximum")
	}
	if len(spec.Metrics) > summaryMaxMetrics {
		return nil, fmt.Errorf("use at most %d metrics", summaryMaxMetrics)
	}
	if len(spec.Filters) > summaryMaxFilters {
		return nil, fmt.Errorf("use at most %d Search conditions", summaryMaxFilters)
	}
	if len(spec.Sort) > summaryMaxSort {
		return nil, fmt.Errorf("sort by at most %d columns", summaryMaxSort)
	}
	join := spec.Join
	if join == "" {
		join = "$and"
	}
	if join != "$and" && join != "$or" {
		return nil, errors.New("the Search conditions must combine with AND or OR")
	}
	limit := spec.Limit
	if limit == 0 {
		limit = summaryDefaultLimit
	}
	if limit < 1 || limit > summaryMaxLimit {
		return nil, fmt.Errorf("the summary limit must be between 1 and %d rows", summaryMaxLimit)
	}

	usedKeys := map[string]bool{}
	columns := make([]summaryColumn, 0, len(spec.Groups)+len(spec.Metrics))
	groupID := jsObj{}
	groupProject := jsObj{{Key: "_id", Value: 0}}
	seenGroups := map[string]bool{}

	for i, group := range spec.Groups {
		if err := validSummaryPath(group.Path); err != nil {
			return nil, fmt.Errorf("group field %d: %w", i+1, err)
		}
		if group.InArray {
			return nil, fmt.Errorf("cannot group on %q because it is inside an array; pick a scalar field outside an array", group.Path)
		}
		var expr any
		var base, label string
		switch group.Kind {
		case "text", "choice", "boolean":
			if group.Bucket != "" {
				return nil, fmt.Errorf("date buckets do not apply to the group field %q", group.Path)
			}
			if seenGroups[group.Path+"\x00"] {
				return nil, fmt.Errorf("group by the field %q only once", group.Path)
			}
			seenGroups[group.Path+"\x00"] = true
			expr = jsObj{{Key: "$ifNull", Value: []any{"$" + group.Path, nil}}}
			base = summaryKeyBase(group.Path)
			label = group.Path
		case "date":
			bucket := group.Bucket
			if bucket == "" {
				bucket = "day"
			}
			if bucket != "day" && bucket != "week" && bucket != "month" {
				return nil, fmt.Errorf("pick a date bucket of day, week, or month for %q", group.Path)
			}
			if seenGroups[group.Path+"\x00"+bucket] {
				return nil, fmt.Errorf("group by the field %q with the %s bucket only once", group.Path, bucket)
			}
			seenGroups[group.Path+"\x00"+bucket] = true
			// Missing and null dates form one null group, like grouping directly
			// on the field. The bucket always uses UTC boundaries.
			nullCheck := jsObj{{Key: "$eq", Value: []any{
				jsObj{{Key: "$ifNull", Value: []any{"$" + group.Path, nil}}}, nil,
			}}}
			truncArgs := jsObj{
				{Key: "date", Value: "$" + group.Path},
				{Key: "unit", Value: bucket},
				{Key: "timezone", Value: "UTC"},
			}
			if bucket == "week" {
				// $dateTrunc needs an explicit start day; use the administrator's
				// setting so every summary groups weeks the same way.
				truncArgs = append(truncArgs, jsPair{Key: "startOfWeek", Value: weekStart})
			}
			trunc := jsObj{{Key: "$dateTrunc", Value: truncArgs}}
			expr = jsObj{{Key: "$cond", Value: jsObj{
				{Key: "if", Value: nullCheck},
				{Key: "then", Value: nil},
				{Key: "else", Value: trunc},
			}}}
			base = summaryKeyBase(group.Path) + "_" + bucket
			if bucket == "week" {
				label = group.Path + " (week from " + weekStartName(weekStart) + ", UTC)"
			} else {
				label = group.Path + " (" + bucket + ", UTC)"
			}
		case "list", "object":
			return nil, fmt.Errorf("cannot group on %q because it is an array or object; pick a scalar field", group.Path)
		case "number":
			return nil, fmt.Errorf("cannot group on the numeric field %q; pick a text, choice, boolean, date, or id field", group.Path)
		default:
			return nil, fmt.Errorf("cannot group on %q: unsupported field type", group.Path)
		}
		key := uniqueSummaryKey(base, usedKeys)
		groupID = append(groupID, jsPair{Key: fmt.Sprintf("g%d", i), Value: expr})
		groupProject = append(groupProject, jsPair{Key: key, Value: "$_id." + fmt.Sprintf("g%d", i)})
		columns = append(columns, summaryColumn{Key: key, Label: label, Role: "group"})
	}

	groupStage := jsObj{{Key: "_id", Value: groupID}}
	metricProject := jsObj{}
	seenMetrics := map[string]bool{}
	for i, metric := range spec.Metrics {
		op := strings.ToLower(strings.TrimSpace(metric.Op))
		switch op {
		case "count":
			key := uniqueSummaryKey("count", usedKeys)
			groupStage = append(groupStage, jsPair{Key: key, Value: jsObj{{Key: "$sum", Value: 1}}})
			metricProject = append(metricProject, jsPair{Key: key, Value: 1})
			columns = append(columns, summaryColumn{Key: key, Label: "Count of rows", Role: "metric"})
			continue
		case "sum", "avg", "min", "max":
		case "distinct":
			return nil, errors.New("count distinct is not supported because it cannot be kept bounded; count rows, or group by the field")
		default:
			return nil, fmt.Errorf("metric %d: pick count, sum, average, minimum, or maximum", i+1)
		}
		if err := validSummaryPath(metric.Path); err != nil {
			return nil, fmt.Errorf("metric %d field: %w", i+1, err)
		}
		if metric.InArray {
			return nil, fmt.Errorf("cannot calculate %s on %q because it is inside an array; pick a numeric field outside an array", op, metric.Path)
		}
		if metric.Kind != "number" {
			return nil, fmt.Errorf("%s needs a numeric field, but %q is not numeric", op, metric.Path)
		}
		sig := op + "\x00" + metric.Path
		if seenMetrics[sig] {
			return nil, fmt.Errorf("use the %s metric on %q only once", op, metric.Path)
		}
		seenMetrics[sig] = true
		key := uniqueSummaryKey(op+"_"+summaryKeyBase(metric.Path), usedKeys)
		groupStage = append(groupStage, jsPair{Key: key, Value: jsObj{{Key: "$" + op, Value: "$" + metric.Path}}})
		metricProject = append(metricProject, jsPair{Key: key, Value: 1})
		columns = append(columns, summaryColumn{
			Key:   key,
			Label: summaryMetricLabel(op) + " of " + metric.Path,
			Role:  "metric",
		})
	}
	for _, pair := range metricProject {
		groupProject = append(groupProject, pair)
	}

	var stages []any
	match, used, err := buildSummaryMatch(spec.Filters, join)
	if err != nil {
		return nil, err
	}
	if used {
		stages = append(stages, jsObj{{Key: "$match", Value: match}})
	}
	stages = append(stages, jsObj{{Key: "$group", Value: groupStage}})
	stages = append(stages, jsObj{{Key: "$project", Value: groupProject}})

	if len(spec.Sort) > 0 {
		sortObj := jsObj{}
		byKey := map[string]bool{}
		for _, col := range columns {
			byKey[col.Key] = true
		}
		seenSort := map[string]bool{}
		for _, item := range spec.Sort {
			if item.Key == "" {
				return nil, errors.New("pick a summary column to sort by")
			}
			if !byKey[item.Key] {
				return nil, fmt.Errorf("cannot sort by %q: pick one of the summary columns", item.Key)
			}
			if seenSort[item.Key] {
				return nil, fmt.Errorf("sort by %q only once", item.Key)
			}
			if item.Dir != 1 && item.Dir != -1 {
				return nil, errors.New("the summary sort direction must be ascending or descending")
			}
			seenSort[item.Key] = true
			sortObj = append(sortObj, jsPair{Key: item.Key, Value: item.Dir})
		}
		stages = append(stages, jsObj{{Key: "$sort", Value: sortObj}})
	}
	stages = append(stages, jsObj{{Key: "$limit", Value: limit}})

	var stagesText strings.Builder
	for i, stage := range stages {
		stagesText.WriteString("  ")
		writeSummaryJS(&stagesText, stage, 1)
		if i < len(stages)-1 {
			stagesText.WriteString(",")
		}
		stagesText.WriteString("\n")
	}

	var script strings.Builder
	script.WriteString("// mongoscoop summary — built from the Shape sample.\n")
	script.WriteString("// Read only: only $match, $group, $project, $sort and $limit are used.\n")
	script.WriteString("const database = db.getSiblingDB(" + summaryJSString(spec.Database) + ");\n")
	script.WriteString("const pipeline = [\n")
	script.WriteString(stagesText.String())
	script.WriteString("];\n")
	script.WriteString("const rows = database.getCollection(" + summaryJSString(spec.Collection) + ").aggregate(pipeline).toArray();\n")
	script.WriteString("emit(rows);\n")

	var explain strings.Builder
	explain.WriteString("// mongoscoop explain — read only\n")
	explain.WriteString("const database = db.getSiblingDB(" + summaryJSString(spec.Database) + ");\n")
	explain.WriteString("const pipeline = [\n")
	explain.WriteString(stagesText.String())
	explain.WriteString("];\n")
	explain.WriteString("const plan = database.getCollection(" + summaryJSString(spec.Collection) + ").aggregate(pipeline).explain(\"executionStats\");\n")
	explain.WriteString("emit([{ plan: JSON.stringify(plan) }]);\n")

	return &summaryPlan{
		Database:      spec.Database,
		Collection:    spec.Collection,
		Script:        script.String(),
		ExplainScript: explain.String(),
		Columns:       columns,
		Limit:         limit,
	}, nil
}

func summaryMetricLabel(op string) string {
	switch op {
	case "sum":
		return "Sum"
	case "avg":
		return "Average"
	case "min":
		return "Minimum"
	case "max":
		return "Maximum"
	}
	return op
}

// summaryKeyBase turns a field path into a simple output column key.
func summaryKeyBase(path string) string {
	var b strings.Builder
	for _, r := range path {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	key := strings.Trim(b.String(), "_")
	if key == "" {
		key = "field"
	}
	if key[0] >= '0' && key[0] <= '9' {
		key = "f_" + key
	}
	if key == "_id" {
		key = "group_id"
	}
	return key
}

func uniqueSummaryKey(base string, used map[string]bool) string {
	if !used[base] {
		used[base] = true
		return base
	}
	for i := 2; ; i++ {
		key := base + "_" + strconv.Itoa(i)
		if !used[key] {
			used[key] = true
			return key
		}
	}
}

func validSummaryPath(path string) error {
	if path == "" {
		return errors.New("pick a field first")
	}
	if len(path) > 200 {
		return errors.New("the field name is too long")
	}
	if strings.Contains(path, "[]") {
		return errors.New("pick a plain field path, without []")
	}
	for _, r := range path {
		if r < 0x20 || r == 0x7f {
			return errors.New("the field name holds a control character")
		}
	}
	for _, part := range strings.Split(path, ".") {
		if part == "" {
			return errors.New("the field path has an empty part")
		}
		if strings.HasPrefix(part, "$") {
			return errors.New("field names cannot start with $")
		}
	}
	return nil
}

var summaryFilterOps = map[string]map[string]bool{
	"text":    {"is": true, "not": true, "contains": true, "starts": true, "empty": true},
	"choice":  {"is": true, "not": true},
	"number":  {"is": true, "gt": true, "lt": true, "not": true},
	"date":    {"on": true, "after": true, "before": true},
	"boolean": {"is": true, "not": true},
	"list":    {"has": true},
}

// buildSummaryMatch turns the Search conditions into one $match object.
func buildSummaryMatch(filters []summaryFilter, join string) (any, bool, error) {
	clauses := make([]any, 0, len(filters))
	for i, filter := range filters {
		if err := validSummaryPath(filter.Path); err != nil {
			return nil, false, fmt.Errorf("Search condition %d field: %w", i+1, err)
		}
		allowed, known := summaryFilterOps[filter.Kind]
		if !known {
			if filter.Kind == "object" {
				return nil, false, fmt.Errorf("cannot filter on the object field %q; pick a scalar field or a dotted path", filter.Path)
			}
			return nil, false, fmt.Errorf("Search condition %d: unsupported field type", i+1)
		}
		if !allowed[filter.Operator] {
			return nil, false, fmt.Errorf("Search condition %d: the %s operator cannot be used on %q", i+1, filter.Operator, filter.Path)
		}
		// This is the same rule the Search card uses: empty and is-not rows
		// count without a value, and other rows need a value.
		active := filter.Operator == "empty" || filter.Operator == "not" || filter.Value != ""
		if !active {
			continue
		}
		cond, err := summaryFilterCondition(filter)
		if err != nil {
			return nil, false, fmt.Errorf("Search condition %d (%s): %w", i+1, filter.Path, err)
		}
		clauses = append(clauses, jsObj{{Key: filter.Path, Value: cond}})
	}
	switch len(clauses) {
	case 0:
		return nil, false, nil
	case 1:
		return clauses[0], true, nil
	default:
		return jsObj{{Key: join, Value: clauses}}, true, nil
	}
}

func summaryFilterCondition(filter summaryFilter) (any, error) {
	value := filter.Value
	switch filter.Kind {
	case "number":
		if filter.Operator == "not" && strings.TrimSpace(value) == "" {
			// The Search card writes a missing value on "is not" as null.
			return nil, nil
		}
		number, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
			return nil, fmt.Errorf("enter a number, not %q", value)
		}
		switch filter.Operator {
		case "gt":
			return jsObj{{Key: "$gt", Value: number}}, nil
		case "lt":
			return jsObj{{Key: "$lt", Value: number}}, nil
		case "not":
			return jsObj{{Key: "$ne", Value: number}}, nil
		default:
			return number, nil
		}
	case "date":
		day, err := time.Parse("2006-01-02", strings.TrimSpace(value))
		if err != nil {
			return nil, errors.New("enter a date as YYYY-MM-DD")
		}
		start := jsRaw("ISODate(" + summaryJSString(day.UTC().Format("2006-01-02")+"T00:00:00Z") + ")")
		switch filter.Operator {
		case "after":
			return jsObj{{Key: "$gte", Value: start}}, nil
		case "before":
			return jsObj{{Key: "$lt", Value: start}}, nil
		default:
			next := day.UTC().AddDate(0, 0, 1).Format("2006-01-02")
			end := jsRaw("ISODate(" + summaryJSString(next+"T00:00:00Z") + ")")
			return jsObj{{Key: "$gte", Value: start}, {Key: "$lt", Value: end}}, nil
		}
	case "boolean":
		return filter.Operator != "not", nil
	case "list":
		return value, nil
	default: // text and choice
		switch filter.Operator {
		case "empty":
			return jsObj{{Key: "$in", Value: []any{nil, ""}}}, nil
		case "contains":
			return jsObj{{Key: "$regex", Value: regexp.QuoteMeta(value)}, {Key: "$options", Value: "i"}}, nil
		case "starts":
			return jsObj{{Key: "$regex", Value: "^" + regexp.QuoteMeta(value)}, {Key: "$options", Value: "i"}}, nil
		case "not":
			return jsObj{{Key: "$ne", Value: value}}, nil
		default:
			return value, nil
		}
	}
}

// summaryJSString writes a JavaScript string literal with JSON escaping, so
// quotes, backslashes, line breaks and script tags cannot leave the string.
func summaryJSString(value string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return strconv.Quote(value)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// writeSummaryJS writes a checked value as JavaScript. Objects keep the order
// of their keys; arrays of plain values stay on one line for readability.
func writeSummaryJS(b *strings.Builder, value any, depth int) {
	switch typed := value.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if typed {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case int:
		b.WriteString(strconv.Itoa(typed))
	case float64:
		b.WriteString(strconv.FormatFloat(typed, 'f', -1, 64))
	case string:
		b.WriteString(summaryJSString(typed))
	case jsRaw:
		b.WriteString(string(typed))
	case jsObj:
		if len(typed) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, pair := range typed {
			b.WriteString(strings.Repeat("  ", depth+1))
			b.WriteString(summaryJSString(pair.Key))
			b.WriteString(": ")
			writeSummaryJS(b, pair.Value, depth+1)
			if i < len(typed)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(strings.Repeat("  ", depth))
		b.WriteString("}")
	case []any:
		if len(typed) == 0 {
			b.WriteString("[]")
			return
		}
		plain := true
		for _, item := range typed {
			switch item.(type) {
			case nil, bool, int, float64, string, jsRaw:
			default:
				plain = false
			}
		}
		if plain {
			b.WriteString("[")
			for i, item := range typed {
				if i > 0 {
					b.WriteString(", ")
				}
				writeSummaryJS(b, item, depth)
			}
			b.WriteString("]")
			return
		}
		b.WriteString("[\n")
		for i, item := range typed {
			b.WriteString(strings.Repeat("  ", depth+1))
			writeSummaryJS(b, item, depth+1)
			if i < len(typed)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(strings.Repeat("  ", depth))
		b.WriteString("]")
	default:
		b.WriteString("null")
	}
}

type summaryRequest struct {
	plan *summaryPlan
	conn config.Connection
	bin  string
	me   viewer
}

// summaryPlanForRequest checks the sign-in, the data source and the choices.
// It writes the error answer itself when the request cannot continue.
func (s *Server) summaryPlanForRequest(w http.ResponseWriter, r *http.Request) (summaryRequest, bool) {
	var body summaryBody
	if !decodeJSON(w, r, &body) {
		return summaryRequest{}, false
	}
	conn, bin, ok := s.shapeTarget(w, r, shapeBody{ConnectionID: body.ConnectionID})
	if !ok {
		return summaryRequest{}, false
	}
	if strings.TrimSpace(body.Summary.Database) == "" {
		body.Summary.Database = conn.DatabaseName()
	}
	plan, err := buildSummaryWithWeekStart(body.Summary, s.weekStart())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return summaryRequest{}, false
	}
	if max := s.maxRows(); max > 0 && plan.Limit > max {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("the summary limit is at most %d rows on this server", max))
		return summaryRequest{}, false
	}
	if _, err := conn.URI(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return summaryRequest{}, false
	}
	return summaryRequest{plan: plan, conn: conn, bin: bin, me: viewerOf(r)}, true
}

// handleSummaryScript writes the generated pipeline only. It reads no data,
// so the page can update the code as the choices change without opening the
// database or queueing a job.
func (s *Server) handleSummaryScript(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	req, ok := s.summaryPlanForRequest(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"script":  req.plan.Script,
		"columns": req.plan.Columns,
	})
}

// handleSummaryPreview paints the first rows with the same queue, timeout and
// row limit as a normal run. It saves no file and writes nothing.
func (s *Server) handleSummaryPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	req, ok := s.summaryPlanForRequest(w, r)
	if !ok {
		return
	}
	lim := s.jobLimits()
	label := "Summary " + req.plan.Database + "." + req.plan.Collection
	jb, err := s.jobs.submit(req.me.Username, "summary", label, req.conn.Name, lim)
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
	if err := s.jobs.waitForStart(jb, lim.maxWait); err != nil {
		if errors.Is(err, errQueueWait) {
			finalState = jobExpired
			code, message, retry := queueProblem(err, lim)
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeJSON(w, code, withHelp(map[string]any{"ok": false, "error": message}, message))
			return
		}
		finalState = jobCancelled
		raw := errJobCancelled.Error()
		payload := withHelp(map[string]any{"ok": false, "error": raw, "job_id": jb.ID, "cancelled": true}, raw)
		writeJSON(w, http.StatusOK, payload)
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), s.timeout())
	defer cancel()
	s.jobs.setCancel(jb, cancel)
	s.jobs.setPhase(jb, "running", 0)

	started := time.Now()
	out, runErr := func() (*mongosh.Output, error) {
		uri, release, err := connect.MongoURI(ctx, req.conn, req.bin)
		if err != nil {
			return nil, err
		}
		defer release()
		return mongosh.Runner{Bin: req.bin, ReadOnly: req.conn.ReadOnly}.RunText(ctx, uri, req.plan.Script, mongosh.TextAuto)
	}()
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
			"log":         logOf(out),
		}, raw)
		if cancelled {
			payload["cancelled"] = true
		}
		writeJSON(w, http.StatusOK, payload)
		return
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		finalState = jobCancelled
		raw := errJobCancelled.Error()
		writeJSON(w, http.StatusOK, withHelp(map[string]any{
			"ok": false, "error": raw, "job_id": jb.ID, "cancelled": true,
			"duration_ms": time.Since(started).Milliseconds(),
		}, raw))
		return
	}
	if limit := s.maxRows(); limit > 0 && len(out.Rows) > limit {
		raw := fmt.Sprintf("this result has %d rows and the limit is %d. Add a filter, or ask the administrator to raise the limit.", len(out.Rows), limit)
		writeJSON(w, http.StatusBadRequest, withHelp(map[string]any{
			"ok": false, "error": raw, "job_id": jb.ID,
			"duration_ms": time.Since(started).Milliseconds(),
		}, raw))
		return
	}

	keys := make([]string, len(req.plan.Columns))
	for i, col := range req.plan.Columns {
		keys[i] = col.Key
	}
	rowCount := len(out.Rows)
	payload := map[string]any{
		"ok":          true,
		"job_id":      jb.ID,
		"script":      req.plan.Script,
		"columns":     req.plan.Columns,
		"rows":        export.Records(out.Rows, keys, s.previewRows()),
		"row_count":   rowCount,
		"log":         out.Log,
		"duration_ms": time.Since(started).Milliseconds(),
	}
	if rowCount == 0 {
		payload["empty_note"] = "No documents matched this summary. Change the Search conditions or pick another group field."
	}
	finalState = jobDone
	writeJSON(w, http.StatusOK, payload)
}
