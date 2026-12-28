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
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Roaphy/mongoscoop/internal/config"
	"github.com/Roaphy/mongoscoop/internal/export"
	"github.com/Roaphy/mongoscoop/internal/mongosh"
)

const rowsJSONLVersion = `{"version":2}`

// exportsStreaming reports whether the bounded streaming path is enabled. It
// is off by default; turning exports.streaming back to false is the kill switch
// to the existing in-memory path.
func (s *Server) exportsStreaming() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg != nil && s.cfg.Exports.Streaming
}

// jsonlRowsIterator reads a canonical .rows.jsonl file one row at a time. The
// first line is a version marker; every later line is one JSON object.
func jsonlRowsIterator(path string) (export.NextRow, func(), error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	reader := bufio.NewReaderSize(file, 64<<10)
	first, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		_ = file.Close()
		return nil, nil, err
	}
	if strings.TrimSpace(first) != rowsJSONLVersion {
		_ = file.Close()
		return nil, nil, errors.New("the saved rows file has no version marker")
	}
	next := func() (map[string]any, bool, error) {
		for {
			line, readErr := reader.ReadString('\n')
			if len(line) == 0 && errors.Is(readErr, io.EOF) {
				return nil, false, nil
			}
			if readErr != nil && !errors.Is(readErr, io.EOF) {
				return nil, false, readErr
			}
			line = strings.TrimSpace(line)
			if line == "" {
				if errors.Is(readErr, io.EOF) {
					return nil, false, nil
				}
				continue
			}
			decoder := json.NewDecoder(strings.NewReader(line))
			decoder.UseNumber()
			var row map[string]any
			if err := decoder.Decode(&row); err != nil {
				return nil, false, err
			}
			return row, true, nil
		}
	}
	return next, func() { _ = file.Close() }, nil
}

