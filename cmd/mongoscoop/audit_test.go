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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Roaphy/mongoscoop/internal/config"
	"github.com/Roaphy/mongoscoop/internal/web"
)

func TestAuditVerifyCommandValidAndTampered(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MONGOSCOOP_HOME", dir)
	cfg := config.Default()
	cfg.SetPath(filepath.Join(dir, "config.json"))
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	server, err := web.New(cfg, "", "test")
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	request := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"username":"admin","password":"admin"}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("login: %d %s", recorder.Code, recorder.Body)
	}
	auditPath := filepath.Join(dir, "audit.json")
	if err2 := commandAuditVerify([]string{"--file", auditPath}); err2 != nil {
		t.Fatalf("valid chain was rejected: %v", err2)
	}

	var entries []map[string]any
	data, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("login did not write an audit entry")
	}
	entries[0]["detail"] = "tampered"
	data, _ = json.Marshal(entries)
	if err := os.WriteFile(auditPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := commandAuditVerify([]string{"--file", auditPath}); err == nil {
		t.Fatal("tampered chain was accepted")
	}
}
