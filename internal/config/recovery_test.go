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
	if err := os.WriteFile(older, good, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newer, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Give the broken newer backup a later modification time so the loader has
	// to skip it and use the older readable one.
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(older, time.Now().Add(-time.Minute), time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(newer, later, later); err != nil {
		t.Fatal(err)
	}

	broken := []byte("{\"company_name\": broken")
	if err := os.WriteFile(path, broken, 0o600); err != nil {
		t.Fatal(err)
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
