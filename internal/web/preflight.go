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
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Roaphy/mongoscoop/internal/config"
)

// PreflightReport is the result of the environment checks that must pass
// before mongoscoop can serve runs: a working mongosh, a writable data folder
// and a usable port. The same report is shown in /healthz and in Settings.
type PreflightReport struct {
	OK             bool   `json:"ok"`
	MongoshOK      bool   `json:"mongosh_ok"`
	MongoshBin     string `json:"mongosh_bin"`
	MongoshVersion string `json:"mongosh_version,omitempty"`
	MongoshError   string `json:"mongosh_error,omitempty"`
	DataDirOK      bool   `json:"data_dir_ok"`
	DataDir        string `json:"data_dir"`
	DataDirError   string `json:"data_dir_error,omitempty"`
	Port           int    `json:"port,omitempty"`
	PortOK         bool   `json:"port_ok"`
	PortStatus     string `json:"port_status,omitempty"`
	PortHolder     string `json:"port_holder,omitempty"`
}

var mongoshVersionPattern = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// mongoshHealthRefresh is how long /healthz keeps a mongosh version before it
// runs mongosh --version again. GUI state and Settings use the cached value.
const mongoshHealthRefresh = 30 * time.Second

// A cold mongosh start on a small VM can take more than 5 seconds. Give the
// version probe enough room so startup preflight does not kill it early.
const mongoshVersionTimeout = 20 * time.Second

func mongoshBinName(bin string) string {
	bin = strings.TrimSpace(bin)
	if bin == "" {
		return config.DefaultMongoshBin
	}
	return bin
}

// CheckMongosh runs mongosh --version and accepts a MongoDB Shell version 1.0
// or newer. A missing binary or an old version explains how to fix it.
func CheckMongosh(bin string) (string, error) {
	bin = mongoshBinName(bin)
	ctx, cancel := context.WithTimeout(context.Background(), mongoshVersionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) || strings.Contains(strings.ToLower(err.Error()), "executable file not found") || strings.Contains(strings.ToLower(err.Error()), "system cannot find the file") {
			return "", fmt.Errorf("mongosh was not found at %q; install mongosh or set mongosh_bin in config.json", bin)
		}
		if len(text) > 0 {
			return "", fmt.Errorf("mongosh at %q could not be started: %w (%s)", bin, err, firstLine(text))
		}
		return "", fmt.Errorf("mongosh at %q could not be started: %w", bin, err)
	}
	match := mongoshVersionPattern.FindStringSubmatch(text)
	if len(match) != 4 {
		return "", fmt.Errorf("mongosh at %q did not report a version (got %q)", bin, firstLine(text))
	}
	major, _ := strconv.Atoi(match[1])
	if major < 1 {
		return "", fmt.Errorf("mongosh %s at %q is not a supported version; install mongosh 1.0 or newer", match[0], bin)
	}
	return match[0], nil
}

