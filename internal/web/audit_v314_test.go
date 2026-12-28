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
	"bufio"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Roaphy/mongoscoop/internal/config"
)

func TestAuditChainValidTamperEditDeleteReorderAndKeyMismatch(t *testing.T) {
	dir := testDir(t)
	log := newAuditLog(filepath.Join(dir, "audit.json"))
	for i := 0; i < 5; i++ {
		if err := log.add(auditEntry{At: time.Now(), Username: "admin", Action: "test event", Target: "target", Detail: "line"}); err != nil {
			t.Fatal(err)
		}
	}
	path := log.path
	result := VerifyAuditFile(path)
	if !result.OK || result.Entries != 5 || result.FirstSeq != 1 || result.LastSeq != 5 {
		t.Fatalf("valid chain = %+v", result)
	}
	entries := readAuditEntries(t, path)
	for i := 1; i < len(entries); i++ {
		if entries[i-1].Seq <= entries[i].Seq || entries[i-1].PrevHash != entries[i].Hash {
			t.Fatalf("chain fields wrong at %d: %+v %+v", i, entries[i-1], entries[i])
		}
	}

	// Edit a middle entry.
	edited := append([]auditEntry(nil), entries...)
	edited[2].Detail = "changed after the fact"
	writeAuditEntries(t, path, edited)
	if res := VerifyAuditFile(path); res.OK || res.BadSeq == 0 || !strings.Contains(res.Problem, "invalid hash") {
		t.Fatalf("edit was not detected: %+v", res)
	}

	// Delete a middle entry.
	deleted := append(append([]auditEntry(nil), entries[:2]...), entries[3:]...)
	writeAuditEntries(t, path, deleted)
	if res := VerifyAuditFile(path); res.OK || res.BadSeq == 0 || res.Problem == "" {
		t.Fatalf("delete was not detected: %+v", res)
	}

	// Reorder two middle entries.
	reordered := append([]auditEntry(nil), entries...)
	reordered[2], reordered[3] = reordered[3], reordered[2]
	writeAuditEntries(t, path, reordered)
	if res := VerifyAuditFile(path); res.OK {
		t.Fatalf("reorder was not detected: %+v", res)
	}

	// Delete the newest entry; the head anchor must catch it.
	writeAuditEntries(t, path, entries[1:])
	if res := VerifyAuditFile(path); res.OK || !strings.Contains(res.Problem, "audit head") {
		t.Fatalf("newest delete was not detected: %+v", res)
	}

	// Restore then replace the key: verification must fail.
	writeAuditEntries(t, path, entries)
	replacement := make([]byte, 32)
	for i := range replacement {
		replacement[i] = 0xAB
	}
	if err := os.WriteFile(log.keyPath, []byte(hex.EncodeToString(replacement)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := VerifyAuditFile(path); res.OK || !strings.Contains(res.Problem, "signature") {
		t.Fatalf("key mismatch was not detected: %+v", res)
	}
}

func readAuditEntries(t *testing.T, path string) []auditEntry {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var entries []auditEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatal(err)
	}
	return entries
}

func writeAuditEntries(t *testing.T, path string, entries []auditEntry) {
	t.Helper()
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAuditConcurrentAddsKeepUniqueSequence(t *testing.T) {
	log := newAuditLog(filepath.Join(testDir(t), "audit.json"))
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if err := log.add(auditEntry{At: time.Now(), Username: "u", Action: "concurrent", Detail: "x"}); err != nil {
				t.Errorf("add: %v", err)
			}
		}(i)
	}
	wg.Wait()
	result := VerifyAuditFile(log.path)
	if !result.OK || result.Entries != 30 || result.LastSeq != 30 {
		t.Fatalf("chain after concurrent adds = %+v", result)
	}
}

