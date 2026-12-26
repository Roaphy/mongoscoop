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
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestURI(t *testing.T) {
	conn := Connection{
		Host:         "localhost",
		Port:         "27018",
		AuthDatabase: "admin",
		Username:     "testuser",
		Password:     "testpass",
	}
	raw, err := conn.URI()
	if err != nil {
		t.Fatal(err)
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("the URI does not parse: %v", err)
	}
	if parsed.Scheme != "mongodb" {
		t.Errorf("scheme = %q", parsed.Scheme)
	}
	if parsed.Host != "localhost:27018" {
		t.Errorf("host = %q", parsed.Host)
	}
	if parsed.User.Username() != "testuser" {
		t.Errorf("user = %q", parsed.User.Username())
	}
	password, _ := parsed.User.Password()
	if password != "testpass" {
		t.Errorf("password = %q", password)
	}
	if parsed.Query().Get("authSource") != "admin" {
		t.Errorf("authSource = %q", parsed.Query().Get("authSource"))
	}
}

func TestURIKeepsDatabaseAndOptions(t *testing.T) {
	conn := Connection{
		Host:     "db.internal",
		Port:     "27017",
		Database: "sales",
		Username: "reader",
		Password: "p@ss:word/with?chars",
		Options:  "?tls=true&replicaSet=rs0",
	}
	raw, err := conn.URI()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != "/sales" {
		t.Errorf("path = %q", parsed.Path)
	}
	if password, _ := parsed.User.Password(); password != "p@ss:word/with?chars" {
		t.Errorf("password round trip = %q", password)
	}
	query := parsed.Query()
	if query.Get("tls") != "true" || query.Get("replicaSet") != "rs0" {
		t.Errorf("options = %v", query)
	}
	if query.Get("authSource") != "admin" {
		t.Errorf("authSource should default to admin with a user, got %q", query.Get("authSource"))
	}
}

func TestConnectionNameLimitAndMask(t *testing.T) {
	// A short name passes as it is.
	name := "Reporting replica"
	conn := Connection{Name: name}
	conn.normalize()
	if conn.Name != name {
		t.Errorf("short name = %q, want %q", conn.Name, name)
	}

	// A name with a real password is masked, never held as typed.
	conn = Connection{Name: "mongodb://boss:bosspass@db:27017/sales"}
	conn.normalize()
	if strings.Contains(conn.Name, "bosspass") || !strings.Contains(conn.Name, ":***@") {
		t.Errorf("real password kept in the name: %q", conn.Name)
	}

	// A longer name is cut to the limit.
	long := strings.Repeat("a", MaxConnectionName+25)
	conn = Connection{Name: long}
	conn.normalize()
	if got := len([]rune(conn.Name)); got != MaxConnectionName {
		t.Errorf("long name kept %d letters, want %d", got, MaxConnectionName)
	}
}

func TestURIRejectsBadPort(t *testing.T) {
	conn := Connection{Host: "localhost", Port: "not-a-port"}
	if _, err := conn.URI(); err == nil {
		t.Fatal("a bad port should be refused")
	}
	if _, err := (Connection{}).URI(); err == nil {
		t.Fatal("an empty host should be refused")
	}
}

func TestSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TimeoutSeconds != DefaultTimeoutSeconds || cfg.MongoshBin != DefaultMongoshBin {
		t.Fatalf("defaults not applied: %+v", cfg)
	}

	cfg.PutConnection(Connection{Name: "Reporting", Host: "localhost", Port: "27018", Username: "u", Password: "secret"})
	cfg.PutScript(Script{Name: "Paid orders", Code: "emit([]);"})
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Errorf("config mode = %o, want 600", mode)
		}
	}

	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	conn, ok := again.FindConnection("reporting")
	if !ok {
		t.Fatal("the connection is not found by name")
	}
	if conn.Password != "secret" {
		t.Errorf("password = %q", conn.Password)
	}
	if conn.AuthDatabase != "admin" {
		t.Errorf("auth database should default to admin, got %q", conn.AuthDatabase)
	}
	if _, ok := again.FindScript("Paid orders"); !ok {
		t.Fatal("the script is not found by name")
	}
}

