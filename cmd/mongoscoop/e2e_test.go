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
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Roaphy/mongoscoop/internal/config"
)

// TestEndToEndHTTPFlow builds the real mongoscoop binary, starts it on an
// unused loopback port, and drives it over HTTP like the browser does: the
// sign-in page, the sign-in call, the state, the save checks, a refused query
// and the sign-out. It is the whole stack in one test.
func TestEndToEndHTTPFlow(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "mongoscoop-e2e")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	opsProbe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	opsPort := opsProbe.Addr().(*net.TCPAddr).Port
	_ = opsProbe.Close()

	home := t.TempDir()
	configPath := filepath.Join(home, "config.json")
	// Saving a connection tests it with mongosh, and startup preflight asks
	// mongosh --version. Some CI runners have a real mongosh on PATH, so pin
	// the server to a guard binary inside the test folder that answers
	// --version and refuses every other call. The test must never touch the
	// host binary.
	guardedMongosh := filepath.Join(home, "mongosh-must-not-run")
	if runtime.GOOS == "windows" {
		guardedMongosh += ".exe"
	}
	shimSource := filepath.Join(home, "mongosh-guard.go")
	shimCode := "package main\nimport (\"fmt\"; \"os\")\nfunc main() { if len(os.Args) == 2 && os.Args[1] == \"--version\" { fmt.Println(\"2.5.0\"); return }; fmt.Fprintln(os.Stderr, \"mongosh is not installed or not on PATH (guarded fake)\"); os.Exit(1) }\n"
	if err2 := os.WriteFile(shimSource, []byte(shimCode), 0o600); err2 != nil {
		t.Fatalf("write the mongosh guard: %v", err2)
	}
	guardBuild := exec.Command("go", "build", "-o", guardedMongosh, shimSource)
	if out, err2 := guardBuild.CombinedOutput(); err2 != nil {
		t.Fatalf("build the mongosh guard: %v\n%s", err2, out)
	}
	if _, err2 := os.Stat(guardedMongosh); err2 != nil {
		t.Fatalf("the guarded mongosh path is missing: %v", err2)
	}
	cfg := config.Default()
	cfg.SetPath(configPath)
	cfg.MongoshBin = guardedMongosh
	if err2 := cfg.Save(); err2 != nil {
		t.Fatalf("write the test config: %v", err2)
	}
	emptyPath := filepath.Join(home, "empty-path")
	if err2 := os.MkdirAll(emptyPath, 0o700); err2 != nil {
		t.Fatalf("make the empty PATH folder: %v", err2)
	}
	token := "e2e-token-password-1"
	metricsToken := "e2e-metrics-token-1"
	cmd := exec.Command(bin, "gui", "--open=false", "--port", fmt.Sprint(port),
		"--ops-addr", fmt.Sprintf("127.0.0.1:%d", opsPort),
		"--token", token, "--config", configPath)
	cmd.Env = withEnv(
		withEnv(withEnv(withEnv(os.Environ(), "PATH", emptyPath), "MONGOSCOOP_HOME", home),
			"MONGOSCOOP_METRICS_TOKEN", metricsToken),
		"MONGOSCOOP_OPS_ADDR", "0.0.0.0:1")
	cmd.Dir = home
	var logs bytes.Buffer
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	if err2 := cmd.Start(); err2 != nil {
		t.Fatal(err2)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	ready := false
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		probe := &http.Client{Timeout: 500 * time.Millisecond}
		response, probeErr := probe.Get(base + "/login")
		if probeErr == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("the server did not start: %s", logs.String())
	}

	opsBase := fmt.Sprintf("http://127.0.0.1:%d", opsPort)
	opsGet := func(path, authorization string) (int, string, http.Header) {
		t.Helper()
		request, reqErr := http.NewRequest(http.MethodGet, opsBase+path, nil)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		if authorization != "" {
			request.Header.Set("Authorization", authorization)
		}
		response, doErr := (&http.Client{Timeout: 5 * time.Second}).Do(request)
		if doErr != nil {
			t.Fatalf("ops GET %s: %v\n%s", path, doErr, logs.String())
		}
		defer func() { _ = response.Body.Close() }()
		data, readErr := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		if readErr != nil {
			t.Fatal(readErr)
		}
		return response.StatusCode, string(data), response.Header
	}
	if code, body, _ := opsGet("/healthz", ""); code != http.StatusOK || !strings.HasPrefix(body, "ok\n") || !strings.Contains(body, "mongosh: 2.5.0") || !strings.Contains(body, "data_dir: ok") {
		t.Errorf("ops GET /healthz = %d %q", code, body)
	}
	if code, body, _ := opsGet("/readyz", ""); code != http.StatusOK || body != "ready\n" {
		t.Errorf("ops GET /readyz = %d %q", code, body)
	}
	if code, body, _ := opsGet("/metrics", ""); code != http.StatusUnauthorized || strings.Contains(body, "app_export_runs_total") {
		t.Errorf("ops GET /metrics without a token = %d %q", code, body)
	}
	if code, _, _ := opsGet("/metrics", "Bearer wrong-token"); code != http.StatusUnauthorized {
		t.Errorf("ops GET /metrics with a wrong token = %d", code)
	}
	if code, body, header := opsGet("/metrics", "Bearer "+metricsToken); code != http.StatusOK {
		t.Errorf("ops GET /metrics with the token = %d %s", code, body)
	} else {
		if ct := header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
			t.Errorf("ops metrics Content-Type = %q", ct)
		}
		for _, metric := range []string{
			"app_export_runs_total", "app_export_duration_seconds", "app_export_rows_total",
			"app_retry_attempts_total", "app_active_jobs",
		} {
			if !strings.Contains(body, metric) {
				t.Errorf("ops metrics missing %s", metric)
			}
		}
	}

	noRedirect := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	browser := &http.Client{Timeout: 10 * time.Second, Jar: jar}

	do := func(client *http.Client, method, path, body, contentType string) (*http.Response, string) {
		t.Helper()
		request, err := http.NewRequest(method, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if contentType != "" {
			request.Header.Set("Content-Type", contentType)
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer func() { _ = response.Body.Close() }()
		data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		if err != nil {
			t.Fatal(err)
		}
		return response, string(data)
	}

	// The operations routes live on their own loopback listener, never on the UI port.
	for _, opsPath := range []string{"/healthz", "/readyz", "/metrics"} {
		response, _ := do(noRedirect, http.MethodGet, opsPath, "", "")
		defer response.Body.Close()
		if response.StatusCode != http.StatusNotFound {
			t.Errorf("UI GET %s = %d, want 404", opsPath, response.StatusCode)
		}
	}

	// An unsigned browser is sent to the sign-in page, and the API says no.
	response, _ := do(noRedirect, http.MethodGet, "/", "", "")
	defer response.Body.Close()
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/login" {
		t.Errorf("GET / without a session: %d to %q", response.StatusCode, response.Header.Get("Location"))
	}
	response, page := do(noRedirect, http.MethodGet, "/login", "", "")
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(page, "login-form") {
		t.Errorf("the sign-in page: %d", response.StatusCode)
	}
	response, body := do(noRedirect, http.MethodGet, "/api/state", "", "")
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "sign in first") {
		t.Errorf("GET /api/state without a session: %d %s", response.StatusCode, body)
	}

	// A body that is not labelled JSON is refused, and a wrong password is a
	// plain 401 with no cookie.
	response, _ = do(noRedirect, http.MethodPost, "/api/login",
		`{"username":"admin","password":"wrong-password-1"}`, "text/plain")
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("a text/plain login: %d, want 415", response.StatusCode)
	}
	response, body = do(noRedirect, http.MethodPost, "/api/login",
		`{"username":"admin","password":"wrong-password-1"}`, "application/json")
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Errorf("a wrong password: %d %s, want 401", response.StatusCode, body)
	}

	// The right password signs in and sets the cookie.
	response, body = do(browser, http.MethodPost, "/api/login",
		fmt.Sprintf(`{"username":"admin","password":%q}`, token), "application/json")
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(body, `"ok":true`) {
		t.Fatalf("the sign-in: %d %s", response.StatusCode, body)
	}
	response, page = do(browser, http.MethodGet, "/", "", "")
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(page, "Mongo&nbsp;Scoop") {
		t.Errorf("GET / after sign-in: %d", response.StatusCode)
	}
	response, body = do(browser, http.MethodGet, "/api/state", "", "")
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(body, `"is_admin":true`) || !strings.Contains(body, `"version"`) {
		t.Fatalf("GET /api/state after sign-in: %d %s", response.StatusCode, body)
	}
	// Guard: stop before the save call if the server would use any mongosh
	// other than the test's missing path (for example a real host binary).
	var state struct {
		MongoshBin string `json:"mongosh_bin"`
	}
	if err := json.Unmarshal([]byte(body), &state); err != nil {
		t.Fatalf("decode the sign-in state: %v", err)
	}
	if state.MongoshBin != guardedMongosh {
		t.Fatalf("the server would use mongosh %q, want the guarded path %q", state.MongoshBin, guardedMongosh)
	}

	// Bad input at the API edge gets a 400 or a 404 instead of a saved source.
	response, body = do(browser, http.MethodPost, "/api/connection",
		`{"name":"Bad","host":"localhost","port":"not-a-port","database":"sales","username":"u","password":"p"}`,
		"application/json")
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Errorf("a bad port save: %d %s, want 400", response.StatusCode, body)
	}
	response, body = do(browser, http.MethodPost, "/api/connection",
		`{"id":"missing-id","name":"Ghost","host":"localhost","port":"27018","database":"sales","username":"u","password":"p"}`,
		"application/json")
	defer response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Errorf("an unknown id save: %d %s, want 404", response.StatusCode, body)
	}
	response, body = do(browser, http.MethodPost, "/api/connection",
		`{"name":"E2E Source","host":"localhost","port":"27018","database":"sales","username":"u","password":"p"}`,
		"application/json")
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("a good save: %d %s", response.StatusCode, body)
	}
	var saved struct {
		ID      string `json:"id"`
		OK      bool   `json:"ok"`
		Warning string `json:"warning"`
	}
	if err := json.Unmarshal([]byte(body), &saved); err != nil || !saved.OK || saved.ID == "" {
		t.Fatalf("the save answer = %s, %v", body, err)
	}
	if !strings.Contains(saved.Warning, "not tested") || !strings.Contains(saved.Warning, "mongosh") {
		t.Fatalf("the save did not skip the connection test: %s", body)
	}
	response, body = do(browser, http.MethodGet, "/api/state", "", "")
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(body, "E2E Source") {
		t.Errorf("the saved source is not in the state: %s", body)
	}

	// A run needs a real connection and a script, before mongosh is started.
	response, body = do(browser, http.MethodPost, "/api/run",
		`{"connection_id":"nope","code":"emit([]);"}`, "application/json")
	defer response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Errorf("a run with no connection: %d %s, want 404", response.StatusCode, body)
	}
	response, body = do(browser, http.MethodPost, "/api/run",
		fmt.Sprintf(`{"connection_id":%q,"code":"   "}`, saved.ID), "application/json")
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Errorf("a run with an empty script: %d %s, want 400", response.StatusCode, body)
	}

	// Signing out ends the session at once.
	response, body = do(browser, http.MethodPost, "/api/logout", `{}`, "application/json")
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("the sign-out: %d %s", response.StatusCode, body)
	}
	response, _ = do(browser, http.MethodGet, "/api/state", "", "")
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /api/state after sign-out: %d, want 401", response.StatusCode)
	}
}

// withEnv returns env with key set to value. It replaces an existing key,
// including a different case, because Windows treats Path and PATH as one name.
func withEnv(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	for _, item := range env {
		name, _, ok := strings.Cut(item, "=")
		if ok && strings.EqualFold(name, key) {
			continue
		}
		out = append(out, item)
	}
	return append(out, key+"="+value)
}