func TestAuditPruneAndClearLeaveVerifiableCheckpoint(t *testing.T) {
	server, handler := newTestServer(t, "")
	old := time.Now().UTC().AddDate(0, 0, -40)
	if err := server.audit.add(auditEntry{At: old, Username: "admin", Action: "old event", Detail: "old"}); err != nil {
		t.Fatal(err)
	}
	if err := server.audit.add(auditEntry{At: time.Now(), Username: "admin", Action: "new event", Detail: "new"}); err != nil {
		t.Fatal(err)
	}
	kept := server.audit.entries(30)
	for _, entry := range kept {
		if entry.Action == "old event" {
			t.Fatal("old entry was not pruned")
		}
	}
	res := VerifyAuditFile(server.audit.path)
	if !res.OK || res.Checkpoint == nil {
		t.Fatalf("verify after prune = %+v", res)
	}
	if _, err := os.Stat(server.audit.checkpointPath); err != nil {
		t.Fatalf("checkpoint file missing: %v", err)
	}

	before := get(t, handler, "/api/audit")
	if !strings.Contains(before.Body.String(), `"ok":true`) || !strings.Contains(before.Body.String(), `"checkpoint"`) {
		t.Fatalf("audit API = %s", before.Body)
	}
	cleared := post(t, handler, "/api/audit/clear", `{}`)
	if cleared.Code != http.StatusOK {
		t.Fatalf("clear: %d %s", cleared.Code, cleared.Body)
	}
	after := VerifyAuditFile(server.audit.path)
	if !after.OK || after.Entries != 1 {
		t.Fatalf("verify after clear = %+v", after)
	}
	entries := readAuditEntries(t, server.audit.path)
	if entries[0].Action != "activity log cleared" || entries[0].Username == "" || entries[0].Seq <= res.LastSeq {
		t.Fatalf("tombstone = %+v", entries[0])
	}
}