// executeStreamingRun is the exports.streaming enabled path. mongosh writes
// row batches through a bounded channel; the consumer writes canonical
// .rows.jsonl incrementally and builds the CSV or XLSX from that file with a
// streaming writer, so the full row set never sits in memory.
func (s *Server) executeStreamingRun(jb *job, p runParams, ctx context.Context, started time.Time) (string, int, map[string]any, int) {
	label := p.label
	if label == "" {
		label = p.conn.Name
	}
	record := runRecord{
		ID:               newRunID(),
		Label:            label,
		Connection:       p.conn.Name,
		StartedAt:        started.UTC(),
		Owner:            p.me.Username,
		Visibility:       config.SharePrivate,
		Excel:            !p.csvFile,
		DurationMS:       0,
		ColumnLayout:     nil,
		AvailableColumns: nil,
	}
	fail := func(action, raw string, status int, extra map[string]any) (string, int, map[string]any, int) {
		logAuditFailure(s.audit.add(auditEntry{
			At: time.Now(), Username: p.me.Username,
			Action: action, Detail: auditErrorDetail(p.conn.Name, raw),
		}))
		payload := map[string]any{
			"ok": false, "error": raw, "job_id": jb.ID,
			"duration_ms": time.Since(started).Milliseconds(), "retry_count": 0,
		}
		for key, value := range extra {
			payload[key] = value
		}
		return jobFailed, status, payload, 0
	}

	if err := os.MkdirAll(s.runs.dir, 0o700); err != nil {
		return fail("run failed", "cannot save the file: "+err.Error(), 500, nil)
	}
	rowsTmp, err := os.CreateTemp(s.runs.dir, ".stream-rows-*.tmp")
	if err != nil {
		return fail("run failed", "cannot save the file: "+err.Error(), 500, nil)
	}
	rowsPath := rowsTmp.Name()
	defer func() { _ = os.Remove(rowsPath) }()
	if err2 := rowsTmp.Chmod(0o600); err2 != nil {
		_ = rowsTmp.Close()
		return fail("run failed", "cannot save the file: "+err2.Error(), 500, nil)
	}
	rowsWriter := bufio.NewWriterSize(rowsTmp, 64<<10)
	if _, err2 := io.WriteString(rowsWriter, rowsJSONLVersion+"\n"); err2 != nil {
		_ = rowsTmp.Close()
		return fail("run failed", "cannot save the rows for this run: "+err2.Error(), 500, nil)
	}

	maxRows := s.maxRows()
	previewLimit := s.previewRows()
	union := map[string]bool{}
	var hintColumns []string
	preview := make([]map[string]any, 0, previewLimit)
	rowCount := 0
	written := 0
	nextDiskCheck := 8 << 20
	rowSink := func(row map[string]any) error {
		encoded, encErr := json.Marshal(row)
		if encErr != nil {
			return fmt.Errorf("cannot save the rows for this run: %w", encErr)
		}
		if _, writeErr := rowsWriter.Write(encoded); writeErr != nil {
			return fmt.Errorf("cannot save the rows for this run: %w", writeErr)
		}
		if writeErr := rowsWriter.WriteByte('\n'); writeErr != nil {
			return fmt.Errorf("cannot save the rows for this run: %w", writeErr)
		}
		written += len(encoded) + 1
		if written >= nextDiskCheck {
			if diskErr := s.checkDiskSpace(uint64(written) + 4096); diskErr != nil {
				return diskErr
			}
			nextDiskCheck = written + (8 << 20)
		}
		for key := range export.Row(row) {
			union[key] = true
		}
		if len(preview) < previewLimit {
			preview = append(preview, row)
		}
		rowCount++
		return nil
	}
	columnSink := func(newColumns []string) error {
		for _, name := range newColumns {
			if strings.TrimSpace(name) != "" {
				hintColumns = append(hintColumns, name)
			}
		}
		return nil
	}

	out, streamErr := mongosh.Runner{Bin: p.bin, ReadOnly: p.conn.ReadOnly}.RunStream(
		ctx, p.uri, p.code, p.textOption, mongosh.StreamOptions{
			MaxRows: maxRows, Row: rowSink, Columns: columnSink,
		})
	flushErr := rowsWriter.Flush()
	if flushErr == nil {
		flushErr = rowsTmp.Sync()
	}
	closeErr := rowsTmp.Close()
	if streamErr == nil && flushErr != nil {
		streamErr = fmt.Errorf("cannot save the rows for this run: %w", flushErr)
	}
	if streamErr == nil && closeErr != nil {
		streamErr = fmt.Errorf("cannot save the rows for this run: %w", closeErr)
	}
	if streamErr != nil {
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(streamErr, mongosh.ErrCancelled) {
			raw := errJobCancelled.Error()
			return fail("run cancelled", raw, 200, map[string]any{"cancelled": true, "log": logOf(out)})
		}
		var limitErr *mongosh.RowLimitError
		if errors.As(streamErr, &limitErr) {
			final, status, payload, _ := fail("run failed", streamErr.Error(), 400, map[string]any{"log": logOf(out)})
			return final, status, payload, 0
		}
		raw := streamErr.Error()
		if strings.Contains(raw, "not enough free disk space") {
			_ = s.runs.addFailed(record, raw)
			return fail("run failed", raw, 507, map[string]any{"failed": true})
		}
		final, status, payload, _ := fail("run failed", raw, 200, map[string]any{"log": logOf(out)})
		return final, status, payload, 0
	}

	columns := export.ColumnsFromKeys(union, hintColumns)
	s.jobs.setPhase(jb, "building", rowCount)

	outTmp, err := os.CreateTemp(s.runs.dir, ".stream-out-*.tmp")
	if err != nil {
		return fail("run failed", "cannot build the export file: "+err.Error(), 500, nil)
	}
	outPath := outTmp.Name()
	defer func() { _ = os.Remove(outPath) }()
	if err2 := outTmp.Chmod(0o600); err2 != nil {
		_ = outTmp.Close()
		return fail("run failed", "cannot build the export file: "+err2.Error(), 500, nil)
	}
	next, closeRows, err := jsonlRowsIterator(rowsPath)
	if err != nil {
		_ = outTmp.Close()
		return fail("run failed", "cannot read the saved rows: "+err.Error(), 500, nil)
	}
	outBuf := bufio.NewWriterSize(outTmp, 64<<10)
	if p.csvFile {
		err = export.StreamCSV(outBuf, columns, next, false)
	} else {
		err = export.StreamXLSX(outBuf, columns, next)
	}
	closeRows()
	if err == nil {
		err = outBuf.Flush()
	}
	if err == nil {
		err = outTmp.Sync()
	}
	closeErr = outTmp.Close()
	if err == nil && closeErr != nil {
		err = closeErr
	}
	if err != nil {
		kind := "XLSX"
		if p.csvFile {
			kind = "CSV"
		}
		return fail("run failed", "cannot build the "+kind+" file: "+err.Error(), 500, nil)
	}

	rowsInfo, err := os.Stat(rowsPath)
	if err != nil {
		return fail("run failed", "cannot save the rows for this run: "+err.Error(), 500, nil)
	}
	outInfo, err := os.Stat(outPath)
	if err != nil {
		return fail("run failed", "cannot save the file: "+err.Error(), 500, nil)
	}
	record.Rows = rowCount
	record.Columns = len(columns)
	record.DurationMS = time.Since(started).Milliseconds()
	record.ColumnLayout = defaultColumnLayout(columns)
	record.AvailableColumns = append([]string(nil), columns...)
	need := uint64(rowsInfo.Size() + outInfo.Size() + 4096)
	if err := s.checkDiskSpace(need); err != nil {
		_ = s.runs.addFailed(record, err.Error())
		return fail("run failed", err.Error(), 507, map[string]any{"failed": true})
	}
	s.jobs.setPhase(jb, "saving", rowCount)
	s.runs.setKeep(s.keepRuns())
	if err := s.runs.begin(record); err != nil {
		return fail("run failed", "cannot save the file: "+err.Error(), 500, nil)
	}
	if err := s.runs.addStreamingFiles(record, outPath, rowsPath); err != nil {
		reason := "cannot save the file: " + err.Error()
		_ = s.runs.failRun(record.ID, reason)
		return fail("run failed", reason, 500, nil)
	}

	fileType := "xlsx"
	if p.csvFile {
		fileType = "csv"
	}
	logAuditFailure(s.audit.add(auditEntry{
		At: time.Now(), Username: p.me.Username, Action: "export completed", Target: record.ID,
		Detail: fmt.Sprintf("run %s on %s: %d rows, %d columns, %s file", record.ID, p.conn.Name, rowCount, len(columns), fileType),
		Metadata: map[string]any{
			"run_id": record.ID, "connection": p.conn.Name,
			"script_id": p.scriptID, "script_name": label,
			"rows": rowCount, "columns": len(columns),
			"file_type": fileType, "duration_ms": record.DurationMS,
			"retry_count": 0,
		},
	}))
	payload := map[string]any{
		"ok":            true,
		"job_id":        jb.ID,
		"run":           record,
		"columns":       columns,
		"rows":          export.Records(preview, columns, previewLimit),
		"row_count":     rowCount,
		"log":           out.Log,
		"retry_count":   0,
		"text_fallback": out.TextFallback,
		"download":      "/api/runs/" + record.ID + "/csv",
	}
	return jobDone, 200, payload, rowCount
}

