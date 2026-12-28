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

package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testFingerprint() string {
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(make([]byte, 32))
}

func validSSHConnection() Connection {
	return Connection{
		Name: "SSH sales", Host: "db.example.test", Port: "27017", Database: "sales",
		Username: "reader", Password: "dbpass",
		SSHHost: "bastion.example.test", SSHPort: "22", SSHUser: "ops",
		SSHAuth: "password", SSHPassword: "ssh-pass", SSHFingerprint: testFingerprint(),
	}
}

func TestValidateSSHConnection(t *testing.T) {
	conn := validSSHConnection()
	if problem := ValidateConnection(conn, false); problem != nil {
		t.Fatalf("valid SSH connection refused: %v", problem)
	}

	// Host-key verification is mandatory.
	conn = validSSHConnection()
	conn.SSHFingerprint = ""
	problem := ValidateConnection(conn, false)
	if problem == nil || problem.Field != "ssh_fingerprint" || !strings.Contains(strings.ToLower(problem.Message), "host") {
		t.Fatalf("SSH without host key verification: %v", problem)
	}

	// SSH needs a jump host once any SSH field is set.
	conn = validSSHConnection()
	conn.SSHHost = ""
	if problem2 := ValidateConnection(conn, false); problem2 == nil || problem2.Field != "ssh_host" {
		t.Fatalf("SSH fields without a host: %v", problem2)
	}

	// A bad fingerprint is refused at save.
	conn = validSSHConnection()
	conn.SSHFingerprint = "nope"
	if problem2 := ValidateConnection(conn, false); problem2 == nil || problem2.Field != "ssh_fingerprint" {
		t.Fatalf("bad SSH fingerprint: %v", problem2)
	}

	// A key path that is missing is refused clearly.
	conn = validSSHConnection()
	conn.SSHAuth = "key"
	conn.SSHKeyPath = filepath.Join(t.TempDir(), "missing-key")
	conn.SSHPassword = ""
	if problem2 := ValidateConnection(conn, false); problem2 == nil || problem2.Field != "ssh_key_path" {
		t.Fatalf("missing SSH key: %v", problem2)
	}

	// mongodb+srv:// is rejected with SSH, never silently direct.
	conn = validSSHConnection()
	conn.Host, conn.Port, conn.Database = "", "", ""
	conn.URIString = "mongodb+srv://reader:dbpass@cluster.example.test/sales"
	problem = ValidateConnection(conn, true)
	if problem == nil || !strings.Contains(problem.Message, "mongodb+srv") {
		t.Fatalf("SRV with SSH: %v", problem)
	}
	if _, err := conn.URI(); err == nil || !strings.Contains(err.Error(), "mongodb+srv") {
		t.Fatalf("URI() allowed SRV with SSH: %v", err)
	}

	// Proxy options cannot be set by hand beside the tunnel.
	conn = validSSHConnection()
	conn.Options = "proxyHost=evil"
	if problem := ValidateConnection(conn, false); problem == nil || problem.Field != "options" {
		t.Fatalf("hand-written proxy option: %v", problem)
	}
	conn = validSSHConnection()
	conn.Options = "tls=true&proxyPort=1080"
	if _, err := conn.URI(); err == nil {
		t.Fatal("URI() allowed a hand-written proxy option with SSH")
	}
}

func TestValidateSSHConnectionRejectsUnsafeFilePaths(t *testing.T) {
	conn := validSSHConnection()
	conn.SSHAuth = "key"
	conn.SSHPassword = ""
	conn.SSHKeyPath = filepath.Join("keys", "id_ed25519")
	if problem := ValidateConnection(conn, false); problem == nil || problem.Field != "ssh_key_path" || !strings.Contains(problem.Message, "absolute path") {
		t.Fatalf("relative SSH key path: %v", problem)
	}

	conn = validSSHConnection()
	conn.SSHKnownHosts = filepath.Join("..", "known_hosts")
	if problem := ValidateConnection(conn, false); problem == nil || problem.Field != "ssh_known_hosts" || !strings.Contains(problem.Message, "absolute path") {
		t.Fatalf("relative known_hosts path: %v", problem)
	}
}

func TestSSHSecretsSealedOnDisk(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	conn := validSSHConnection()
	conn.SSHKeyPath = ""
	conn.SSHAuth = "password"
	conn.SSHPassphrase = "key-pass-secret"
	cfg.PutConnection(conn)
	if err2 := cfg.Save(); err2 != nil {
		t.Fatal(err2)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, secret := range []string{"ssh-pass", "key-pass-secret", "dbpass"} {
		if strings.Contains(text, secret) {
			t.Errorf("config file holds %q in clear text", secret)
		}
	}
	for _, key := range []string{"ssh_password_enc", "ssh_passphrase_enc"} {
		if !strings.Contains(text, key) {
			t.Errorf("config file lacks %s", key)
		}
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	saved, ok := loaded.FindConnection(conn.Name)
	if !ok {
		t.Fatal("saved SSH connection is missing after reload")
	}
	if saved.SSHPassword != "ssh-pass" || saved.SSHPassphrase != "key-pass-secret" {
		t.Fatalf("SSH secrets did not open again: password=%q passphrase=%q", saved.SSHPassword, saved.SSHPassphrase)
	}
	if saved.SSHPort != "22" || !saved.SSHEnabled() {
		t.Fatalf("SSH settings changed on reload: %+v", saved)
	}
	if got := saved.SSHWhere(); strings.Contains(got, "ssh-pass") || !strings.Contains(got, "ops@bastion.example.test:22") {
		t.Fatalf("SSHWhere = %q", got)
	}

	// Turning SSH off clears the saved secrets too.
	saved.SSHHost = ""
	loaded.PutConnection(saved)
	if err := loaded.Save(); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if strings.Contains(string(raw), "ssh_password_enc") || strings.Contains(string(raw), "ssh_passphrase_enc") {
		t.Errorf("turning SSH off left sealed secrets in the config: %s", raw)
	}
}
