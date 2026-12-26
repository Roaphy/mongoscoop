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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Roaphy/mongoscoop/internal/config"
)

func writeTestCertificate(t *testing.T) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func TestBuiltInTLSConfig(t *testing.T) {
	certPath, keyPath := writeTestCertificate(t)

	cfg := config.Default()
	cfg.TLSCert, cfg.TLSKey = certPath, keyPath
	enabled, tlsCfg, err := uiTLSConfig(cfg, false)
	if err != nil {
		t.Fatalf("TLS from config: %v", err)
	}
	if !enabled || tlsCfg == nil || len(tlsCfg.Certificates) != 1 {
		t.Fatalf("TLS from config was not enabled: enabled=%v cfg=%+v", enabled, tlsCfg)
	}
	if tlsCfg.MinVersion < tls.VersionTLS12 {
		t.Errorf("minimum TLS version = %x, want TLS 1.2 or newer", tlsCfg.MinVersion)
	}
	if enabled, _, err := uiTLSConfig(cfg, true); err != nil || !enabled {
		t.Errorf("TLS with --tls: enabled=%v err=%v", enabled, err)
	}

	plain := config.Default()
	if enabled, tlsCfg, err := uiTLSConfig(plain, false); err != nil || enabled || tlsCfg != nil {
		t.Errorf("plain config: enabled=%v cfg=%v err=%v", enabled, tlsCfg, err)
	}
	if _, _, err := uiTLSConfig(plain, true); err == nil || !strings.Contains(err.Error(), "tls_cert") {
		t.Errorf("--tls without paths = %v, want a clear error", err)
	}

	one := config.Default()
	one.TLSCert = certPath
	if _, _, err := uiTLSConfig(one, false); err == nil || !strings.Contains(err.Error(), "both") {
		t.Errorf("one TLS path = %v, want an error naming both paths", err)
	}

	bad := config.Default()
	bad.TLSCert, bad.TLSKey = certPath, filepath.Join(t.TempDir(), "missing.pem")
	if _, _, err := uiTLSConfig(bad, false); err == nil || !strings.Contains(err.Error(), "cannot load TLS certificate") {
		t.Errorf("missing TLS key = %v, want a load error", err)
	}
}
