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
)

func TestExportsStreamingDefaultsOffAndLoads(t *testing.T) {
	if Default().Exports.Streaming {
		t.Fatal("exports.streaming must default to false")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Exports.Streaming {
		t.Fatal("a fresh config turned streaming on")
	}
	cfg.Exports.Streaming = true
	if err2 := cfg.Save(); err2 != nil {
		t.Fatal(err2)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"exports"`) || !strings.Contains(string(raw), `"streaming": true`) {
		t.Fatalf("saved config has no exports.streaming flag: %s", raw)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Exports.Streaming {
		t.Fatal("exports.streaming did not load back as true")
	}
	// Old configs without the exports block keep the old path.
	old := filepath.Join(dir, "old.json")
	if err2 := os.WriteFile(old, []byte(`{"version":1,"mongosh_bin":"mongosh"}`), 0o600); err2 != nil {
		t.Fatal(err2)
	}
	oldCfg, err := Load(old)
	if err != nil {
		t.Fatal(err)
	}
	if oldCfg.Exports.Streaming {
		t.Fatal("an old config without exports.streaming turned streaming on")
	}
}
