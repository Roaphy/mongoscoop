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
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

// testSSHServer is a minimal in-process SSH jump host for web tests. The fake
// mongosh does not open a proxy socket, so the server only needs to complete
// the SSH handshake and count authenticated sessions.
type testSSHServer struct {
	ln       net.Listener
	signer   ssh.Signer
	password string
	mu       sync.Mutex
	authed   int
	conns    []net.Conn
	closed   bool
	wg       sync.WaitGroup
}

func newTestSSHServer(t *testing.T, password string) *testSSHServer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &testSSHServer{ln: ln, signer: signer, password: password}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, c)
			s.mu.Unlock()
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				defer func() { _ = c.Close() }()
				cfg := &ssh.ServerConfig{PasswordCallback: func(meta ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
					if string(pass) == s.password {
						return nil, nil
					}
					return nil, fmt.Errorf("denied")
				}}
				cfg.AddHostKey(s.signer)
				serverConn, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				s.mu.Lock()
				s.authed++
				s.mu.Unlock()
				defer func() { _ = serverConn.Close() }()
				go ssh.DiscardRequests(reqs)
				for newCh := range chans {
					_ = newCh.Reject(ssh.UnknownChannelType, "test server opens no channels")
				}
			}()
		}
	}()
	t.Cleanup(func() {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		s.closed = true
		conns := append([]net.Conn(nil), s.conns...)
		s.mu.Unlock()
		_ = ln.Close()
		for _, c := range conns {
			_ = c.Close()
		}
		s.wg.Wait()
	})
	return s
}

func (s *testSSHServer) Addr() (string, string) {
	host, port, _ := net.SplitHostPort(s.ln.Addr().String())
	return host, port
}

func (s *testSSHServer) Fingerprint() string {
	return ssh.FingerprintSHA256(s.signer.PublicKey())
}

func (s *testSSHServer) Authenticated() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.authed
}

func sshConnectionBody(name, dbHost, sshHost, sshPort, sshUser, sshPass, fingerprint string) string {
	body, _ := json.Marshal(map[string]any{
		"name": name, "mode": "fields", "host": dbHost, "port": "27017",
		"database": "sales", "auth_database": "admin", "username": "reader", "password": "dbpass",
		"ssh_host": sshHost, "ssh_port": sshPort, "ssh_user": sshUser, "ssh_auth": "password",
		"ssh_password": sshPass, "ssh_fingerprint": fingerprint, "groups": []string{"public"},
	})
	return string(body)
}

func TestSSHConnectionRunsThroughTunnelAndRedactsState(t *testing.T) {
	server, handler := newTestServer(t, "")
	boss := login(t, handler, "admin", testPassword)
	fake := newTestSSHServer(t, "ssh-pass")
	sshHost, sshPort := fake.Addr()

	body := sshConnectionBody("SSH sales", "db.example.test", sshHost, sshPort, "ops", "ssh-pass", fake.Fingerprint())
	saved := boss.post(t, "/api/connection", body)
	if saved.Code != http.StatusOK {
		t.Fatalf("save SSH connection: %d %s", saved.Code, saved.Body)
	}
	var answer struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(saved.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if fake.Authenticated() == 0 {
		t.Fatal("saving the SSH connection did not authenticate through the jump host")
	}

	// State names the jump host and never sends its password or the database
	// password back to the browser.
	state := boss.get(t, "/api/state")
	if state.Code != http.StatusOK {
		t.Fatalf("state: %d %s", state.Code, state.Body)
	}
	stateBody := state.Body.String()
	for _, secret := range []string{"ssh-pass", "dbpass"} {
		if strings.Contains(stateBody, secret) {
			t.Errorf("state leaked %q: %s", secret, stateBody)
		}
	}
	for _, want := range []string{`"ssh_enabled":true`, `"ssh_password_set":true`, `"ssh_host":"127.0.0.1"`, `"ssh_user":"ops"`} {
		if !strings.Contains(stateBody, want) {
			t.Errorf("state lacks %s: %s", want, stateBody)
		}
	}

	// The saved config file seals the SSH password as well.
	raw, err := os.ReadFile(server.cfg.Path())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "ssh-pass") || !strings.Contains(string(raw), "ssh_password_enc") {
		t.Errorf("config file did not seal the SSH password: %s", raw)
	}

	// A run receives the loopback proxy options, keeps the original database
	// host name and never emits TLS downgrade options. The process arguments
	// hold no secrets.
	run := boss.post(t, "/api/run", fmt.Sprintf(`{"connection_id":%q,"code":"// FAKE_PROXY","label":"ssh run"}`, answer.ID))
	if run.Code != http.StatusOK {
		t.Fatalf("run through SSH: %d %s", run.Code, run.Body)
	}
	runBody := run.Body.String()
	var runAnswer struct {
		OK    bool       `json:"ok"`
		Error string     `json:"error"`
		Rows  [][]string `json:"rows"`
	}
	if err := json.Unmarshal(run.Body.Bytes(), &runAnswer); err != nil {
		t.Fatal(err)
	}
	if !runAnswer.OK || len(runAnswer.Rows) != 1 || len(runAnswer.Rows[0]) != 6 {
		t.Fatalf("run through SSH failed: %s", runBody)
	}
	row := runAnswer.Rows[0]
	if row[0] != "db.example.test:27017" || row[1] != "127.0.0.1" || row[2] == "" || row[2] == "0" {
		t.Errorf("run did not use the loopback proxy with the original host: %v", row)
	}
	if row[3] != "true" || row[4] != "true" || row[5] != "false" {
		t.Errorf("proxy auth/args/TLS flags are wrong: %v", row)
	}
	if strings.Contains(runBody, "ssh-pass") || strings.Contains(runBody, "dbpass") {
		t.Errorf("run answer leaked a secret: %s", runBody)
	}
}

