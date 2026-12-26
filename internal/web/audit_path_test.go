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
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyslogCertPathsRejectRelativeTraversalAndDirectories(t *testing.T) {
	dir := t.TempDir()
	caFile := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caFile, []byte("not a certificate yet\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	valid := auditForwardSettings{SyslogCAFile: caFile}
	if err := validateSyslogFiles(valid); err != nil {
		t.Fatalf("valid absolute CA file was refused: %v", err)
	}
	if err := validateSyslogAddr("127.0.0.1:514"); err != nil {
		t.Fatal(err)
	}

	bad := []struct {
		name string
		path string
	}{
		{"relative", "certs/ca.pem"},
		{"parent traversal", filepath.Join("..", "etc", "ca.pem")},
		{"embedded traversal", dir + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "ca.pem"},
		{"directory", dir},
		{"newline", caFile + "\n"},
		{"nul", caFile + "\x00"},
	}
	for _, tc := range bad {
		if tc.name == "directory" {
			// Directories must be rejected as well; a regular file is required.
			if err := validateSyslogFiles(auditForwardSettings{SyslogCAFile: tc.path}); err == nil || !strings.Contains(err.Error(), "regular file") {
				t.Errorf("%s path %q error = %v", tc.name, tc.path, err)
			}
			continue
		}
		if err := validateSyslogFiles(auditForwardSettings{SyslogCAFile: tc.path}); err == nil {
			t.Errorf("%s path %q was accepted", tc.name, tc.path)
		}
	}

	// A half-configured client certificate pair is refused, and both files must
	// exist before forwarding can be saved.
	half := auditForwardSettings{SyslogCertFile: caFile}
	if err := validateSyslogFiles(half); err == nil || !strings.Contains(err.Error(), "both") {
		t.Fatalf("half client certificate pair error = %v", err)
	}
	missing := auditForwardSettings{SyslogCAFile: filepath.Join(dir, "missing.pem")}
	if err := validateSyslogFiles(missing); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Fatalf("missing CA file error = %v", err)
	}
}

func TestForwardingSettingsRejectRelativeCertFile(t *testing.T) {
	_, handler := newTestServer(t, "")
	rec := settingsWithForwarding(t, handler, map[string]any{
		"audit_syslog_addr":    "127.0.0.1:514",
		"audit_syslog_ca_file": "relative/ca.pem",
	})
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "absolute path") {
		t.Fatalf("relative syslog CA file saved: %d %s", rec.Code, rec.Body)
	}
}
