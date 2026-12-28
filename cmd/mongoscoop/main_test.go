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

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Roaphy/mongoscoop/internal/auth"
	"github.com/Roaphy/mongoscoop/internal/config"
)

func TestIsLoopback(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1":      true,
		"127.1.2.3":      true,
		"localhost":      true,
		"LOCALHOST":      true,
		"::1":            true,
		"[::1]":          true,
		"0.0.0.0":        false,
		"10.0.0.5":       false,
		"db.example.com": false,
		"":               false,
	}
	for address, want := range cases {
		if got := isLoopback(address); got != want {
			t.Errorf("isLoopback(%q) = %v, want %v", address, got, want)
		}
	}
}

func TestListenAddress(t *testing.T) {
	// The config file wins over the built-in default, and a flag wins over both,
	// so a packaged install is moved to the LAN by editing config.json only.
	cfg := config.Default()
	if address, port := listenAddress("", 0, cfg); address != "127.0.0.1" || port != 8787 {
		t.Fatalf("defaults = %s:%d", address, port)
	}

	cfg.Bind = "0.0.0.0"
	cfg.Port = 9000
	if address, port := listenAddress("", 0, cfg); address != "0.0.0.0" || port != 9000 {
		t.Fatalf("config = %s:%d", address, port)
	}

	if address, port := listenAddress(" 10.0.0.5 ", 8080, cfg); address != "10.0.0.5" || port != 8080 {
		t.Fatalf("flags = %s:%d", address, port)
	}

	if address, port := listenAddress("", 0, nil); address != "127.0.0.1" || port != 8787 {
		t.Fatalf("no config = %s:%d", address, port)
	}
}

// TestGUIFirstStartWritesTheConfig checks the file a packaged admin edits: the
// first start leaves config.json behind with bind and port in it.
func TestGUIFirstStartWritesTheConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MONGOSCOOP_HOME", home)
	path := filepath.Join(home, "config.json")

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	ensureConfigFile(cfg)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"bind": "127.0.0.1"`, `"port": 8787`, `"ops_addr": "127.0.0.1:9091"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("%s does not contain %s", path, want)
		}
	}
}

// TestStartAddsBindAndPortToAnOlderConfig covers the file 1.0.0 left behind: no
// bind and no port, so the README's edit changed nothing. The next start writes
// them, and a user's own values are kept.
func TestStartAddsBindAndPortToAnOlderConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MONGOSCOOP_HOME", home)
	path := filepath.Join(home, "config.json")
	older := `{"version":1,"mongosh_bin":"mongosh","timeout_seconds":300,"connections":[],"scripts":[]}
`
	if err := os.WriteFile(path, []byte(older), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	ensureConfigFile(cfg)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"bind": "127.0.0.1"`, `"port": 8787`, `"ops_addr": "127.0.0.1:9091"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("%s does not contain %s", path, want)
		}
	}

	// A file that already has both is not rewritten, so hand edits survive.
	cfg.Bind = "0.0.0.0"
	if err2 := cfg.Save(); err2 != nil {
		t.Fatal(err2)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	again, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	ensureConfigFile(again)
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Error("a complete config was rewritten")
	}
	if loaded, err := config.Load(path); err != nil || loaded.Bind != "0.0.0.0" {
		t.Fatalf("bind after reload = %q, %v", loaded.Bind, err)
	}
}

func TestOpsListenAddress(t *testing.T) {
	cfg := config.Default()
	if got := opsListenAddress("", cfg); got != "127.0.0.1:9091" {
		t.Fatalf("default ops address = %q", got)
	}
	cfg.OpsAddr = "[::1]:9191"
	if got := opsListenAddress("", cfg); got != "[::1]:9191" {
		t.Fatalf("config ops address = %q", got)
	}
	if got := opsListenAddress("127.0.0.1:9292", cfg); got != "127.0.0.1:9292" {
		t.Fatalf("flag ops address = %q", got)
	}
	if got := opsListenAddress("", nil); got != "127.0.0.1:9091" {
		t.Fatalf("nil config ops address = %q", got)
	}
}

