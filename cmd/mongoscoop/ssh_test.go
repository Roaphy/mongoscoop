package main

import (
	"encoding/base64"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Roaphy/mongoscoop/internal/config"
	"github.com/Roaphy/mongoscoop/internal/testfake"
)

func TestMain(m *testing.M) {
	if testfake.Enabled() {
		os.Exit(testfake.Main())
	}
	os.Exit(m.Run())
}

// TestRunUsesSSHTunnel proves the CLI cannot fall back to a direct connection:
// the fake mongosh would answer a direct run with rows, but the closed SSH port
// must stop the command first.
func TestRunUsesSSHTunnel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MONGOSCOOP_HOME", home)
	t.Setenv(testfake.ModeEnv, "1")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	_ = ln.Close()

	cfg, err := config.Load(filepath.Join(home, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.MongoshBin = os.Args[0]
	cfg.PutConnection(config.Connection{
		Name: "SSH sales", Host: "localhost", Port: "27017", Database: "sales",
		Username: "reader", Password: "dbpass",
		SSHHost: host, SSHPort: port, SSHUser: "ops", SSHAuth: "password",
		SSHPassword:    "ssh-pass",
		SSHFingerprint: "SHA256:" + base64.RawStdEncoding.EncodeToString(make([]byte, 32)),
	})
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	err = commandRun([]string{"--connection", "SSH sales", "--code", "emit([]);"})
	if err == nil {
		t.Fatal("CLI run succeeded without the SSH tunnel")
	}
	if !strings.Contains(err.Error(), "SSH connection to") {
		t.Fatalf("CLI error does not name the SSH failure: %v", err)
	}
	if strings.Contains(err.Error(), "ssh-pass") || strings.Contains(err.Error(), "dbpass") {
		t.Fatalf("CLI error leaked a secret: %v", err)
	}
}
