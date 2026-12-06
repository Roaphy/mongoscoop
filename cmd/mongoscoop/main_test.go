package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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

func TestPublicBindNeedsAToken(t *testing.T) {
	t.Setenv("MONGOSCOOP_TOKEN", "")
	err := commandGUI([]string{"--bind", "0.0.0.0", "--port", "8899"})
	if err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("a public bind without a password has to be refused, got %v", err)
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