func TestConfigRecoveryEntryJoinsAuditChain(t *testing.T) {
	dir := testDir(t)
	t.Setenv("MONGOSCOOP_HOME", dir)
	path := filepath.Join(dir, "config.json")
	cfg := config.Default()
	cfg.SetPath(path)
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if err := os.WriteFile(filepath.Join(backupDir, "config-20260101-000000.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(path); err != nil {
		t.Fatal(err)
	}
	res := VerifyAuditFile(filepath.Join(dir, "audit.json"))
	if !res.OK || res.Entries != 1 {
		t.Fatalf("verify recovered audit = %+v", res)
	}
	entries := readAuditEntries(t, filepath.Join(dir, "audit.json"))
	if entries[0].Action != "config auto-restored" || entries[0].Target != "config-20260101-000000.json" {
		t.Fatalf("recovery entry = %+v", entries[0])
	}
}

func TestForwardPayloadRedactsSecretsAndRowData(t *testing.T) {
	entry := auditEntry{
		At: time.Now(), Username: "admin", Action: "test failed", Target: "mongodb://user:pass@host/db",
		Detail: "connect mongodb://user:pass@host/db failed password=hunter2 token=abc123 Authorization: Bearer xyz.abc",
		Metadata: map[string]any{
			"password": "hunter2", "api_token": "abc123", "connection_string": "mongodb://user:pass@host/db",
			"row_values": []any{"row secret"}, "rows": 42,
			"nested": map[string]any{"secret": "nope", "ok": "mongodb://u:p@h/d"},
		},
	}
	event := buildAuditForwardEvent(entry)
	raw, _ := json.Marshal(event)
	text := string(raw)
	for _, secret := range []string{"hunter2", "abc123", "xyz.abc", "user:pass", "u:p", "row secret", "nope"} {
		if strings.Contains(text, secret) {
			t.Fatalf("forwarded payload holds secret %q: %s", secret, text)
		}
	}
	if !strings.Contains(text, `"rows":42`) {
		t.Fatalf("safe metadata was dropped: %s", text)
	}
	if !strings.Contains(text, "[redacted]") {
		t.Fatalf("redaction marker missing: %s", text)
	}
}

func settingsWithForwarding(t *testing.T, handler http.Handler, fields map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	body := map[string]any{
		"idle_minutes": 5, "signin_attempts": 10, "signin_lock_minutes": 15,
		"keep_days": 30, "keep_runs": 25, "preview_rows": 200, "max_rows": 1000000,
		"timeout_seconds": 300, "max_timeout_seconds": 3600,
		"max_workers": 2, "queue_limit": 4, "max_queue_wait_seconds": 60, "max_per_user": 2,
		"audit_days": 30, "company_name": "", "help_email": "", "week_start": "monday",
	}
	for key, value := range fields {
		body[key] = value
	}
	data, _ := json.Marshal(body)
	return post(t, handler, "/api/settings", string(data))
}

func TestForwardingSettingsValidationSealingAndTestEndpoint(t *testing.T) {
	received := make(chan *http.Request, 4)
	bodies := make(chan []byte, 4)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received <- r
		bodies <- body
		w.WriteHeader(http.StatusNoContent)
	}))
	defer webhook.Close()

	_, handler := newTestServer(t, "")
	state := get(t, handler, "/api/state")
	if !strings.Contains(state.Body.String(), `"audit_forward_enabled":false`) {
		t.Fatalf("forwarding is not off by default: %s", state.Body)
	}

	plainDenied := settingsWithForwarding(t, handler, map[string]any{
		"audit_forward_enabled": true, "audit_webhook_url": webhook.URL,
	})
	if plainDenied.Code != http.StatusBadRequest || !strings.Contains(plainDenied.Body.String(), "https") {
		t.Fatalf("plain http without opt-in: %d %s", plainDenied.Code, plainDenied.Body)
	}
	badURL := settingsWithForwarding(t, handler, map[string]any{
		"audit_forward_enabled": true, "audit_webhook_url": "https://user:pass@example.com/audit",
	})
	if badURL.Code != http.StatusBadRequest {
		t.Fatalf("URL with a password: %d %s", badURL.Code, badURL.Body)
	}
	noTarget := settingsWithForwarding(t, handler, map[string]any{"audit_forward_enabled": true})
	if noTarget.Code != http.StatusBadRequest {
		t.Fatalf("enabled without a target: %d %s", noTarget.Code, noTarget.Body)
	}

	enabled := settingsWithForwarding(t, handler, map[string]any{
		"audit_forward_enabled": true, "audit_webhook_url": webhook.URL,
		"audit_webhook_allow_http": true, "audit_webhook_secret": "shared-secret-value",
	})
	if enabled.Code != http.StatusOK {
		t.Fatalf("enable forwarding: %d %s", enabled.Code, enabled.Body)
	}
	// The URL and HMAC secret are sealed on disk.
	configData, err := os.ReadFile(filepath.Join(os.Getenv("MONGOSCOOP_HOME"), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(configData), "shared-secret-value") {
		t.Fatal("webhook HMAC secret is stored in plain text")
	}
	if strings.Contains(string(configData), webhook.URL) {
		t.Fatal("webhook URL is stored in plain text")
	}
	if !strings.Contains(string(configData), `"audit_webhook_url_enc"`) || !strings.Contains(string(configData), `"audit_webhook_secret_enc"`) {
		t.Fatalf("sealed fields missing on disk: %s", configData)
	}
	loaded, err := config.Load(filepath.Join(os.Getenv("MONGOSCOOP_HOME"), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.AuditWebhookURL != webhook.URL || loaded.AuditWebhookSecret != "shared-secret-value" {
		t.Fatalf("sealed forwarding values did not unseal: %+v", loaded.AuditWebhookURL)
	}

	tested := post(t, handler, "/api/audit/forward/test", `{}`)
	if tested.Code != http.StatusOK {
		t.Fatalf("test forwarding: %d %s", tested.Code, tested.Body)
	}
	var event auditForwardEvent
	var req *http.Request
	var body []byte
	deadline := time.After(3 * time.Second)
	for event.Action != "audit forwarding test" {
		select {
		case req = <-received:
			body = <-bodies
			event = auditForwardEvent{}
			if err := json.Unmarshal(body, &event); err != nil {
				t.Fatal(err)
			}
			if event.Action == "settings saved" {
				continue
			}
		case <-deadline:
			t.Fatal("webhook did not receive the audit forwarding test event")
		}
	}
	if req.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("content type = %q", req.Header.Get("Content-Type"))
	}
	mac := hmac.New(sha256.New, []byte("shared-secret-value"))
	mac.Write(body)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if got := req.Header.Get("X-Mongoscoop-Signature"); got != want {
		t.Fatalf("signature = %q, want %q", got, want)
	}
	if strings.Contains(string(body), "shared-secret-value") {
		t.Fatalf("payload holds the HMAC secret: %s", body)
	}
	if event.Actor != "admin" || event.Time == "" {
		t.Fatalf("test event = %+v", event)
	}

	// Turning forwarding off stops queued delivery, and test reports off.
	disabled := settingsWithForwarding(t, handler, map[string]any{"audit_forward_enabled": false})
	if disabled.Code != http.StatusOK {
		t.Fatalf("disable forwarding: %d %s", disabled.Code, disabled.Body)
	}
	again := post(t, handler, "/api/audit/forward/test", `{}`)
	if again.Code == http.StatusOK {
		t.Fatalf("test with forwarding off = %d %s", again.Code, again.Body)
	}
}

func TestForwardingWebhookRetriesBoundedAndQueueDoesNotBlock(t *testing.T) {
	attempts := 0
	var mu sync.Mutex
	done := make(chan struct{}, 1)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempts++
		n := attempts
		mu.Unlock()
		if n < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		select {
		case done <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer webhook.Close()

	f := newAuditForwarder(auditForwardSettings{Enabled: true, WebhookURL: webhook.URL, WebhookAllowHTTP: true})
	defer f.Close()
	f.baseDelay = time.Millisecond
	f.Update(auditForwardSettings{Enabled: true, WebhookURL: webhook.URL, WebhookAllowHTTP: true})
	if err := f.testDelivery(t.Context(), "admin"); err != nil {
		t.Fatalf("testDelivery after retries: %v", err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("webhook retries did not finish")
	}
	mu.Lock()
	got := attempts
	mu.Unlock()
	if got != 3 {
		t.Fatalf("attempts = %d, want 3", got)
	}

	// A slow target fills the bounded queue, drops forwarded copies, and never
	// blocks the caller's enqueue.
	block := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-block
		w.WriteHeader(http.StatusNoContent)
	}))
	defer slow.Close()
	defer close(block)
	f2 := newAuditForwarder(auditForwardSettings{Enabled: true, WebhookURL: slow.URL, WebhookAllowHTTP: true})
	defer f2.Close()
	f2.baseDelay = time.Millisecond
	f2.Update(auditForwardSettings{Enabled: true, WebhookURL: slow.URL, WebhookAllowHTTP: true})
	start := time.Now()
	for i := 0; i < auditForwardQueueSize*2+5; i++ {
		f2.enqueue(auditEntry{At: time.Now(), Username: "admin", Action: "burst"})
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("enqueue blocked for %s", elapsed)
	}
	stats := f2.Stats()
	if stats.Dropped == 0 || stats.QueueLength > auditForwardQueueSize {
		t.Fatalf("queue stats = %+v", stats)
	}
}

