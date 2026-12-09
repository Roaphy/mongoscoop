package web

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// auditEntry is one thing an account did that an administrator may want to look
// up later: who, what, when, and one line of detail. Passwords never go in it.
type auditEntry struct {
	At       time.Time `json:"at"`
	Username string    `json:"username"`
	Action   string    `json:"action"`
	Detail   string    `json:"detail,omitempty"`
}

// auditLog is a small newest-first list in one JSON file beside the config, so an
// administrator can see who signed in and who changed what.
type auditLog struct {
	path string
	mu   sync.Mutex
}

// auditCap is the most entries kept, whatever the day setting says.
const auditCap = 1000

func (a *auditLog) add(entry auditEntry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entries, _ := a.load()
	entry.At = entry.At.UTC()
	entries = append([]auditEntry{entry}, entries...)
	if len(entries) > auditCap {
		entries = entries[:auditCap]
	}
	_ = a.save(entries)
}

// entries lists the log newest first and drops what is older than days. A setting
// of 0 keeps everything.
func (a *auditLog) entries(days int) []auditEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	entries, err := a.load()
	if err != nil {
		return []auditEntry{}
	}
	if days <= 0 {
		return entries
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -days)
	kept := entries[:0]
	for _, entry := range entries {
		if !entry.At.Before(cutoff) {
			kept = append(kept, entry)
		}
	}
	if len(kept) != len(entries) {
		_ = a.save(kept)
	}
	return kept
}

func (a *auditLog) clear() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.save([]auditEntry{})
}

func (a *auditLog) load() ([]auditEntry, error) {
	data, err := os.ReadFile(a.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []auditEntry{}, nil
		}
		return nil, err
	}
	var entries []auditEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	if entries == nil {
		entries = []auditEntry{}
	}
	return entries, nil
}

func (a *auditLog) save(entries []auditEntry) error {
	if err := os.MkdirAll(filepath.Dir(a.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(a.path, append(data, '\n'), 0o600)
}
