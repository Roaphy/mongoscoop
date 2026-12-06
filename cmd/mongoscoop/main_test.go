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

func TestPublicBindNeedsAPassword(t *testing.T) {
	cfg := config.Default()
	if err := requireLogin("0.0.0.0", "", cfg); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("a public bind without a password has to be refused, got %v", err)
	}
	if err := requireLogin("0.0.0.0", "token", cfg); err != nil {
		t.Fatalf("a one-off token should allow the bind: %v", err)
	}
	cfg.PasswordHash = "pbkdf2-sha256$210000$AAAA$AAAA"
	if err := requireLogin("0.0.0.0", "", cfg); err != nil {
		t.Fatalf("a stored password hash should allow the bind: %v", err)
	}
	if err := requireLogin("127.0.0.1", "", config.Default()); err != nil {
		t.Fatalf("loopback should not need a password: %v", err)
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
		read.Close()
	})
	go func() {
		_, _ = write.WriteString(text)
		_ = write.Close()
	}()
}

func TestPasswdStoresAHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	withStdin(t, "correct horse\n")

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
	if cfg.PasswordHash == "correct horse" {
		t.Fatal("the plaintext password was saved")
	}
	if !auth.Verify(cfg.PasswordHash, "correct horse") {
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
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	if err := commandRun([]string{"--connection", "Reporting"}); err == nil {
		t.Fatal("a run without a script has to fail")
	}

	empty := filepath.Join(home, "empty.js")
	if err := os.WriteFile(empty, []byte("   \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = commandRun([]string{"--connection", "Reporting", "--script", empty})
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("an empty script has to be refused, got %v", err)
	}
}