func TestForwardingSyslogTCPAndUDP(t *testing.T) {
	tcpListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tcpListener.Close() }()
	tcpLines := make(chan string, 1)
	go func() {
		conn, acceptErr := tcpListener.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		line, _ := bufio.NewReader(conn).ReadString('\n')
		tcpLines <- line
	}()
	f := newAuditForwarder(auditForwardSettings{})
	defer f.Close()
	f.baseDelay = time.Millisecond
	settings := auditForwardSettings{Enabled: true, SyslogAddr: tcpListener.Addr().String()}
	if err2 := f.testDelivery(t.Context(), "admin"); err2 == nil {
		// testDelivery uses the forwarder's own settings.
		t.Fatal("expected testDelivery to use the updated settings")
	}
	f.Update(settings)
	if err2 := f.testDelivery(t.Context(), "admin"); err2 != nil {
		t.Fatalf("syslog TCP testDelivery: %v", err2)
	}
	select {
	case line := <-tcpLines:
		var event auditForwardEvent
		if err2 := json.Unmarshal([]byte(line), &event); err2 != nil || event.Action != "audit forwarding test" {
			t.Fatalf("syslog line = %q, %v", line, err2)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no syslog TCP line")
	}

	udpConn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = udpConn.Close() }()
	if err2 := udpConn.SetReadDeadline(time.Now().Add(3 * time.Second)); err2 != nil {
		t.Fatal(err2)
	}
	f.Update(auditForwardSettings{Enabled: true, SyslogAddr: "udp://" + udpConn.LocalAddr().String()})
	if err2 := f.testDelivery(t.Context(), "admin"); err2 != nil {
		t.Fatalf("syslog UDP testDelivery: %v", err2)
	}
	buf := make([]byte, 4096)
	n, _, err := udpConn.ReadFrom(buf)
	if err != nil {
		t.Fatalf("UDP read: %v", err)
	}
	var event auditForwardEvent
	if err := json.Unmarshal(buf[:n], &event); err != nil || event.Action != "audit forwarding test" {
		t.Fatalf("UDP event = %q, %v", buf[:n], err)
	}
}