// CheckDataDir makes sure dir exists, is a folder and accepts a new file. A
// missing folder is created so a fresh install can keep its first run.
func CheckDataDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return errors.New("the data folder is not set")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("the data folder %s cannot be used: %w", dir, err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("the data folder %s is not available: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("the data folder %s is not a directory", dir)
	}
	probe, err := os.CreateTemp(dir, ".preflight-*")
	if err != nil {
		return fmt.Errorf("the data folder %s is not writable by this account: %w", dir, err)
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return nil
}

// StartupCheck runs the preflight checks before the server starts. A missing
// mongosh or an unusable data folder stops startup with a clear message.
func StartupCheck(cfg *config.Config) (PreflightReport, error) {
	dir, err := config.Dir()
	if err != nil {
		return PreflightReport{}, err
	}
	report := PreflightReport{DataDir: dir, MongoshBin: config.DefaultMongoshBin}
	if cfg != nil && strings.TrimSpace(cfg.MongoshBin) != "" {
		report.MongoshBin = strings.TrimSpace(cfg.MongoshBin)
	}
	if err2 := CheckDataDir(dir); err2 != nil {
		report.DataDirError = err2.Error()
		return report, err2
	}
	report.DataDirOK = true
	version, err := CheckMongosh(report.MongoshBin)
	if err != nil {
		report.MongoshError = err.Error()
		return report, err
	}
	report.MongoshOK = true
	report.MongoshVersion = version
	report.OK = true
	return report, nil
}

// SeedMongosh stores the version StartupCheck found, so the first GUI load
// does not start mongosh again.
func (s *Server) SeedMongosh(bin, version string) {
	version = strings.TrimSpace(version)
	if s == nil || version == "" {
		return
	}
	s.storeMongosh(mongoshBinName(bin), version, nil)
}

func (s *Server) storeMongosh(bin, version string, err error) {
	if s == nil {
		return
	}
	s.preflightMu.Lock()
	s.mongoshBin = bin
	s.mongoshVersion = version
	s.mongoshErr = err
	s.mongoshCheckedAt = time.Now()
	s.preflightMu.Unlock()
}

// cachedMongosh returns the last check for bin. A different binary path is a
// miss, so changing mongosh_bin in config is noticed at once.
func (s *Server) cachedMongosh(bin string) (string, time.Time, bool, error) {
	if s == nil {
		return "", time.Time{}, false, nil
	}
	s.preflightMu.Lock()
	defer s.preflightMu.Unlock()
	if s.mongoshBin != bin || s.mongoshCheckedAt.IsZero() {
		return "", time.Time{}, false, nil
	}
	return s.mongoshVersion, s.mongoshCheckedAt, true, s.mongoshErr
}

// checkMongosh uses the cached version when the binary path matches and the
// result is within maxAge. A negative maxAge accepts any cached result for the
// same binary. force runs mongosh now and replaces the cache.
func (s *Server) checkMongosh(bin string, maxAge time.Duration, force bool) (string, error) {
	bin = mongoshBinName(bin)
	if !force {
		if version, checkedAt, ok, err := s.cachedMongosh(bin); ok && (maxAge < 0 || time.Since(checkedAt) <= maxAge) {
			return version, err
		}
	}
	version, err := CheckMongosh(bin)
	s.storeMongosh(bin, version, err)
	return version, err
}

// Preflight returns the live environment checks for the GUI and Settings. The
// mongosh version comes from the cache so opening the GUI stays fast.
func (s *Server) Preflight() PreflightReport {
	return s.preflight(false, -1)
}

// healthPreflight lets /healthz refresh an expired mongosh check, without
// starting mongosh on every probe.
func (s *Server) healthPreflight() PreflightReport {
	return s.preflight(false, mongoshHealthRefresh)
}

func (s *Server) preflight(force bool, maxAge time.Duration) PreflightReport {
	report := PreflightReport{PortOK: true}
	s.mu.Lock()
	bin := config.DefaultMongoshBin
	if s.cfg != nil && strings.TrimSpace(s.cfg.MongoshBin) != "" {
		bin = strings.TrimSpace(s.cfg.MongoshBin)
	}
	dir := s.dataDir
	port := s.listenPort
	s.mu.Unlock()
	report.MongoshBin = bin
	report.DataDir = dir
	report.Port = port
	if port > 0 {
		report.PortStatus = "listening"
	}
	if err := CheckDataDir(dir); err != nil {
		report.DataDirError = err.Error()
	} else {
		report.DataDirOK = true
	}
	if version, err := s.checkMongosh(bin, maxAge, force); err != nil {
		report.MongoshError = err.Error()
	} else {
		report.MongoshOK = true
		report.MongoshVersion = version
	}
	report.OK = report.MongoshOK && report.DataDirOK && report.PortOK
	return report
}

// handleDiagnostics returns the current preflight report to the Settings page.
// A POST is the Check again button and runs mongosh now.
func (s *Server) handleDiagnostics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if !viewerOf(r).isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can check diagnostics")
		return
	}
	writeJSON(w, http.StatusOK, s.preflight(r.Method == http.MethodPost, -1))
}

// SetListenPort records the port the UI listener is bound to.
func (s *Server) SetListenPort(port int) {
	s.mu.Lock()
	s.listenPort = port
	s.mu.Unlock()
}

// HealthText is the plain-text body of /healthz. The first line stays "ok"
// while every check passes, and names the failing check when it does not.
func (r PreflightReport) HealthText() (int, string) {
	var b strings.Builder
	status := http.StatusOK
	if r.OK {
		b.WriteString("ok\n")
	} else {
		status = http.StatusServiceUnavailable
		b.WriteString("not ok\n")
	}
	if r.MongoshOK {
		fmt.Fprintf(&b, "mongosh: %s (%s)\n", r.MongoshVersion, r.MongoshBin)
	} else {
		fmt.Fprintf(&b, "mongosh: %s\n", r.MongoshError)
	}
	if r.DataDirOK {
		fmt.Fprintf(&b, "data_dir: ok (%s)\n", r.DataDir)
	} else {
		fmt.Fprintf(&b, "data_dir: %s\n", r.DataDirError)
	}
	if r.Port > 0 {
		fmt.Fprintf(&b, "port: %d (%s)\n", r.Port, r.PortStatus)
	}
	return status, b.String()
}

func firstLine(text string) string {
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	text = strings.TrimSpace(text)
	if len(text) > 200 {
		text = text[:200]
	}
	return text
}