func TestLoopbackOpsAddr(t *testing.T) {
	valid := map[string]string{
		"127.0.0.1:9091":   "127.0.0.1:9091",
		"localhost:9091":   "127.0.0.1:9091",
		"LOCALHOST:9091":   "127.0.0.1:9091",
		"[::1]:9091":       "[::1]:9091",
		"127.0.0.1:0":      "127.0.0.1:0",
		" 127.0.0.1:9092 ": "127.0.0.1:9092",
		"127.1.2.3:65535":  "127.1.2.3:65535",
	}
	for input, want := range valid {
		got, err := loopbackOpsAddr(input)
		if err != nil || got != want {
			t.Errorf("loopbackOpsAddr(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	invalid := []string{
		"", "0.0.0.0:9091", "10.0.0.5:9091", ":9091", "db.example.com:9091",
		"127.0.0.1", "127.0.0.1:notaport", "127.0.0.1:65536", "127.0.0.1:-1",
	}
	for _, input := range invalid {
		if got, err := loopbackOpsAddr(input); err == nil {
			t.Errorf("loopbackOpsAddr(%q) = %q, want an error", input, got)
		}
	}
}

func TestVersionAndHelp(t *testing.T) {
	for _, args := range [][]string{{"--version"}, {"-V"}, {"version"}, {"help"}, {"--help"}, {"-h"}} {
		if err := run(args); err != nil {
			t.Errorf("run(%v) = %v", args, err)
		}
	}
}

func TestUnknownCommand(t *testing.T) {
	err := run([]string{"sql"})
	if err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("run(sql) = %v", err)
	}
}

func TestDefaultLoginInUse(t *testing.T) {
	if !defaultLoginInUse("", config.Default()) {
		t.Error("a fresh config should use the default admin/admin login")
	}
	cfg := config.Default()
	cfg.PasswordHash = "pbkdf2-sha256$210000$AAAA$AAAA"
	if defaultLoginInUse("", cfg) {
		t.Error("a stored hash should not count as the default login")
	}
	if defaultLoginInUse("token", config.Default()) {
		t.Error("a token should not count as the default login")
	}
}

// withStdin replaces os.Stdin for the duration of a test, so passwd can be
// exercised without a terminal.
func withStdin(t *testing.T, text string) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = read
	t.Cleanup(func() {
		os.Stdin = old
		_ = read.Close()
	})
	go func() {
		_, _ = write.WriteString(text)
		_ = write.Close()
	}()
}

func TestPasswdStoresAHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	withStdin(t, "correct horse9\n")

	if err := commandPasswd([]string{"--config", path, "--stdin"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PasswordHash == "" {
		t.Fatal("no password hash was saved")
	}
	if cfg.PasswordHash == "correct horse9" {
		t.Fatal("the plaintext password was saved")
	}
	if !auth.Verify(cfg.PasswordHash, "correct horse9") {
		t.Error("the saved hash does not verify the password")
	}
}

func TestPasswdRejectsMismatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	withStdin(t, "long-enough-one\nlong-enough-two\n")

	err := commandPasswd([]string{"--config", path})
	if err == nil || !strings.Contains(err.Error(), "do not match") {
		t.Fatalf("got %v", err)
	}
}

func TestPasswdRejectsAShortPassword(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	withStdin(t, "short\n")

	err := commandPasswd([]string{"--config", path, "--stdin"})
	if err == nil || !strings.Contains(err.Error(), "at least") {
		t.Fatalf("got %v", err)
	}
}

func TestRunNeedsAKnownConnection(t *testing.T) {
	t.Setenv("MONGOSCOOP_HOME", t.TempDir())
	err := commandRun([]string{"--connection", "nowhere", "--code", "emit([]);"})
	if err == nil || !strings.Contains(err.Error(), "no saved connection") {
		t.Fatalf("got %v", err)
	}
}

func TestRunNeedsAScript(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MONGOSCOOP_HOME", home)

	cfg, err := config.Load(filepath.Join(home, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.PutConnection(config.Connection{Name: "Reporting", Host: "localhost", Port: "27017"})
	if err2 := cfg.Save(); err2 != nil {
		t.Fatal(err2)
	}

	if err2 := commandRun([]string{"--connection", "Reporting"}); err2 == nil {
		t.Fatal("a run without a script has to fail")
	}

	empty := filepath.Join(home, "empty.js")
	if err2 := os.WriteFile(empty, []byte("   \n"), 0o600); err2 != nil {
		t.Fatal(err2)
	}
	err = commandRun([]string{"--connection", "Reporting", "--script", empty})
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("an empty script has to be refused, got %v", err)
	}
}

// A run whose temporary folder cannot be made fails with an error and does not
// crash the command. Before this was checked the empty result was read as nil.
func TestCommandRunHandlesAFailedTempDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MONGOSCOOP_HOME", home)

	cfg, err := config.Load(filepath.Join(home, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.PutConnection(config.Connection{Name: "Reporting", Host: "localhost", Port: "27017", Database: "sales", Username: "u", Password: "p"})
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	// Point every temp variable at a file, so making a temp folder fails.
	blocker := filepath.Join(home, "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", blocker)
	t.Setenv("TMP", blocker)
	t.Setenv("TEMP", blocker)

	if err := commandRun([]string{"--connection", "Reporting", "--code", "emit([]);"}); err == nil {
		t.Fatal("a run with no temp folder has to fail")
	}
}
