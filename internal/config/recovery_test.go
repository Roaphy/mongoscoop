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

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadRestoresNewestReadableBackupWhenConfigIsCorrupt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	backupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}

	cfg := Default()
	cfg.SetPath(path)
	cfg.CompanyName = "Restored Works"
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	older := filepath.Join(backupDir, "config-20260101-000000.json")
	newer := filepath.Join(backupDir, "config-20260102-000000.json")
	if err2 := os.WriteFile(older, good, 0o600); err2 != nil {
		t.Fatal(err2)
	}
	if writeErr := os.WriteFile(newer, []byte("{not json"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	// Give the broken newer backup a later modification time so the loader has
	// to skip it and use the older readable one.
	later := time.Now().Add(time.Minute)
	if err2 := os.Chtimes(older, time.Now().Add(-time.Minute), time.Now().Add(-time.Minute)); err2 != nil {
		t.Fatal(err2)
	}
	if err2 := os.Chtimes(newer, later, later); err2 != nil {
		t.Fatal(err2)
	}

	broken := []byte("{\"company_name\": broken")
	if err2 := os.WriteFile(path, broken, 0o600); err2 != nil {
		t.Fatal(err2)
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.CompanyName != "Restored Works" {
		t.Fatalf("company = %q", loaded.CompanyName)
	}
	kept, err := os.ReadFile(path + ".broken")
	if err != nil || string(kept) != string(broken) {
		t.Fatalf("broken file = %q, %v", kept, err)
	}
	audit, err := os.ReadFile(filepath.Join(dir, "audit.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(audit), "config auto-restored") || !strings.Contains(string(audit), "config-20260101-000000.json") {
		t.Fatalf("audit = %s", audit)
	}
}

func TestLoadFailsWithClearErrorWhenNoBackupCanBeRestored(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil {
		t.Fatal("Load accepted a corrupt config without a backup")
	}
	if !strings.Contains(err.Error(), "no backup") {
		t.Fatalf("error = %v", err)
	}
	if _, statErr := os.Stat(path + ".broken"); statErr != nil {
		t.Fatalf("broken file not kept: %v", statErr)
	}
}
