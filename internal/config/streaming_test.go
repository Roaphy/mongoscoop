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
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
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
	if err := os.WriteFile(old, []byte(`{"version":1,"mongosh_bin":"mongosh"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	oldCfg, err := Load(old)
	if err != nil {
		t.Fatal(err)
	}
	if oldCfg.Exports.Streaming {
		t.Fatal("an old config without exports.streaming turned streaming on")
	}
}