// TestBindAndPortRoundTrip covers where the UI listens: the file keeps what was
// written, and an old file without the keys falls back to the defaults.
func TestBindAndPortRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Bind != DefaultBind || cfg.Port != DefaultPort {
		t.Fatalf("defaults = %s:%d", cfg.Bind, cfg.Port)
	}

	cfg.Bind = "0.0.0.0"
	cfg.Port = 9443
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.Bind != "0.0.0.0" || again.Port != 9443 {
		t.Fatalf("round trip = %s:%d", again.Bind, again.Port)
	}

	old := filepath.Join(dir, "old.json")
	if err := os.WriteFile(old, []byte(`{"version":1,"connections":[],"scripts":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(old)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Bind != DefaultBind || loaded.Port != DefaultPort {
		t.Fatalf("a file without bind and port = %s:%d", loaded.Bind, loaded.Port)
	}
}

func TestRemove(t *testing.T) {
	cfg := Default()
	id := cfg.PutConnection(Connection{Host: "localhost"})
	if !cfg.RemoveConnection(id) {
		t.Fatal("remove reported nothing removed")
	}
	if len(cfg.Connections) != 0 {
		t.Fatalf("connections left: %d", len(cfg.Connections))
	}
	if cfg.RemoveConnection(id) {
		t.Fatal("removing twice should report false")
	}
}

// A connection saved for one person becomes an assignment for that person's
// group, so a move from people to groups keeps every source where it belongs.
func TestLegacyOwnerBecomesTheGroup(t *testing.T) {
	cfg := &Config{
		Connections: []Connection{
			{ID: "a", Host: "localhost", Owner: "sara"},
			{ID: "b", Host: "localhost", Owner: "gone"},
			{ID: "c", Host: "localhost"},
		},
		Users: []User{{Username: "sara", Role: RoleUser, Group: "sales"}},
	}
	cfg.normalize()

	if got := strings.Join(cfg.Connections[0].Groups, ","); got != "sales" {
		t.Errorf("groups of a source given to sara = %q, want sales", got)
	}
	if got := cfg.Connections[0].Owner; got != "" {
		t.Errorf("the old owner key stayed: %q", got)
	}
	if got := strings.Join(cfg.Connections[1].Groups, ","); got != "" {
		t.Errorf("a source given to a deleted account = %q, want no group", got)
	}
	if got := strings.Join(cfg.Connections[2].Groups, ","); got != "" {
		t.Errorf("a source with no assignment = %q, want no group", got)
	}
}

// Security: every source is read-only for now, so a save and a load must
// never produce a writable one. A source saved with no flag (an old file, the
// older form) loads read-only, and the file it writes back says so.
func TestReadOnlySurvivesSaveAndLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.PutConnection(Connection{Name: "Locked", Host: "localhost", Port: "27017", ReadOnly: true})
	cfg.PutConnection(Connection{Name: "NoFlag", Host: "localhost", Port: "27017"})
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	back, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Locked", "NoFlag"} {
		conn, ok := back.FindConnection(name)
		if !ok || !conn.ReadOnly {
			t.Fatalf("source %s is not read-only after a save/load round trip: %+v", name, conn)
		}
	}
	// The file itself carries the flag, so a hand-checked config shows it.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"read_only": true`) {
		t.Errorf("the saved file does not carry read_only: %s", raw)
	}
}

// The admin chooses the first day of a UTC week for summaries. Old configs
// without the key keep Monday, and an unknown value falls back to Monday.
func TestWeekStartDefaultsAndSave(t *testing.T) {
	if got := Default().WeekStart; got != "monday" {
		t.Fatalf("default week_start = %q, want monday", got)
	}
	for _, tc := range []struct {
		in, want string
	}{
		{"", "monday"},
		{"Saturday", "saturday"},
		{" sunday ", "sunday"},
		{"friday", "monday"},
		{"mon", "monday"},
	} {
		cfg := &Config{WeekStart: tc.in}
		cfg.normalize()
		if cfg.WeekStart != tc.want {
			t.Errorf("week_start %q normalized to %q, want %q", tc.in, cfg.WeekStart, tc.want)
		}
	}

	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"connections":[],"scripts":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	old, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if old.WeekStart != "monday" {
		t.Errorf("old config week_start = %q, want monday", old.WeekStart)
	}
	old.WeekStart = "saturday"
	if err := old.Save(); err != nil {
		t.Fatal(err)
	}
	back, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if back.WeekStart != "saturday" {
		t.Errorf("saved week_start = %q, want saturday", back.WeekStart)
	}
}

// Air-gapped builds can turn off the Support entry and mailto link. The flag is
// off by default, an old config without it keeps that default, and a saved true
// value survives a restart.
func TestDisableExternalLinksDefaultsAndSave(t *testing.T) {
	if Default().DisableExternalLinks {
		t.Fatal("disable_external_links should be off by default")
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"connections":[],"scripts":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	old, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if old.DisableExternalLinks {
		t.Error("an old config without disable_external_links should keep it off")
	}
	old.DisableExternalLinks = true
	if err := old.Save(); err != nil {
		t.Fatal(err)
	}
	back, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !back.DisableExternalLinks {
		t.Error("saved disable_external_links did not survive a save and load")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"disable_external_links": true`) {
		t.Errorf("the saved file does not carry disable_external_links: %s", raw)
	}
}

// The sign-in footer Support link opens the README Support section by default.
// An old config without support_url keeps that default, and a custom value
// survives a save and load.
func TestSupportURLDefaultsAndSave(t *testing.T) {
	if Default().SupportURL != DefaultSupportURL {
		t.Fatalf("Default().SupportURL = %q, want %q", Default().SupportURL, DefaultSupportURL)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"connections":[],"scripts":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	old, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if old.SupportURL != DefaultSupportURL {
		t.Errorf("an old config without support_url = %q, want the default", old.SupportURL)
	}
	old.SupportURL = "  https://support.example.com/mongo  "
	if err := old.Save(); err != nil {
		t.Fatal(err)
	}
	back, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if back.SupportURL != "https://support.example.com/mongo" {
		t.Errorf("saved support_url = %q, want the trimmed custom URL", back.SupportURL)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"support_url": "https://support.example.com/mongo"`) {
		t.Errorf("the saved file does not carry support_url: %s", raw)
	}
	back.SupportURL = "   "
	if err := back.Save(); err != nil {
		t.Fatal(err)
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.SupportURL != DefaultSupportURL {
		t.Errorf("empty support_url = %q, want the default", again.SupportURL)
	}
}
