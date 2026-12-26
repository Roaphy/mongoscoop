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
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Roaphy/mongoscoop/internal/config"
)

// runRecord is one finished query: enough to find its CSV again, and to show a
// history the business user can scroll.
type runRecord struct {
	ID         string    `json:"id"`
	Label      string    `json:"label"`
	Connection string    `json:"connection"`
	StartedAt  time.Time `json:"started_at"`
	DurationMS int64     `json:"duration_ms"`
	Rows       int       `json:"rows"`
	Columns    int       `json:"columns"`

	// Owner is who ran it. Visibility is private, group or public; Group is the
	// owner's group, kept with the run so a later move between groups does not
	// re-share an old export.
	Owner      string `json:"owner,omitempty"`
	Visibility string `json:"visibility,omitempty"`
	Group      string `json:"group,omitempty"`

	// Excel says the file of this run is an Excel file. A run saved before the
	// page always wrote one holds a CSV instead.
	Excel bool `json:"excel,omitempty"`

	// Status is "running" while the files are being written and "failed" when
	// the export failed or was interrupted. Empty means a normal finished run.
	Status        string `json:"status,omitempty"`
	FailureReason string `json:"failure_reason,omitempty"`

	// ColumnLayout is the current export layout: the source columns to keep,
	// their order and their header names. AvailableColumns lists every source
	// column the run has, so an omitted column can be added back later.
	ColumnLayout     []runColumn `json:"column_layout,omitempty"`
	AvailableColumns []string    `json:"available_columns,omitempty"`
}

// runStore keeps the CSV files and one index beside them. The administrator sets
// how many runs it holds; the CSV of everything older goes.
type runStore struct {
	dir string
	mu  sync.Mutex

	// keep is the run limit, 0 means the built-in default.
	keep int
}

const keepRuns = 25

func (rs *runStore) indexPath() string { return filepath.Join(rs.dir, "runs.json") }

// setKeep records the run limit the administrator chose.
func (rs *runStore) setKeep(limit int) {
	rs.mu.Lock()
	rs.keep = limit
	rs.mu.Unlock()
}

// limit is the run limit in force.
func (rs *runStore) limit() int {
	if rs.keep > 0 {
		return rs.keep
	}
	return keepRuns
}

// trim keeps only the newest limit runs, CSVs included, and says how many went.
func (rs *runStore) trim(limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	runs, err := rs.load()
	if err != nil {
		return 0, err
	}
	if len(runs) <= limit {
		return 0, nil
	}
	for _, old := range runs[limit:] {
		rs.removeRun(old.ID)
	}
	return len(runs) - limit, rs.saveIndex(runs[:limit])
}

func (rs *runStore) csvPath(id string) string  { return filepath.Join(rs.dir, id+".csv") }
func (rs *runStore) xlsxPath(id string) string { return filepath.Join(rs.dir, id+".xlsx") }
func (rs *runStore) rowsPath(id string) string {
	return filepath.Join(rs.dir, id+".rows.json")
}

// rowsJSONLPath is the streaming canonical row store: a version marker line
// followed by one JSON row per line.
func (rs *runStore) rowsJSONLPath(id string) string {
	return filepath.Join(rs.dir, id+".rows.jsonl")
}

// path is the file of a run: the Excel file, or the CSV of a run from before the
// page wrote Excel files.
func (rs *runStore) path(record runRecord) string {
	if record.Excel {
		return rs.xlsxPath(record.ID)
	}
	return rs.csvPath(record.ID)
}

// removeRun deletes the file of a run, in either form, its private rows and
// any old Markdown copy.
func (rs *runStore) removeRun(id string) {
	_ = os.Remove(rs.xlsxPath(id))
	_ = os.Remove(rs.csvPath(id))
	_ = os.Remove(filepath.Join(rs.dir, id+".md"))
	_ = os.Remove(rs.rowsPath(id))
	_ = os.Remove(rs.rowsJSONLPath(id))
}

func (rs *runStore) list() ([]runRecord, error) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return rs.load()
}

func (rs *runStore) load() ([]runRecord, error) {
	data, err := os.ReadFile(rs.indexPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []runRecord{}, nil
		}
		return nil, err
	}
	var runs []runRecord
	if err := json.Unmarshal(data, &runs); err != nil {
		return nil, err
	}
	if runs == nil {
		runs = []runRecord{}
	}
	return runs, nil
}

func (rs *runStore) saveIndex(runs []runRecord) error {
	data, err := json.MarshalIndent(runs, "", "  ")
	if err != nil {
		return err
	}
	// Write a new copy and swap it in, so a failed save leaves the old index
	// and the previous download layout working.
	return writeAtomic(rs.indexPath(), append(data, '\n'), 0o600)
}

func (rs *runStore) add(record runRecord, file []byte) error {
	return rs.addWithRows(record, file, nil)
}

