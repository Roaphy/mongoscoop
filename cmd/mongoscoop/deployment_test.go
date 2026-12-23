package main

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/Roaphy/mongoscoop/internal/config"
)

func TestReadSecretFileRequiresPrivateMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "token")
	if err := os.WriteFile(path, []byte("secret-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	value, err := readSecretFile(path)
	if err != nil || value != "secret-token" {
		t.Fatalf("readSecretFile = %q, %v", value, err)
	}
	if _, err := readSecretFile(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing secret file was accepted")
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := readSecretFile(path); err == nil || !strings.Contains(err.Error(), "chmod 600") {
			t.Fatalf("loose secret file mode error = %v", err)
		}
	}
}

func TestConfigPathHonoursExplicitConfigEnv(t *testing.T) {
	want := filepath.Join(t.TempDir(), "custom.json")
	t.Setenv("MONGOSCOOP_CONFIG", want)
	got, err := config.Path()
	if err != nil || got != want {
		t.Fatalf("config.Path = %q, %v; want %q", got, err, want)
	}
}

func TestGUIFailsPreflightWhenMongoshIsMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MONGOSCOOP_HOME", home)
	cfg := config.Default()
	path := filepath.Join(home, "config.json")
	cfg.SetPath(path)
	cfg.MongoshBin = filepath.Join(home, "no-such-mongosh")
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	err := commandGUI([]string{"--open=false", "--config", path})
	if err == nil || !strings.Contains(err.Error(), "preflight check failed") || !strings.Contains(err.Error(), "mongosh was not found") {
		t.Fatalf("commandGUI error = %v", err)
	}
}

func TestGUIPortConflictNamesTheHoldingProcess(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	home := t.TempDir()
	t.Setenv("MONGOSCOOP_HOME", home)
	guard := filepath.Join(home, "mongosh-guard")
	if runtime.GOOS == "windows" {
		guard += ".exe"
	}
	shimSource := filepath.Join(home, "guard.go")
	if err := os.WriteFile(shimSource, []byte("package main\nimport (\"fmt\"; \"os\")\nfunc main() { if len(os.Args) == 2 && os.Args[1] == \"--version\" { fmt.Println(\"2.5.0\"); return }; fmt.Fprintln(os.Stderr, \"mongosh is not installed\"); os.Exit(1) }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-o", guard, shimSource).CombinedOutput(); err != nil {
		t.Fatalf("build guard: %v\n%s", err, out)
	}
	cfg := config.Default()
	path := filepath.Join(home, "config.json")
	cfg.SetPath(path)
	cfg.MongoshBin = guard
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	err = commandGUI([]string{"--open=false", "--config", path, "--port", strconv.Itoa(port)})
	if err == nil || !strings.Contains(err.Error(), "port is in use by") || !strings.Contains(err.Error(), "PID") {
		t.Fatalf("commandGUI port conflict error = %v", err)
	}
}
