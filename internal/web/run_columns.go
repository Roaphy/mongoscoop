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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/Roaphy/mongoscoop/internal/export"
)

const (
	maxRunColumns        = 200
	maxColumnNameRunes   = 120
	maxColumnHeaderBytes = 64 << 10
)

// runColumn is one column in a saved run layout. Source is the flattened key
// from the script result; Name is the header shown in the file.
type runColumn struct {
	Source string `json:"source"`
	Name   string `json:"name"`
}

// runRowsFile is the private canonical row store of a run. It never leaves the
// runs folder through an API or a download.
type runRowsFile struct {
	Columns []string         `json:"columns"`
	Rows    []map[string]any `json:"rows"`
}

// defaultColumnLayout keeps every column of a fresh run in its original order,
// with the same name as the source column.
func defaultColumnLayout(columns []string) []runColumn {
	if len(columns) == 0 {
		return nil
	}
	layout := make([]runColumn, 0, len(columns))
	for _, column := range columns {
		layout = append(layout, runColumn{Source: column, Name: column})
	}
	return layout
}

// encodeRunRows writes the canonical rows with their original column order.
func encodeRunRows(columns []string, rows []map[string]any) ([]byte, error) {
	if columns == nil {
		columns = []string{}
	}
	if rows == nil {
		rows = []map[string]any{}
	}
	return json.Marshal(runRowsFile{Columns: columns, Rows: rows})
}

// readRows reads the canonical rows and keeps numbers as json.Number, so a long
// integer keeps every digit and a plain number stays numeric.
func (rs *runStore) readRows(id string) (runRowsFile, error) {
	data, err := os.ReadFile(rs.rowsPath(id))
	if err != nil {
		return runRowsFile{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var stored runRowsFile
	if err := decoder.Decode(&stored); err != nil {
		return runRowsFile{}, err
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return runRowsFile{}, errors.New("unexpected data after the saved rows")
	}
	if stored.Columns == nil {
		stored.Columns = []string{}
	}
	return stored, nil
}

// validateRunLayout checks a requested layout against the run's source columns.
// It returns the cleaned layout and a clear problem for a 400 answer.
func validateRunLayout(layout []runColumn, available []string) ([]runColumn, string) {
	if len(layout) == 0 {
		return nil, "pick at least one column"
	}
	if len(layout) > maxRunColumns {
		return nil, fmt.Sprintf("too many columns: a layout can hold at most %d", maxRunColumns)
	}
	known := make(map[string]bool, len(available))
	for _, source := range available {
		known[source] = true
	}
	seenSource := make(map[string]bool, len(layout))
	seenName := make(map[string]bool, len(layout))
	totalHeaderBytes := 0
	cleaned := make([]runColumn, 0, len(layout))
	for _, item := range layout {
		source := item.Source
		if !known[source] {
			return nil, "unknown column: " + source
		}
		if seenSource[source] {
			return nil, "column listed more than once: " + source
		}
		seenSource[source] = true
		name := strings.TrimSpace(item.Name)
		if name == "" {
			return nil, "column names cannot be empty"
		}
		if utf8.RuneCountInString(name) > maxColumnNameRunes {
			return nil, fmt.Sprintf("column name is too long: at most %d characters", maxColumnNameRunes)
		}
		key := strings.ToLower(name)
		if seenName[key] {
			return nil, "duplicate column name: " + name + " (column names are not case-sensitive)"
		}
		seenName[key] = true
		totalHeaderBytes += len(name)
		if totalHeaderBytes > maxColumnHeaderBytes {
			return nil, "the column names are too long together"
		}
		cleaned = append(cleaned, runColumn{Source: source, Name: name})
	}
	return cleaned, ""
}

// layoutTable turns a layout and canonical rows into header names and rows
// keyed by those header names. Missing source fields become blank cells.
func layoutTable(layout []runColumn, rows []map[string]any) ([]string, []map[string]any) {
	headers := make([]string, len(layout))
	for i, column := range layout {
		headers[i] = column.Name
	}
	flatRows := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		flat := export.Row(row)
		out := make(map[string]any, len(layout))
		for _, column := range layout {
			out[column.Name] = flat[column.Source]
		}
		flatRows = append(flatRows, out)
	}
	return headers, flatRows
}

// handleRunColumns saves a column layout for a finished run. Only the owner or
// an administrator may change it; the query is never run again.
func (s *Server) handleRunColumns(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID      string      `json:"id"`
		Columns []runColumn `json:"columns"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	me := viewerOf(r)
	id := strings.TrimSpace(body.ID)
	if !validRunID(id) {
		writeError(w, http.StatusBadRequest, "say which run to set columns for")
		return
	}
	record, ok := s.runs.get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "no such run")
		return
	}
	if !canDeleteRun(me, record) {
		writeError(w, http.StatusForbidden, "only the person who ran it or an administrator can change the columns")
		return
	}
	available, err := s.runs.readRowColumns(id)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusConflict, "the saved rows for this run are missing; the current download is unchanged")
			return
		}
		writeError(w, http.StatusInternalServerError, "cannot read the saved rows of this run: "+err.Error())
		return
	}
	layout, problem := validateRunLayout(body.Columns, available)
	if problem != "" {
		writeError(w, http.StatusBadRequest, problem)
		return
	}
	updated, ok, err := s.runs.setColumnLayout(id, layout)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the column layout: "+err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "no such run")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "run": updated})
}

// rebuiltRunTable returns the saved rows laid out with the run's current column
// layout. A run without a private row store keeps its original file instead.
func (s *Server) rebuiltRunTable(record runRecord) ([]string, []map[string]any, bool) {
	if len(record.ColumnLayout) == 0 {
		return nil, nil, false
	}
	stored, err := s.runs.readRows(record.ID)
	if err != nil {
		return nil, nil, false
	}
	headers, rows := layoutTable(record.ColumnLayout, stored.Rows)
	return headers, rows, true
}

// serveRunDownload writes a rebuilt run file with no client cache, so a layout
// change is visible on the next download of the same link.
func serveRunDownload(w http.ResponseWriter, r *http.Request, record runRecord, name, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, record.StartedAt, bytes.NewReader(body))
}
