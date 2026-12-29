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
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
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

func writeRSA4096TestCertificate(t *testing.T) (string, string, *x509.CertPool) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(2),
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath, pool
}

func TestBuiltInHTTPSWithRSA4096(t *testing.T) {
	certPath, keyPath, pool := writeRSA4096TestCertificate(t)
	cfg := config.Default()
	cfg.TLSCert, cfg.TLSKey = certPath, keyPath
	enabled, tlsCfg, err := uiTLSConfig(cfg, false)
	if err != nil {
		t.Fatalf("TLS with RSA 4096 keys: %v", err)
	}
	if !enabled || tlsCfg == nil || len(tlsCfg.Certificates) != 1 {
		t.Fatalf("TLS with RSA 4096 keys was not enabled: enabled=%v cfg=%+v", enabled, tlsCfg)
	}
	key, ok := tlsCfg.Certificates[0].PrivateKey.(*rsa.PrivateKey)
	if !ok {
		t.Fatalf("loaded TLS private key is %T, want RSA", tlsCfg.Certificates[0].PrivateKey)
	}
	if key.N.BitLen() != 4096 {
		t.Fatalf("loaded TLS private key is %d bits, want 4096", key.N.BitLen())
	}
	leaf, err := x509.ParseCertificate(tlsCfg.Certificates[0].Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	pub, ok := leaf.PublicKey.(*rsa.PublicKey)
	if !ok || pub.N.BitLen() != 4096 {
		t.Fatalf("loaded TLS certificate public key is %T, want RSA 4096", leaf.PublicKey)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "https-ok")
		}),
		TLSConfig: tlsCfg,
	}
	served := make(chan error, 1)
	go func() { served <- server.ServeTLS(ln, "", "") }()
	t.Cleanup(func() {
		_ = server.Close()
		if serveErr := <-served; serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			t.Errorf("built-in HTTPS server stopped with error: %v", serveErr)
		}
	})

	clientTLS := &tls.Config{RootCAs: pool, ServerName: "127.0.0.1", MinVersion: tls.VersionTLS12}
	conn, err := tls.Dial("tcp", ln.Addr().String(), clientTLS)
	if err != nil {
		t.Fatalf("HTTPS handshake with built-in RSA 4096 certificate: %v", err)
	}
	state := conn.ConnectionState()
	_ = conn.Close()
	if state.Version < tls.VersionTLS12 {
		t.Fatalf("negotiated TLS version = %x, want TLS 1.2 or newer", state.Version)
	}
	if len(state.PeerCertificates) == 0 {
		t.Fatal("HTTPS handshake returned no peer certificate")
	}
	peer, ok := state.PeerCertificates[0].PublicKey.(*rsa.PublicKey)
	if !ok || peer.N.BitLen() != 4096 {
		t.Fatalf("HTTPS peer key is %T, want RSA 4096", state.PeerCertificates[0].PublicKey)
	}

	transport := &http.Transport{TLSClientConfig: clientTLS}
	defer transport.CloseIdleConnections()
	resp, err := (&http.Client{Transport: transport}).Get("https://" + ln.Addr().String() + "/")
	if err != nil {
		t.Fatalf("HTTPS GET with built-in RSA 4096 certificate: %v", err)
	}
	body, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if resp.StatusCode != http.StatusOK || string(body) != "https-ok" {
		t.Fatalf("HTTPS response = %d %q, want 200 https-ok", resp.StatusCode, body)
	}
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