func TestSSHConnectionNeverFallsBackToDirect(t *testing.T) {
	handler := newServer(t, "")
	// A port with nothing listening: the SSH dial must fail. The fake mongosh
	// would answer a direct ping with success, so a successful test answer
	// would prove a direct fallback.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	_ = ln.Close()
	fingerprintServer := newTestSSHServer(t, "unused")
	body := sshConnectionBody("Broken SSH", "localhost", host, port, "ops", "ssh-pass", fingerprintServer.Fingerprint())
	rec := post(t, handler, "/api/connection/test", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("connection test: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"ok":false`) || !strings.Contains(rec.Body.String(), "SSH connection to") {
		t.Fatalf("SSH connection test did not fail at the jump host: %s", rec.Body)
	}
	if strings.Contains(rec.Body.String(), "8.0.4") {
		t.Fatalf("connection test contacted MongoDB directly despite SSH: %s", rec.Body)
	}

	saved := post(t, handler, "/api/connection", body)
	if saved.Code != http.StatusBadRequest || !strings.Contains(saved.Body.String(), "SSH connection to") {
		t.Fatalf("save with broken SSH should be refused: %d %s", saved.Code, saved.Body)
	}
}

func TestSSHNeedsMongoshVersionAndHostKey(t *testing.T) {
	handler := newServer(t, "")
	fake := newTestSSHServer(t, "ssh-pass")
	sshHost, sshPort := fake.Addr()
	body := sshConnectionBody("Old mongosh", "db.example.test", sshHost, sshPort, "ops", "ssh-pass", fake.Fingerprint())

	t.Setenv("FAKE_MONGOSH_VERSION", "1.1.7")
	rec := post(t, handler, "/api/connection/test", body)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":false`) {
		t.Fatalf("old mongosh connection test: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "1.1.8") || !strings.Contains(rec.Body.String(), "1.1.7") {
		t.Fatalf("old mongosh error is not clear: %s", rec.Body)
	}
	if fake.Authenticated() != 0 {
		t.Fatal("the SSH tunnel was opened before the mongosh version check refused it")
	}

	t.Setenv("FAKE_MONGOSH_VERSION", "")

	// No known_hosts and no fingerprint: refused before any network dial.
	noKey := sshConnectionBody("No host key", "db.example.test", sshHost, sshPort, "ops", "ssh-pass", "")
	rec = post(t, handler, "/api/connection", noKey)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("SSH without host key verification saved: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "host") {
		t.Fatalf("host-key error is not clear: %s", rec.Body)
	}
	if fake.Authenticated() != 0 {
		t.Fatal("an SSH connection with no host-key verification reached the network")
	}

	// SRV with SSH is explicit and safe: refused at save.
	srv := `{"name":"SRV SSH","mode":"uri","uri":"mongodb+srv://reader:dbpass@cluster.example.test/sales","ssh_host":"` + sshHost + `","ssh_port":"` + sshPort + `","ssh_user":"ops","ssh_auth":"password","ssh_password":"ssh-pass","ssh_fingerprint":"` + fake.Fingerprint() + `"}`
	rec = post(t, handler, "/api/connection", srv)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "mongodb+srv") {
		t.Fatalf("SRV with SSH was not refused clearly: %d %s", rec.Code, rec.Body)
	}
}

func TestSSHConnectionRejectsUnsafeFilePathsBeforeDial(t *testing.T) {
	handler := newServer(t, "")
	fake := newTestSSHServer(t, "ssh-pass")
	sshHost, sshPort := fake.Addr()
	dir := t.TempDir()

	base := map[string]any{
		"name": "Unsafe SSH path", "mode": "fields", "host": "db.example.test", "port": "27017",
		"database": "sales", "auth_database": "admin", "username": "reader", "password": "dbpass",
		"ssh_host": sshHost, "ssh_port": sshPort, "ssh_user": "ops", "ssh_fingerprint": fake.Fingerprint(),
		"groups": []string{"public"},
	}

	badKey := dir + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "id_ed25519"
	keyBody := make(map[string]any, len(base)+2)
	for key, value := range base {
		keyBody[key] = value
	}
	keyBody["ssh_auth"] = "key"
	keyBody["ssh_key_path"] = badKey
	keyJSON, err := json.Marshal(keyBody)
	if err != nil {
		t.Fatal(err)
	}
	rec := post(t, handler, "/api/connection", string(keyJSON))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "must not contain") || !strings.Contains(rec.Body.String(), "ssh_key_path") {
		t.Fatalf("SSH key path with traversal was not refused clearly: %d %s", rec.Code, rec.Body)
	}

	knownBody := make(map[string]any, len(base)+2)
	for key, value := range base {
		knownBody[key] = value
	}
	knownBody["ssh_auth"] = "password"
	knownBody["ssh_password"] = "ssh-pass"
	knownBody["ssh_known_hosts"] = filepath.Join("ssh", "known_hosts")
	knownJSON, err := json.Marshal(knownBody)
	if err != nil {
		t.Fatal(err)
	}
	rec = post(t, handler, "/api/connection", string(knownJSON))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "absolute path") || !strings.Contains(rec.Body.String(), "ssh_known_hosts") {
		t.Fatalf("relative SSH known_hosts path was not refused clearly: %d %s", rec.Code, rec.Body)
	}

	if fake.Authenticated() != 0 {
		t.Fatal("an SSH connection with unsafe file paths reached the network")
	}
}