// readRowColumns returns the source columns of a run from either the new JSONL
// row store or the legacy .rows.json store.
func (rs *runStore) readRowColumns(id string) ([]string, error) {
	if _, err := os.Stat(rs.rowsJSONLPath(id)); err == nil {
		next, closeFn, err := jsonlRowsIterator(rs.rowsJSONLPath(id))
		if err != nil {
			return nil, err
		}
		defer closeFn()
		union := map[string]bool{}
		for {
			row, ok, err := next()
			if err != nil {
				return nil, err
			}
			if !ok {
				break
			}
			for key := range export.Row(row) {
				union[key] = true
			}
		}
		return export.ColumnsFromKeys(union, nil), nil
	}
	stored, err := rs.readRows(id)
	if err != nil {
		return nil, err
	}
	return stored.Columns, nil
}

// rowsIterator streams the saved rows of a run for a rebuilt download. Legacy
// .rows.json files are read once and iterated; new .rows.jsonl files stream.
func (rs *runStore) rowsIterator(id string) (export.NextRow, func(), error) {
	if _, err := os.Stat(rs.rowsJSONLPath(id)); err == nil {
		return jsonlRowsIterator(rs.rowsJSONLPath(id))
	}
	stored, err := rs.readRows(id)
	if err != nil {
		return nil, nil, err
	}
	i := 0
	return func() (map[string]any, bool, error) {
		if i >= len(stored.Rows) {
			return nil, false, nil
		}
		row := stored.Rows[i]
		i++
		return row, true, nil
	}, func() {}, nil
}

