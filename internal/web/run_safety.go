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
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// orphanTempAge is how old a temporary file in the runs folder must be before
// startup removes it. A fresh temp file may belong to a run that is writing now.
const orphanTempAge = time.Hour

// writeAtomic writes data to a fresh temporary file beside path and renames it
// into place. A failure leaves the previous file untouched and removes the
// temporary file.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func regularFileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// begin records a run as running before its files are written, so a crash
// during the write leaves a record that startup can mark as failed.
func (rs *runStore) begin(record runRecord) error {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if err := os.MkdirAll(rs.dir, 0o700); err != nil {
		return err
	}
	runs, err := rs.load()
	if err != nil {
		runs = []runRecord{}
	}
	record.Status = "running"
	record.FailureReason = ""
	runs = append([]runRecord{record}, runs...)
	limit := rs.limit()
	if len(runs) > limit {
		for _, old := range runs[limit:] {
			rs.removeRun(old.ID)
		}
		runs = runs[:limit]
	}
	return rs.saveIndex(runs)
}

// failRun marks a started run as failed, removes any files it wrote and saves
// the reason so History can show it.
func (rs *runStore) failRun(id, reason string) error {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	runs, err := rs.load()
	if err != nil {
		return err
	}
	found := false
	for i := range runs {
		if runs[i].ID != id {
			continue
		}
		runs[i].Status = "failed"
		runs[i].FailureReason = reason
		rs.removeRun(id)
		found = true
		break
	}
	if !found {
		return nil
	}
	return rs.saveIndex(runs)
}

// addFailed stores a failed run record with no export files.
func (rs *runStore) addFailed(record runRecord, reason string) error {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if err := os.MkdirAll(rs.dir, 0o700); err != nil {
		return err
	}
	runs, err := rs.load()
	if err != nil {
		runs = []runRecord{}
	}
	record.Status = "failed"
	record.FailureReason = reason
	runs = append([]runRecord{record}, runs...)
	limit := rs.limit()
	if len(runs) > limit {
		for _, old := range runs[limit:] {
			rs.removeRun(old.ID)
		}
		runs = runs[:limit]
	}
	return rs.saveIndex(runs)
}

// recover cleans old temporary files and marks interrupted runs as failed. A
// record whose file is gone is marked failed too, so History matches the disk.
func (rs *runStore) recover() (failed int, removed int) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	entries, err := os.ReadDir(rs.dir)
	if err == nil {
		cutoff := time.Now().Add(-orphanTempAge)
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".tmp") {
				continue
			}
			info, entryErr := entry.Info()
			if entryErr != nil || !info.ModTime().Before(cutoff) {
				continue
			}
			if os.Remove(filepath.Join(rs.dir, entry.Name())) == nil {
				removed++
			}
		}
	}
	runs, err := rs.load()
	if err != nil {
		return failed, removed
	}
	changed := false
	for i := range runs {
		record := &runs[i]
		switch record.Status {
		case "running":
			record.Status = "failed"
			record.FailureReason = "the export was interrupted before it finished"
			rs.removeRun(record.ID)
			failed++
			changed = true
		case "failed":
			// Keep a stored failure reason, but clean any leftover files.
			if record.FailureReason == "" {
				record.FailureReason = "the export failed"
				changed = true
			}
			rs.removeRun(record.ID)
		default:
			if !regularFileExists(rs.path(*record)) {
				record.Status = "failed"
				record.FailureReason = "the export file is missing"
				rs.removeRun(record.ID)
				failed++
				changed = true
			}
		}
	}
	if changed {
		_ = rs.saveIndex(runs)
	}
	return failed, removed
}

// diskError explains that an export cannot be saved. It is a plain error so
// executeRun can return a short, clear message to the page.
func diskError(need, free uint64) error {
	return fmt.Errorf("not enough free disk space to save this export: need about %s, %s free", humanBytes(need), humanBytes(free))
}

func humanBytes(n uint64) string {
	const mb = 1024 * 1024
	if n >= mb {
		return fmt.Sprintf("%.1f MB", float64(n)/mb)
	}
	return fmt.Sprintf("%d bytes", n)
}
