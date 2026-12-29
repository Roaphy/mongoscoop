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

package web

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Roaphy/mongoscoop/internal/config"
)

func TestCheckMongoshReportsMissingBinary(t *testing.T) {
	if _, err := CheckMongosh(filepath.Join(t.TempDir(), "no-such-mongosh")); err == nil || !strings.Contains(err.Error(), "mongosh was not found") {
		t.Fatalf("error = %v", err)
	}
}

func TestCheckMongoshToleratesSlowFirstStart(t *testing.T) {
	t.Setenv("FAKE_MONGOSH", "1")
	t.Setenv("FAKE_MONGOSH_VERSION_DELAY", "5200ms")
	started := time.Now()
	version, err := CheckMongosh(os.Args[0])
	if err != nil || version != "2.5.0" {
		t.Fatalf("CheckMongosh = %q, err = %v", version, err)
	}
	if elapsed := time.Since(started); elapsed < 5*time.Second {
		t.Fatalf("fake mongosh returned in %s, want a delay over 5s", elapsed)
	}
}

func TestStartupCheckNeedsMongoshAndWritableDataDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MONGOSCOOP_HOME", dir)
	t.Setenv("FAKE_MONGOSH", "1")
	cfg := config.Default()
	cfg.MongoshBin = os.Args[0]
	report, err := StartupCheck(cfg)
	if err != nil || !report.OK || report.MongoshVersion != "2.5.0" || !report.DataDirOK {
		t.Fatalf("report = %+v, err = %v", report, err)
	}

	cfg.MongoshBin = filepath.Join(dir, "missing-mongosh")
	if _, err := StartupCheck(cfg); err == nil || !strings.Contains(err.Error(), "mongosh was not found") {
		t.Fatalf("missing mongosh error = %v", err)
	}

	blocked := filepath.Join(dir, "a-file")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MONGOSCOOP_HOME", blocked)
	if _, err := StartupCheck(cfg); err == nil || !strings.Contains(err.Error(), "data folder") {
		t.Fatalf("blocked data dir error = %v", err)
	}
}

func TestHealthReportsMongoshAndDataDirAndDiagnosticsAPI(t *testing.T) {
	server, handler := newTestServer(t, "")
	ops := server.OpsHandler(testMetricsToken)
	health := opsDo(ops, http.MethodGet, "/healthz", "")
	if health.Code != http.StatusOK {
		t.Fatalf("health = %d %q", health.Code, health.Body)
	}
	body := health.Body.String()
	if !strings.Contains(body, "ok\n") || !strings.Contains(body, "mongosh: 2.5.0") || !strings.Contains(body, "data_dir: ok") {
		t.Fatalf("health body = %q", body)
	}

	// A broken mongosh turns /healthz red and is shown in Settings diagnostics.
	server.mu.Lock()
	oldBin := server.cfg.MongoshBin
	server.cfg.MongoshBin = filepath.Join(t.TempDir(), "gone")
	server.mu.Unlock()
	broken := opsDo(ops, http.MethodGet, "/healthz", "")
	if broken.Code != http.StatusServiceUnavailable || !strings.Contains(broken.Body.String(), "mongosh was not found") {
		t.Fatalf("broken health = %d %q", broken.Code, broken.Body)
	}
	api := get(t, handler, "/api/diagnostics")
	if api.Code != http.StatusOK || !strings.Contains(api.Body.String(), `"mongosh_ok":false`) {
		t.Fatalf("diagnostics = %d %s", api.Code, api.Body)
	}
	server.mu.Lock()
	server.cfg.MongoshBin = oldBin
	server.mu.Unlock()

	state := get(t, handler, "/api/state")
	var decoded struct {
		Diagnostics PreflightReport `json:"diagnostics"`
	}
	if err := json.Unmarshal(state.Body.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.Diagnostics.OK || decoded.Diagnostics.MongoshVersion != "2.5.0" {
		t.Fatalf("state diagnostics = %+v", decoded.Diagnostics)
	}
}

func TestPortHolderNamesTheListeningProcess(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	port := listener.Addr().(*net.TCPAddr).Port
	holder := PortHolder(port)
	if holder == "" {
		if runtime.GOOS == "windows" || runtime.GOOS == "linux" {
			t.Fatalf("no holder found for port %d", port)
		}
		t.Skip("port holder lookup is not available on this system")
	}
	if !strings.Contains(holder, "PID") {
		t.Fatalf("holder = %q", holder)
	}
}