// rebuildRunFile writes a run with its current column layout into a private
// temp file using the streaming exporters. The caller serves and removes it.
func (s *Server) rebuildRunFile(record runRecord) (*os.File, error) {
	nextRows, closeRows, err := s.runs.rowsIterator(record.ID)
	if err != nil {
		return nil, err
	}
	defer closeRows()
	if err2 := os.MkdirAll(s.runs.dir, 0o700); err2 != nil {
		return nil, err2
	}
	tmp, err := os.CreateTemp(s.runs.dir, ".rebuild-*.tmp")
	if err != nil {
		return nil, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			name := tmp.Name()
			_ = tmp.Close()
			_ = os.Remove(name)
		}
	}()
	if err2 := tmp.Chmod(0o600); err2 != nil {
		return nil, err2
	}
	headers := make([]string, len(record.ColumnLayout))
	for i, column := range record.ColumnLayout {
		headers[i] = column.Name
	}
	layout := record.ColumnLayout
	next := func() (map[string]any, bool, error) {
		row, ok, nextErr := nextRows()
		if nextErr != nil || !ok {
			return nil, ok, nextErr
		}
		flat := export.Row(row)
		out := make(map[string]any, len(layout))
		for _, column := range layout {
			out[column.Name] = flat[column.Source]
		}
		return out, true, nil
	}
	buf := bufio.NewWriterSize(tmp, 64<<10)
	if record.Excel {
		err = export.StreamXLSX(buf, headers, next)
	} else {
		err = export.StreamCSV(buf, headers, next, false)
	}
	if err == nil {
		err = buf.Flush()
	}
	if err == nil {
		err = tmp.Sync()
	}
	if err != nil {
		return nil, err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	cleanup = false
	return tmp, nil
}

// addStreamingFiles moves a finished streaming export and its canonical JSONL
// rows into the runs folder, then updates the index. Temp names are in the
// same folder, so the renames are atomic.
func (rs *runStore) addStreamingFiles(record runRecord, outputTmp, rowsTmp string) error {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if err := os.MkdirAll(rs.dir, 0o700); err != nil {
		return err
	}
	target := rs.path(record)
	if err := os.Rename(outputTmp, target); err != nil {
		return err
	}
	cleanup := func() {
		_ = os.Remove(target)
		_ = os.Remove(rs.rowsJSONLPath(record.ID))
	}
	if err := os.Rename(rowsTmp, rs.rowsJSONLPath(record.ID)); err != nil {
		cleanup()
		return err
	}
	runs, err := rs.load()
	if err != nil {
		runs = []runRecord{}
	}
	record.Status = ""
	record.FailureReason = ""
	replaced := false
	for i := range runs {
		if runs[i].ID == record.ID {
			runs[i] = record
			replaced = true
			break
		}
	}
	if !replaced {
		runs = append([]runRecord{record}, runs...)
	}
	limit := rs.limit()
	if len(runs) > limit {
		for _, old := range runs[limit:] {
			rs.removeRun(old.ID)
		}
		runs = runs[:limit]
	}
	if err := rs.saveIndex(runs); err != nil {
		cleanup()
		return err
	}
	return nil
}
