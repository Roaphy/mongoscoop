package web

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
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
}

// runStore keeps the CSV files and one index beside them. It keeps the last 25
// runs and deletes the CSV of everything older.
type runStore struct {
	dir string
	mu  sync.Mutex
}

const keepRuns = 25

func (rs *runStore) indexPath() string { return filepath.Join(rs.dir, "runs.json") }

func (rs *runStore) csvPath(id string) string { return filepath.Join(rs.dir, id+".csv") }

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
	return os.WriteFile(rs.indexPath(), append(data, '\n'), 0o600)
}

func (rs *runStore) add(record runRecord, csv []byte) error {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	if err := os.MkdirAll(rs.dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(rs.csvPath(record.ID), csv, 0o600); err != nil {
		return err
	}

	runs, err := rs.load()
	if err != nil {
		runs = []runRecord{}
	}
	runs = append([]runRecord{record}, runs...)
	if len(runs) > keepRuns {
		for _, old := range runs[keepRuns:] {
			_ = os.Remove(rs.csvPath(old.ID))
		}
		runs = runs[:keepRuns]
	}
	return rs.saveIndex(runs)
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
			// The CSV may already be gone (a pruned run, a manual rm); the
			// index is what the page reads, so the record still has to go.
			_ = os.Remove(rs.csvPath(record.ID))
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