// addWithRows stores the run file and its private canonical rows. Each file is
// mode 0600 inside the private runs folder.
func (rs *runStore) addWithRows(record runRecord, file, rows []byte) error {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	if err := os.MkdirAll(rs.dir, 0o700); err != nil {
		return err
	}
	if err := writeAtomic(rs.path(record), file, 0o600); err != nil {
		return err
	}
	cleanup := func() {
		_ = os.Remove(rs.path(record))
		_ = os.Remove(rs.rowsPath(record.ID))
		_ = os.Remove(rs.rowsJSONLPath(record.ID))
	}
	if len(rows) > 0 {
		if err := writeAtomic(rs.rowsPath(record.ID), rows, 0o600); err != nil {
			cleanup()
			return err
		}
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

// deleteMatching drops every record the predicate accepts, removes its CSV and
// rewrites the index. It returns how many runs went, so the page can say so.
func (rs *runStore) deleteMatching(drop func(runRecord) bool) (int, error) {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	runs, err := rs.load()
	if err != nil {
		return 0, err
	}
	kept := make([]runRecord, 0, len(runs))
	removed := 0
	for _, record := range runs {
		if drop(record) {
			// The file may already be gone (a pruned run, a manual rm); the
			// index is what the page reads, so the record still has to go.
			rs.removeRun(record.ID)
			removed++
			continue
		}
		kept = append(kept, record)
	}
	if removed == 0 {
		return 0, nil
	}
	return removed, rs.saveIndex(kept)
}

// prune drops the runs older than the given number of days, CSVs included. A
// setting of 0 keeps everything.
func (rs *runStore) prune(days int) (int, error) {
	if days <= 0 {
		return 0, nil
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -days)
	return rs.deleteMatching(func(record runRecord) bool {
		return record.StartedAt.Before(cutoff)
	})
}

// deleteEmpty drops the runs that exported no rows, which is what a script with
// a mistake in it leaves behind.
func (rs *runStore) deleteEmpty() (int, error) {
	return rs.deleteMatching(func(record runRecord) bool { return record.Rows == 0 })
}

// deleteOne drops a single run and its CSV.
func (rs *runStore) deleteOne(id string) (int, error) {
	return rs.deleteMatching(func(record runRecord) bool { return record.ID == id })
}

// clear drops the whole history, CSVs included.
func (rs *runStore) clear() (int, error) {
	return rs.deleteMatching(func(runRecord) bool { return true })
}

// renameGroup follows a renamed group on every run shared with it: the same
// people still see the run, under the new name.
func (rs *runStore) renameGroup(from, to string) error {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	runs, err := rs.load()
	if err != nil {
		return err
	}
	changed := false
	for i := range runs {
		if runs[i].Visibility == config.ShareGroup && strings.EqualFold(runs[i].Group, from) {
			runs[i].Group = to
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return rs.saveIndex(runs)
}

// dropGroup takes a deleted group off every run shared with it. Such a run goes
// back to private, because the group it named is gone.
func (rs *runStore) dropGroup(name string) (int, error) {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	runs, err := rs.load()
	if err != nil {
		return 0, err
	}
	changed := 0
	for i := range runs {
		if runs[i].Visibility == config.ShareGroup && strings.EqualFold(runs[i].Group, name) {
			runs[i].Visibility = config.SharePrivate
			runs[i].Group = ""
			changed++
		}
	}
	if changed == 0 {
		return 0, nil
	}
	return changed, rs.saveIndex(runs)
}

// setColumnLayout saves the column layout of a finished run without touching
// its canonical rows or its files. A failed index save leaves the old layout.
func (rs *runStore) setColumnLayout(id string, layout []runColumn) (runRecord, bool, error) {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	runs, err := rs.load()
	if err != nil {
		return runRecord{}, false, err
	}
	for i := range runs {
		if runs[i].ID != id {
			continue
		}
		runs[i].ColumnLayout = layout
		runs[i].Columns = len(layout)
		if err := rs.saveIndex(runs); err != nil {
			return runRecord{}, false, err
		}
		return runs[i], true, nil
	}
	return runRecord{}, false, nil
}

// setVisibility records who a run is shared with and keeps the CSV where it is.
func (rs *runStore) setVisibility(id, visibility, group string) (runRecord, bool, error) {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	runs, err := rs.load()
	if err != nil {
		return runRecord{}, false, err
	}
	for i := range runs {
		if runs[i].ID != id {
			continue
		}
		runs[i].Visibility = visibility
		runs[i].Group = group
		if err := rs.saveIndex(runs); err != nil {
			return runRecord{}, false, err
		}
		return runs[i], true, nil
	}
	return runRecord{}, false, nil
}

func (rs *runStore) get(id string) (runRecord, bool) {
	runs, err := rs.list()
	if err != nil {
		return runRecord{}, false
	}
	for _, record := range runs {
		if record.ID == id {
			return record, true
		}
	}
	return runRecord{}, false
}