func TestNewAuditEventsCoverExportDownloadScriptAndShare(t *testing.T) {
	handler := newServer(t, "")
	connID := saveConnection(t, handler)
	script := post(t, handler, "/api/script",
		`{"name":"Sales script","code":"// FAKE_ROWS\n// password=scriptsecretvalue\nemit(db.c.find().toArray());"}`)
	if script.Code != http.StatusOK {
		t.Fatalf("save script: %d %s", script.Code, script.Body)
	}
	var saved struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(script.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	sharedScript := post(t, handler, "/api/script/share", `{"id":"`+saved.ID+`","visibility":"public"}`)
	if sharedScript.Code != http.StatusOK {
		t.Fatalf("share script: %d %s", sharedScript.Code, sharedScript.Body)
	}
	run := post(t, handler, "/api/run", `{"connection_id":"`+connID+`","script_id":"`+saved.ID+`","code":"// FAKE_ROWS\n// password=scriptsecretvalue\nemit(db.c.find().toArray());","label":"Sales script"}`)
	if run.Code != http.StatusOK || !strings.Contains(run.Body.String(), `"ok":true`) {
		t.Fatalf("run: %d %s", run.Code, run.Body)
	}
	var answer struct {
		Run struct {
			ID string `json:"id"`
		} `json:"run"`
		Download string `json:"download"`
	}
	if err := json.Unmarshal(run.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if got := get(t, handler, answer.Download); got.Code != http.StatusOK {
		t.Fatalf("download: %d", got.Code)
	}
	share := post(t, handler, "/api/runs/share", `{"id":"`+answer.Run.ID+`","visibility":"public"}`)
	if share.Code != http.StatusOK {
		t.Fatalf("share run: %d %s", share.Code, share.Body)
	}
	del := post(t, handler, "/api/script/delete", `{"id":"`+saved.ID+`"}`)
	if del.Code != http.StatusOK {
		t.Fatalf("delete script: %d %s", del.Code, del.Body)
	}

	entries := readAuditEntries(t, filepath.Join(os.Getenv("MONGOSCOOP_HOME"), "audit.json"))
	seen := map[string]auditEntry{}
	for _, entry := range entries {
		seen[entry.Action] = entry
	}
	for _, action := range []string{"script saved", "script shared", "export completed", "file downloaded", "run share changed", "script deleted"} {
		entry, ok := seen[action]
		if !ok {
			t.Fatalf("missing audit action %q; actions = %v", action, seen)
		}
		if entry.Username == "" || entry.At.IsZero() || entry.Target == "" || entry.Hash == "" || entry.Seq == 0 {
			t.Fatalf("entry %q lacks fields: %+v", action, entry)
		}
	}
	exportEntry := seen["export completed"]
	if exportEntry.Metadata["script_id"] != saved.ID || exportEntry.Metadata["file_type"] != "xlsx" || exportEntry.Metadata["connection"] == "" {
		t.Fatalf("export metadata = %+v", exportEntry.Metadata)
	}
	downloadEntry := seen["file downloaded"]
	if downloadEntry.Target != answer.Run.ID || downloadEntry.Metadata["file_type"] != "xlsx" {
		t.Fatalf("download entry = %+v", downloadEntry)
	}
	raw, _ := os.ReadFile(filepath.Join(os.Getenv("MONGOSCOOP_HOME"), "audit.json"))
	if strings.Contains(string(raw), "scriptsecretvalue") || strings.Contains(string(raw), "testpass") {
		t.Fatal("audit log holds script code or a password")
	}
	if res := VerifyAuditFile(filepath.Join(os.Getenv("MONGOSCOOP_HOME"), "audit.json")); !res.OK {
		t.Fatalf("chain verify = %+v", res)
	}
}
