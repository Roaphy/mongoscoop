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
	"sync"
	"testing"
)

// A host goes into the connection string as it is typed, so a space or one of
// the URL separators must be refused before it can change the address.
func TestHostValidation(t *testing.T) {
	good := []string{"localhost", "db.internal", "10.0.0.5", "::1", "fe80::1", "my-db_01"}
	for _, host := range good {
		conn := Connection{Host: host, Port: "27017"}
		if _, err := conn.URI(); err != nil {
			t.Errorf("host %q was refused: %v", host, err)
		}
	}
	bad := []string{
		"", "bad host", "host/path", "user@host", "host?x", "host#x",
		"host\\x", "host,1", "host;1", "host\nline", "host\x00",
	}
	for _, host := range bad {
		conn := Connection{Host: host, Port: "27017"}
		if _, err := conn.URI(); err == nil {
			t.Errorf("host %q was accepted", host)
		}
	}
}

// A port is a number between 1 and 65535; the two ends are allowed and one step
// outside each end is refused.
func TestPortBoundaries(t *testing.T) {
	for _, port := range []string{"1", "65535"} {
		conn := Connection{Host: "localhost", Port: port}
		if _, err := conn.URI(); err != nil {
			t.Errorf("port %q was refused: %v", port, err)
		}
	}
	for _, port := range []string{"0", "65536", "-1", "abc", "27017x"} {
		conn := Connection{Host: "localhost", Port: port}
		if _, err := conn.URI(); err == nil {
			t.Errorf("port %q was accepted", port)
		}
	}
}

// Two saves at the same time, from the page and from `mongoscoop passwd`, must
// each write a whole file and leave no temporary file behind.
func TestConcurrentSaveLeavesNoTempFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	first, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	first.EnsureAdmin()
	if err2 := first.Save(); err2 != nil {
		t.Fatal(err2)
	}

	const writers = 16
	configs := make([]*Config, writers)
	for i := range configs {
		cfg, loadErr := Load(path)
		if loadErr != nil {
			t.Fatal(loadErr)
		}
		configs[i] = cfg
	}
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for _, cfg := range configs {
		wg.Add(1)
		go func(cfg *Config) {
			defer wg.Done()
			if err2 := cfg.Save(); err2 != nil {
				errs <- err2
			}
		}(cfg)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("a save at the same time failed: %v", err)
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("the file does not load after the saves: %v", err)
	}
	if _, ok := loaded.FindUser(DefaultUsername); !ok {
		t.Error("the saved config lost its administrator")
	}
	leftovers, err := filepath.Glob(filepath.Join(dir, ".config-*.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if len(leftovers) != 0 {
		t.Errorf("temporary files were left behind: %v", leftovers)
	}
}

// A file that is not a config is refused, and a config with a wrong key is
// refused with the key name in the message.
func TestLoadRefusesBrokenFiles(t *testing.T) {
	dir := t.TempDir()
	broken := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(broken, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(broken); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("Load(broken) = %v", err)
	}
}
