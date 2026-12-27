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

//go:build !windows

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// pretendRoot makes the package believe it runs as root, and records every
// owner change instead of making one.
func pretendRoot(t *testing.T) *[]string {
	t.Helper()
	calls := &[]string{}
	oldEuid, oldChown := euid, chown
	euid = func() int { return 0 }
	chown = func(path string, uid, gid int) error {
		*calls = append(*calls, fmt.Sprintf("%s %d %d", path, uid, gid))
		return nil
	}
	t.Cleanup(func() { euid, chown = oldEuid, oldChown })
	return calls
}

// handedOver reports whether path was given to the account that runs the test.
func handedOver(calls []string, path string, uid, gid int) bool {
	want := fmt.Sprintf("%s %d %d", path, uid, gid)
	for _, call := range calls {
		if call == want {
			return true
		}
	}
	return false
}

// configOwner gives the test config an owner other than root when the tests
// run as root. handOver leaves a root-owned install as it is, so without a
// different owner there is no handover to check.
func configOwner(t *testing.T, path string) (int, int) {
	t.Helper()
	if os.Geteuid() != 0 {
		return os.Getuid(), os.Getgid()
	}
	const serviceUID, serviceGID = 65534, 65534
	if err := os.Chown(path, serviceUID, serviceGID); err != nil {
		t.Fatalf("cannot give the test config a service owner: %v", err)
	}
	return serviceUID, serviceGID
}

// A key that root makes belongs to the account that owns the config, so the
// service can read it. This is the `sudo mongoscoop passwd` case.
func TestRootHandsTheKeyToTheConfigOwner(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	old := `{"version":1,"connections":[{"id":"old1","name":"Old","host":"db.internal","port":"27017","database":"sales","username":"reporting","password":"OldSecret-2026"}]}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	uid, gid := configOwner(t, path)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	calls := pretendRoot(t)
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, keyName)
	if _, err := os.Stat(keyPath); err != nil {
		t.Fatalf("no key was made: %v", err)
	}
	if !handedOver(*calls, keyPath, uid, gid) {
		t.Fatalf("root made the key and did not hand it to the config owner: calls = %v", *calls)
	}
}

// A config that root writes belongs to the account that owned it before, so the
// service can still read it after `sudo mongoscoop passwd`.
func TestRootHandsTheConfigToItsOwner(t *testing.T) {
	path, _ := savedConfig(t)
	uid, gid := configOwner(t, path)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	calls := pretendRoot(t)
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if !handedOver(*calls, path, uid, gid) {
		t.Fatalf("root wrote the config and did not hand it to its owner: calls = %v", *calls)
	}
}

// Only root changes an owner: a normal account writes its own files.
func TestOnlyRootChangesAnOwner(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("this test needs a normal account")
	}
	path, _ := savedConfig(t)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	calls := &[]string{}
	oldChown := chown
	chown = func(path string, uid, gid int) error {
		*calls = append(*calls, path)
		return nil
	}
	t.Cleanup(func() { chown = oldChown })

	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 {
		t.Fatalf("a normal account changed an owner: %v", *calls)
	}
}

// A folder of backups carries its own key, so it opens on another server where
// the live config and its key are not there.
func TestABackupFolderCarriesItsOwnKey(t *testing.T) {
	path, dir := savedConfig(t)
	backups := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backups, 0o700); err != nil {
		t.Fatal(err)
	}

	keyPath, err := CopyKeyTo(path, backups)
	if err != nil {
		t.Fatal(err)
	}
	if keyPath != filepath.Join(backups, keyName) {
		t.Fatalf("the key copy is at %q", keyPath)
	}

	// Move the copy and the key to a folder of their own, as another server
	// would receive them, and open it there.
	other := t.TempDir()
	for _, source := range []string{path, keyPath} {
		data, readErr := os.ReadFile(source)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if writeErr := os.WriteFile(filepath.Join(other, filepath.Base(source)), data, 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	moved, err := Load(filepath.Join(other, "config.json"))
	if err != nil {
		t.Fatalf("the copy does not open without the live config: %v", err)
	}
	sales, ok := moved.FindConnection("Sales")
	if !ok || sales.Password != "TopSecret-2026" {
		t.Errorf("the password in the moved copy = %q, found = %v", sales.Password, ok)
	}
}

// A config with no saved password has no key, and a backup of it copies none.
func TestCopyKeyToWithNoKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if saveErr := cfg.Save(); saveErr != nil {
		t.Fatal(saveErr)
	}
	backups := filepath.Join(dir, "backups")
	if mkdirErr := os.MkdirAll(backups, 0o700); mkdirErr != nil {
		t.Fatal(mkdirErr)
	}

	keyPath, err := CopyKeyTo(path, backups)
	if err != nil {
		t.Fatal(err)
	}
	if keyPath != "" {
		t.Errorf("a config with no password copied a key: %q", keyPath)
	}
}
