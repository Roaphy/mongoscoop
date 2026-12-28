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
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// savedConfig writes one config with two data sources that carry a password,
// and returns its path and the directory beside it.
func savedConfig(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.PutConnection(Connection{
		Name: "Sales", Host: "db.internal", Port: "27017",
		Database: "sales", Username: "reporting", Password: "TopSecret-2026",
	})
	cfg.PutConnection(Connection{
		Name:      "Pasted",
		URIString: "mongodb://reporting:TopSecret-2026@db.internal:27017/sales?authSource=admin",
	})
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	return path, dir
}

// The file on disk holds no password in clear text: each one is sealed, with a
// key of its own beside the config.
func TestSavedPasswordsAreSealed(t *testing.T) {
	path, dir := savedConfig(t)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "TopSecret-2026") {
		t.Error("the config holds the data source password in clear text")
	}
	for _, field := range []string{"password_enc", "uri_enc"} {
		if !strings.Contains(string(data), field) {
			t.Errorf("the config has no %s field", field)
		}
	}

	key, err := os.ReadFile(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatalf("no key file beside the config: %v", err)
	}
	if len(key) != keySize {
		t.Errorf("the key is %d bytes, want %d", len(key), keySize)
	}
	// Windows reports a writable file as 0666 whatever mode was asked for, so
	// the mode is checked only where it means what it says.
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(filepath.Join(dir, "secret.key")); err == nil && info.Mode().Perm()&0o077 != 0 {
			t.Errorf("the key file is readable by others: %v", info.Mode().Perm())
		}
	}
}

// A reload opens the sealed values again, so a query still has its password.
func TestSealedPasswordsOpenAgain(t *testing.T) {
	path, _ := savedConfig(t)

	back, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	sales, ok := back.FindConnection("Sales")
	if !ok {
		t.Fatal("the saved data source is missing after a reload")
	}
	if sales.Password != "TopSecret-2026" {
		t.Errorf("the password came back as %q", sales.Password)
	}
	uri, err := sales.URI()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(uri, "TopSecret-2026") || !strings.Contains(uri, "db.internal:27017") {
		t.Errorf("the connection string = %q", uri)
	}

	pasted, ok := back.FindConnection("Pasted")
	if !ok {
		t.Fatal("the pasted data source is missing after a reload")
	}
	if !strings.Contains(pasted.URIString, "TopSecret-2026") {
		t.Errorf("the pasted connection string came back as %q", pasted.URIString)
	}
}

// A key that does not belong to the config never opens it: the server says so
// instead of running with a lost password.
func TestAnotherKeyIsRefused(t *testing.T) {
	path, dir := savedConfig(t)

	if err := os.WriteFile(filepath.Join(dir, "secret.key"), bytes.Repeat([]byte{7}, keySize), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil {
		t.Fatal("a config opened with another key")
	}
	if !strings.Contains(err.Error(), "does not open") {
		t.Errorf("the error does not say the key does not match: %v", err)
	}
}

// A config restored from the backups folder is read with the key beside the live
// config, so a backup opens its own passwords.
func TestABackupUsesTheLiveKey(t *testing.T) {
	path, dir := savedConfig(t)

	backups := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backups, 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(backups, "config-20260101-120000.json")
	if err2 := os.WriteFile(backupPath, data, 0o600); err2 != nil {
		t.Fatal(err2)
	}

	restored, err := Load(backupPath)
	if err != nil {
		t.Fatalf("a backup did not open: %v", err)
	}
	sales, ok := restored.FindConnection("Sales")
	if !ok || sales.Password != "TopSecret-2026" {
		t.Errorf("the restored password = %q, found = %v", sales.Password, ok)
	}
}

// A file saved before encryption existed still loads, and its password is sealed
// the next time the config is written.
func TestAPlainOldConfigStillLoads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	old := `{"version":1,"connections":[{"id":"old1","name":"Old","host":"db.internal","port":"27017","database":"sales","username":"reporting","password":"OldSecret-2026"}]}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	conn, ok := cfg.FindConnection("Old")
	if !ok || conn.Password != "OldSecret-2026" {
		t.Fatalf("the old password = %q, found = %v", conn.Password, ok)
	}
	if err2 := cfg.Save(); err2 != nil {
		t.Fatal(err2)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "OldSecret-2026") {
		t.Error("the plain password is still in the file after a save")
	}
}
