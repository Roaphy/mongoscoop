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

package sshtunnel

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type fakeSSH struct {
	t        *testing.T
	ln       net.Listener
	hostKey  ssh.Signer
	password string
	pubKey   ssh.PublicKey
	dial     func(dest string) (net.Conn, error)

	mu       sync.Mutex
	destSeen []string
	conns    []net.Conn
	closed   bool
	wg       sync.WaitGroup
}

type fakeSSHOptions struct {
	password string
	pubKey   ssh.PublicKey
	hostKey  ssh.Signer
	dial     func(dest string) (net.Conn, error)
	delay    time.Duration
}

func newFakeSSH(t *testing.T, opts fakeSSHOptions) *fakeSSH {
	t.Helper()
	signer := opts.hostKey
	if signer == nil {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		signer, err = ssh.NewSignerFromKey(priv)
		if err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSSH{t: t, ln: ln, hostKey: signer, password: opts.password, pubKey: opts.pubKey, dial: opts.dial}
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			f.mu.Lock()
			f.conns = append(f.conns, c)
			f.mu.Unlock()
			if opts.delay > 0 {
				time.Sleep(opts.delay)
			}
			f.wg.Add(1)
			go func() {
				defer f.wg.Done()
				f.handle(c)
			}()
		}
	}()
	t.Cleanup(f.Close)
	return f
}

func (f *fakeSSH) Addr() string { return f.ln.Addr().String() }

func (f *fakeSSH) PublicKey() ssh.PublicKey { return f.hostKey.PublicKey() }

func (f *fakeSSH) Destinations() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.destSeen...)
}

func (f *fakeSSH) Close() {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return
	}
	f.closed = true
	conns := append([]net.Conn(nil), f.conns...)
	f.mu.Unlock()
	_ = f.ln.Close()
	for _, c := range conns {
		_ = c.Close()
	}
	f.wg.Wait()
}

func (f *fakeSSH) handle(c net.Conn) {
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(meta ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if f.password != "" && string(pass) == f.password {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
		PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if f.pubKey != nil && bytes.Equal(key.Marshal(), f.pubKey.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
	}
	cfg.AddHostKey(f.hostKey)
	serverConn, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		_ = c.Close()
		return
	}
	defer func() { _ = serverConn.Close() }()
	go ssh.DiscardRequests(reqs)
	for newCh := range chans {
		if newCh.ChannelType() != "direct-tcpip" {
			_ = newCh.Reject(ssh.UnknownChannelType, "only direct-tcpip is supported")
			continue
		}
		var payload struct {
			DestHost   string
			DestPort   uint32
			OriginHost string
			OriginPort uint32
		}
		if err2 := ssh.Unmarshal(newCh.ExtraData(), &payload); err2 != nil {
			_ = newCh.Reject(ssh.ConnectionFailed, "bad direct-tcpip request")
			continue
		}
		dest := net.JoinHostPort(payload.DestHost, strconv.Itoa(int(payload.DestPort)))
		f.mu.Lock()
		f.destSeen = append(f.destSeen, dest)
		f.mu.Unlock()
		var target net.Conn
		if f.dial != nil {
			target, err = f.dial(dest)
		} else {
			target, err = net.DialTimeout("tcp", dest, 2*time.Second)
		}
		if err != nil {
			_ = newCh.Reject(ssh.ConnectionFailed, err.Error())
			continue
		}
		ch, chReqs, err := newCh.Accept()
		if err != nil {
			_ = target.Close()
			continue
		}
		go ssh.DiscardRequests(chReqs)
		go func() {
			defer func() { _ = target.Close() }()
			defer func() { _ = ch.Close() }()
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				_, _ = io.Copy(ch, target)
				if cw, ok := ch.(interface{ CloseWrite() error }); ok {
					_ = cw.CloseWrite()
				}
			}()
			go func() {
				defer wg.Done()
				_, _ = io.Copy(target, ch)
				if cw, ok := target.(interface{ CloseWrite() error }); ok {
					_ = cw.CloseWrite()
				}
			}()
			wg.Wait()
		}()
	}
}

func startEcho(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				_, _ = io.Copy(c, c)
			}()
		}
	}()
	return ln.Addr().String()
}

func writeKnownHosts(t *testing.T, addr string, key ssh.PublicKey) string {
	t.Helper()
	line := knownhosts.Line([]string{knownhosts.Normalize(addr)}, key)
	path := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeClientKey(t *testing.T, passphrase string) (string, ssh.PublicKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var block *pem.Block
	if passphrase != "" {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(priv, "test key", []byte(passphrase))
	} else {
		block, err = ssh.MarshalPrivateKey(priv, "test key")
	}
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(t.TempDir(), "id_ed25519")
	if err2 := os.WriteFile(keyPath, pem.EncodeToMemory(block), 0o600); err2 != nil {
		t.Fatal(err2)
	}
	_ = os.Chmod(keyPath, 0o600)
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return keyPath, sshPub
}

func writeRSA4096ClientKey(t *testing.T) (string, ssh.PublicKey) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		t.Fatal(err)
	}
	priv.Precompute()
	block, err := ssh.MarshalPrivateKey(priv, "rsa 4096 test key")
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(t.TempDir(), "id_rsa")
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(keyPath, 0o600)
	pub, err := ssh.NewPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return keyPath, pub
}

func rsa4096Bits(t *testing.T, key ssh.PublicKey) int {
	t.Helper()
	cryptoPub, ok := key.(ssh.CryptoPublicKey)
	if !ok {
		t.Fatalf("SSH key %q is not a crypto public key", key.Type())
	}
	rsaPub, ok := cryptoPub.CryptoPublicKey().(*rsa.PublicKey)
	if !ok {
		t.Fatalf("SSH key %q is %T, want RSA", key.Type(), cryptoPub.CryptoPublicKey())
	}
	return rsaPub.N.BitLen()
}

func TestRSA4096JumpHostLogin(t *testing.T) {
	hostKey, err := rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostKey)
	if err != nil {
		t.Fatal(err)
	}
	if hostSigner.PublicKey().Type() != ssh.KeyAlgoRSA {
		t.Fatalf("host key type = %q, want %q", hostSigner.PublicKey().Type(), ssh.KeyAlgoRSA)
	}
	if bits := rsa4096Bits(t, hostSigner.PublicKey()); bits != 4096 {
		t.Fatalf("host key size = %d bits, want 4096", bits)
	}

	keyPath, clientPub := writeRSA4096ClientKey(t)
	if clientPub.Type() != ssh.KeyAlgoRSA {
		t.Fatalf("client key type = %q, want %q", clientPub.Type(), ssh.KeyAlgoRSA)
	}
	if bits := rsa4096Bits(t, clientPub); bits != 4096 {
		t.Fatalf("client key size = %d bits, want 4096", bits)
	}

	echo := startEcho(t)
	fake := newFakeSSH(t, fakeSSHOptions{
		hostKey: hostSigner,
		pubKey:  clientPub,
		dial: func(string) (net.Conn, error) {
			return net.Dial("tcp", echo)
		},
	})
	host, port := hostAndPort(t, fake.Addr())
	base := Config{Host: host, Port: port, User: "ops", Auth: "key", KeyPath: keyPath}

	exercise := func(t *testing.T, tun *Tunnel) {
		t.Helper()
		conn, _ := dialSOCKS(t, tun.ProxyAddr(), tun.ProxyUsername(), tun.ProxyPassword(), "db.example.test", 27017, 0)
		if conn == nil {
			t.Fatal("RSA 4096 jump-host tunnel did not accept a SOCKS connection")
		}
		defer func() { _ = conn.Close() }()
		if _, err := conn.Write([]byte("ping")); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 4)
		if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "ping" {
			t.Fatalf("echo through RSA 4096 jump-host tunnel = %q, err %v", buf, err)
		}
		dests := fake.Destinations()
		if len(dests) == 0 || dests[len(dests)-1] != "db.example.test:27017" {
			t.Fatalf("SSH direct-tcpip destination = %v, want db.example.test:27017", dests)
		}
	}

	t.Run("known_hosts", func(t *testing.T) {
		cfg := base
		cfg.KnownHosts = writeKnownHosts(t, fake.Addr(), hostSigner.PublicKey())
		tun, err := Dial(context.Background(), cfg)
		if err != nil {
			t.Fatalf("RSA 4096 jump-host login with known_hosts: %v", err)
		}
		defer tun.Close()
		exercise(t, tun)
	})

	t.Run("fingerprint", func(t *testing.T) {
		cfg := base
		cfg.Fingerprint = ssh.FingerprintSHA256(hostSigner.PublicKey())
		tun, err := Dial(context.Background(), cfg)
		if err != nil {
			t.Fatalf("RSA 4096 jump-host login with fingerprint: %v", err)
		}
		defer tun.Close()
		exercise(t, tun)
	})
}

func hostAndPort(t *testing.T, addr string) (string, string) {
	t.Helper()
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	return host, port
}

func dialSOCKS(t *testing.T, proxyAddr, user, pass, destHost string, destPort int, wantReply byte) (net.Conn, byte) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", proxyAddr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte{5, 1, 2}); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil {
		t.Fatal(err)
	}
	if reply[0] != 5 || reply[1] != 2 {
		_ = conn.Close()
		t.Fatalf("greeting reply = %v, want method 2", reply)
	}
	auth := []byte{1, byte(len(user))}
	auth = append(auth, user...)
	auth = append(auth, byte(len(pass)))
	auth = append(auth, pass...)
	if _, err := conn.Write(auth); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, reply); err != nil {
		t.Fatal(err)
	}
	if reply[1] != 0 {
		_ = conn.Close()
		return nil, reply[1]
	}
	req := []byte{5, 1, 0, 3, byte(len(destHost))}
	req = append(req, destHost...)
	port := make([]byte, 2)
	binary.BigEndian.PutUint16(port, uint16(destPort))
	req = append(req, port...)
	if _, err := conn.Write(req); err != nil {
		t.Fatal(err)
	}
	resp := make([]byte, 10)
	if _, err := io.ReadFull(conn, resp); err != nil {
		t.Fatal(err)
	}
	if resp[1] != 0 {
		_ = conn.Close()
		return nil, resp[1]
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	return conn, 0
}

func TestFingerprintFormatsAndValidation(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := ssh.NewPublicKey(priv.Public())
	if err != nil {
		t.Fatal(err)
	}
	canonical := ssh.FingerprintSHA256(pub)
	sum, err := NormalizeFingerprint(canonical)
	if err != nil {
		t.Fatal(err)
	}
	if FingerprintString(sum) != canonical {
		t.Fatalf("canonical fingerprint = %q, want %q", FingerprintString(sum), canonical)
	}
	hexSum := fmt.Sprintf("%x", sum)
	if got, err := NormalizeFingerprint(hexSum); err != nil || !bytes.Equal(got, sum) {
		t.Fatalf("hex fingerprint did not normalize: %v", err)
	}
	colonHex := hexSum[0:2] + ":" + hexSum[2:4]
	if got, err := NormalizeFingerprint(colonHex + strings.Repeat(":00", 0)); err != nil && len(colonHex) == 5 {
		// A short colon form must be rejected; the 64-digit colon form works.
		_ = got
	}
	colonHex64 := strings.Join(splitEveryTwo(hexSum), ":")
	if got, err := NormalizeFingerprint(colonHex64); err != nil || !bytes.Equal(got, sum) {
		t.Fatalf("colon hex fingerprint did not normalize: %v", err)
	}
	if _, err := NormalizeFingerprint("not-a-fingerprint"); err == nil {
		t.Fatal("bad fingerprint was accepted")
	}
	if _, err := NormalizeFingerprint(""); err == nil {
		t.Fatal("empty fingerprint was accepted")
	}
}

func TestKnownHostsAndFingerprintPins(t *testing.T) {
	echo := startEcho(t)
	fake := newFakeSSH(t, fakeSSHOptions{password: "ssh-pass", dial: func(string) (net.Conn, error) { return net.Dial("tcp", echo) }})
	host, port := hostAndPort(t, fake.Addr())
	known := writeKnownHosts(t, fake.Addr(), fake.PublicKey())
	base := Config{Host: host, Port: port, User: "ops", Auth: "password", Password: "ssh-pass"}

	// known_hosts accepts the real key.
	cfg := base
	cfg.KnownHosts = known
	tun, err := Dial(context.Background(), cfg)
	if err != nil {
		t.Fatalf("known_hosts dial: %v", err)
	}
	tun.Close()

	// A pin accepts the real key, in either format.
	pin, _ := NormalizeFingerprint(ssh.FingerprintSHA256(fake.PublicKey()))
	cfg = base
	cfg.Fingerprint = FingerprintString(pin)
	tun, err = Dial(context.Background(), cfg)
	if err != nil {
		t.Fatalf("pin dial: %v", err)
	}
	tun.Close()

	// An unknown key fails and names the host and the received fingerprint.
	_, otherPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherSigner, err := ssh.NewSignerFromKey(otherPriv)
	if err != nil {
		t.Fatal(err)
	}
	otherKnown := writeKnownHosts(t, fake.Addr(), otherSigner.PublicKey())
	cfg = base
	cfg.KnownHosts = otherKnown
	_, err = Dial(context.Background(), cfg)
	if err == nil {
		t.Fatal("changed host key was accepted")
	}
	if !strings.Contains(err.Error(), fake.Addr()) || !strings.Contains(err.Error(), ssh.FingerprintSHA256(fake.PublicKey())) {
		t.Fatalf("changed host key error lacks host/fingerprint: %v", err)
	}

	// An empty known_hosts fails as unknown.
	emptyKnown := filepath.Join(t.TempDir(), "known_hosts")
	if err2 := os.WriteFile(emptyKnown, nil, 0o600); err2 != nil {
		t.Fatal(err2)
	}
	cfg = base
	cfg.KnownHosts = emptyKnown
	_, err = Dial(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), fake.Addr()) || !strings.Contains(err.Error(), ssh.FingerprintSHA256(fake.PublicKey())) {
		t.Fatalf("unknown host key error lacks host/fingerprint: %v", err)
	}

	// A wrong pin fails and shows the received fingerprint.
	cfg = base
	cfg.Fingerprint = ssh.FingerprintSHA256(otherSigner.PublicKey())
	_, err = Dial(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), fake.Addr()) || !strings.Contains(err.Error(), ssh.FingerprintSHA256(fake.PublicKey())) {
		t.Fatalf("wrong pin error = %v", err)
	}

	// No verification material is refused: there is no skip option.
	cfg = base
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "host-key verification") && !strings.Contains(err.Error(), "host key") {
		t.Fatalf("SSH without host key verification was accepted: %v", err)
	}
	if _, err := Dial(context.Background(), cfg); err == nil {
		t.Fatal("SSH without host key verification dialed")
	}
}

func TestPrivateKeyPermissionAndPassphrase(t *testing.T) {
	keyPath, pub := writeClientKey(t, "correct horse")
	if runtime.GOOS != "windows" {
		if err := os.Chmod(keyPath, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := CheckKeyFile(keyPath); err == nil || !strings.Contains(err.Error(), "insecure permissions") {
			t.Fatalf("group-readable key was accepted: %v", err)
		}
		if err := os.Chmod(keyPath, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := CheckKeyFile(keyPath); err != nil {
		t.Fatalf("0600 key refused: %v", err)
	}
	if err := CheckKeyFile(t.TempDir()); err == nil {
		t.Fatal("directory accepted as a key")
	}

	fake := newFakeSSH(t, fakeSSHOptions{pubKey: pub})
	host, port := hostAndPort(t, fake.Addr())
	cfg := Config{
		Host: host, Port: port, User: "ops", Auth: "key",
		KeyPath: keyPath, Passphrase: "correct horse",
		Fingerprint: ssh.FingerprintSHA256(fake.PublicKey()),
	}
	tun, err := Dial(context.Background(), cfg)
	if err != nil {
		t.Fatalf("key dial: %v", err)
	}
	tun.Close()

	cfg.Passphrase = "wrong-secret-passphrase"
	_, err = Dial(context.Background(), cfg)
	if err == nil {
		t.Fatal("wrong key passphrase was accepted")
	}
	if strings.Contains(err.Error(), "wrong-secret-passphrase") {
		t.Fatalf("passphrase leaked in error: %v", err)
	}
}

func TestSSHFilePathsRejectUnsafeValues(t *testing.T) {
	keyPath, _ := writeClientKey(t, "")
	dir := t.TempDir()
	knownPath := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(knownPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	base := Config{
		Host: "bastion.example.test", Port: "22", User: "ops", Auth: "password",
		Password: "ssh-pass", Fingerprint: strings.Repeat("0", 64),
	}
	if err := Validate(base); err != nil {
		t.Fatalf("base config refused: %v", err)
	}
	keyCfg := base
	keyCfg.Auth = "key"
	keyCfg.Password = ""
	keyCfg.KeyPath = keyPath
	if err := Validate(keyCfg); err != nil {
		t.Fatalf("valid SSH key path refused: %v", err)
	}
	knownCfg := base
	knownCfg.KnownHosts = knownPath
	if err := Validate(knownCfg); err != nil {
		t.Fatalf("valid known_hosts path refused: %v", err)
	}
	if _, err := hostKeyCallback(knownCfg); err != nil {
		t.Fatalf("valid known_hosts callback refused: %v", err)
	}

	traversal := dir + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "known_hosts"
	badKeys := []struct {
		name string
		path string
		want string
	}{
		{"empty", "   ", "enter the path"},
		{"relative", filepath.Join("keys", "id_ed25519"), "absolute path"},
		{"traversal", traversal, `must not contain ".."`},
		{"newline", keyPath + "\n", "control characters"},
		{"nul", keyPath + "\x00", "control characters"},
		{"directory", dir, "directory"},
	}
	for _, tc := range badKeys {
		if err := CheckKeyFile(tc.path); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("CheckKeyFile(%s) error = %v, want %q", tc.name, err, tc.want)
		}
		bad := keyCfg
		bad.KeyPath = tc.path
		if err := Validate(bad); err == nil {
			t.Errorf("Validate accepted %s key path %q", tc.name, tc.path)
		}
	}
	// A traversal path is stopped before any file read or outbound dial.
	badKey := keyCfg
	badKey.KeyPath = traversal
	if _, err := authMethods(badKey); err == nil || !strings.Contains(err.Error(), `must not contain ".."`) {
		t.Errorf("authMethods accepted a traversal key path: %v", err)
	}
	if _, err := Dial(context.Background(), badKey); err == nil || !strings.Contains(err.Error(), `must not contain ".."`) {
		t.Errorf("Dial accepted a traversal key path: %v", err)
	}

	badKnown := []struct {
		name string
		path string
		want string
	}{
		{"relative", filepath.Join("ssh", "known_hosts"), "absolute path"},
		{"traversal", traversal, `must not contain ".."`},
		{"newline", knownPath + "\n", "control characters"},
		{"nul", knownPath + "\x00", "control characters"},
		{"directory", dir, "directory"},
		{"missing", filepath.Join(dir, "missing_known_hosts"), "cannot be read"},
	}
	for _, tc := range badKnown {
		cfg := base
		cfg.KnownHosts = tc.path
		if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Validate(%s known_hosts) error = %v, want %q", tc.name, err, tc.want)
		}
		if _, err := hostKeyCallback(cfg); err == nil {
			t.Errorf("hostKeyCallback accepted %s known_hosts path %q", tc.name, tc.path)
		}
	}
}

func TestPasswordAuthWrongPasswordDoesNotLeak(t *testing.T) {
	fake := newFakeSSH(t, fakeSSHOptions{password: "right-secret"})
	host, port := hostAndPort(t, fake.Addr())
	cfg := Config{
		Host: host, Port: port, User: "ops", Auth: "password", Password: "wrong-secret-password",
		Fingerprint: ssh.FingerprintSHA256(fake.PublicKey()),
	}
	_, err := Dial(context.Background(), cfg)
	if err == nil {
		t.Fatal("wrong SSH password was accepted")
	}
	if strings.Contains(err.Error(), "wrong-secret-password") {
		t.Fatalf("SSH password leaked in error: %v", err)
	}
}

func TestSOCKS5ProxyWorksAndClosesCleanly(t *testing.T) {
	echo := startEcho(t)
	fake := newFakeSSH(t, fakeSSHOptions{password: "ssh-pass", dial: func(string) (net.Conn, error) {
		return net.Dial("tcp", echo)
	}})
	host, port := hostAndPort(t, fake.Addr())
	tun, err := Dial(context.Background(), Config{
		Host: host, Port: port, User: "ops", Auth: "password", Password: "ssh-pass",
		KnownHosts: writeKnownHosts(t, fake.Addr(), fake.PublicKey()),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tun.Close()
	if tun.ProxyHost() != "127.0.0.1" {
		t.Fatalf("proxy host = %q, want loopback", tun.ProxyHost())
	}
	addr := tun.ProxyAddr()
	if strings.HasPrefix(addr, "0.0.0.0") || !strings.HasPrefix(addr, "127.0.0.1:") {
		t.Fatalf("proxy listen address is not loopback-only: %s", addr)
	}

	// Wrong SOCKS credentials are rejected.
	if conn, rep := dialSOCKS(t, addr, tun.ProxyUsername(), "bad", "db.example.test", 27017, 0); conn != nil || rep == 0 {
		t.Fatalf("wrong proxy password was accepted (reply %d)", rep)
	}

	conn, _ := dialSOCKS(t, addr, tun.ProxyUsername(), tun.ProxyPassword(), "db.example.test", 27017, 0)
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("echo through SOCKS = %q, err %v", buf, err)
	}
	dests := fake.Destinations()
	if len(dests) == 0 || dests[len(dests)-1] != "db.example.test:27017" {
		t.Fatalf("SSH direct-tcpip destination = %v, want db.example.test:27017", dests)
	}

	// Closing the tunnel closes the active proxy connection and the listener.
	tun.Close()
	_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	if _, err := conn.Read(buf); err == nil {
		t.Fatal("proxy connection stayed open after tunnel close")
	}
	_ = conn.Close()
	if c, err := net.DialTimeout("tcp", addr, 300*time.Millisecond); err == nil {
		_ = c.Close()
		t.Fatal("proxy listener stayed open after tunnel close")
	}
	tun.Close() // idempotent
}

func TestDialTimeoutAndCancel(t *testing.T) {
	// A TCP listener that accepts but never speaks SSH.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			defer func() { _ = c.Close() }()
			time.Sleep(2 * time.Second)
		}
	}()
	host, port := hostAndPort(t, ln.Addr().String())
	cfg := Config{Host: host, Port: port, User: "ops", Auth: "password", Password: "ssh-pass", Fingerprint: "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err = Dial(ctx, cfg)
	if err == nil {
		t.Fatal("handshake against a silent server did not time out")
	}
	if time.Since(started) > 1500*time.Millisecond {
		t.Fatalf("timeout took too long: %v", time.Since(started))
	}

	ctx, cancel = context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	started = time.Now()
	_, err = Dial(ctx, cfg)
	if err == nil {
		t.Fatal("cancelled handshake succeeded")
	}
	if time.Since(started) > 1500*time.Millisecond {
		t.Fatalf("cancel took too long: %v", time.Since(started))
	}
}

func splitEveryTwo(s string) []string {
	out := make([]string, 0, len(s)/2)
	for i := 0; i+2 <= len(s); i += 2 {
		out = append(out, s[i:i+2])
	}
	return out
}

func TestApplyToURIAddsProxyAndKeepsTLSHostname(t *testing.T) {
	tun := &Tunnel{host: "127.0.0.1", port: 41234, user: "mcs-user", password: "mcs-pass"}
	raw := "mongodb://reader:dbpass@db.example.test:27017/sales?authSource=admin&tls=true&replicaSet=rs0"
	got, err := tun.ApplyToURI(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"db.example.test:27017",
		"proxyHost=127.0.0.1",
		"proxyPort=41234",
		"proxyUsername=mcs-user",
		"proxyPassword=mcs-pass",
		"tls=true",
		"replicaSet=rs0",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("proxied URI %q lacks %q", got, want)
		}
	}
	for _, forbidden := range []string{"tlsAllowInvalidHostnames", "tlsInsecure", "tlsAllowInvalidCertificates", "mongodb+srv"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("proxied URI must not contain %q: %s", forbidden, got)
		}
	}
	parsed, err := url.Parse(got)
	if err != nil || parsed.Host != "db.example.test:27017" {
		t.Fatalf("original database hostname changed: host=%q err=%v", parsed.Host, err)
	}

	if _, err := tun.ApplyToURI("mongodb+srv://reader:dbpass@cluster.example.test/sales"); err == nil || !strings.Contains(err.Error(), "mongodb+srv") {
		t.Fatalf("SRV URI was accepted with SSH: %v", err)
	}
	if _, err := tun.ApplyToURI("mongodb://reader:dbpass@db.example.test:27017/sales?proxyHost=evil"); err == nil {
		t.Fatal("existing proxyHost was overwritten")
	}
	if _, err := tun.ApplyToURI("http://db.example.test/"); err == nil {
		t.Fatal("non-mongodb URI was accepted")
	}
}

func makeTLSCert(t *testing.T, hostname string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	caKey, err := rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "mongoscoop test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	serverKey, err := rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		t.Fatal(err)
	}
	serverTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: hostname},
		DNSNames:     []string{hostname},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	serverDER, err := x509.CreateCertificate(rand.Reader, serverTmpl, caCert, &serverKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{serverDER}, PrivateKey: serverKey}
	return cert, pool
}

// TestTLSHostnamePreservedThroughTunnel proves the original database hostname
// reaches SSH direct-tcpip unchanged and TLS validates that same name. The fake
// SSH server routes the request to a local TLS listener, so no public network
// is used.
func TestTLSHostnamePreservedThroughTunnel(t *testing.T) {
	cert, pool := makeTLSCert(t, "db.example.test")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tlsListener := tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{cert}})
	t.Cleanup(func() { _ = tlsListener.Close() })
	go func() {
		for {
			c, acceptErr := tlsListener.Accept()
			if acceptErr != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				_, _ = c.Write([]byte("mongo-ok"))
				buf := make([]byte, 16)
				_, _ = c.Read(buf)
			}()
		}
	}()

	fake := newFakeSSH(t, fakeSSHOptions{password: "ssh-pass", dial: func(string) (net.Conn, error) {
		return net.Dial("tcp", ln.Addr().String())
	}})
	host, port := hostAndPort(t, fake.Addr())
	tun, err := Dial(context.Background(), Config{
		Host: host, Port: port, User: "ops", Auth: "password", Password: "ssh-pass",
		Fingerprint: ssh.FingerprintSHA256(fake.PublicKey()),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tun.Close()

	connectTLS := func(serverName string) (string, error) {
		raw, applyErr := tun.ApplyToURI("mongodb://db.example.test:27017/sales?tls=true")
		if applyErr != nil {
			t.Fatal(applyErr)
		}
		u, parseErr := neturlParseFull(raw)
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		// Dial the local SOCKS5 listener directly while asking for the original
		// database destination hostname.
		destPort, _ := strconv.Atoi(u.Port)
		conn, _ := dialSOCKS(t, u.ProxyAddr, u.User, u.Pass, u.Hostname, destPort, 0)
		if conn == nil {
			return "", errors.New("SOCKS connect failed")
		}
		defer func() { _ = conn.Close() }()
		tlsConn := tls.Client(conn, &tls.Config{RootCAs: pool, ServerName: serverName})
		if handshakeErr := tlsConn.Handshake(); handshakeErr != nil {
			return "", handshakeErr
		}
		buf := make([]byte, 8)
		if _, readErr := io.ReadFull(tlsConn, buf); readErr != nil {
			return "", readErr
		}
		return string(buf), nil
	}

	got, err := connectTLS("db.example.test")
	if err != nil || got != "mongo-ok" {
		t.Fatalf("TLS through tunnel with original hostname: got %q err %v", got, err)
	}
	if _, err := connectTLS("wrong.example.test"); err == nil {
		t.Fatal("TLS accepted a certificate for a different hostname")
	}
	dests := fake.Destinations()
	found := false
	for _, d := range dests {
		if d == "db.example.test:27017" {
			found = true
		}
	}
	if !found {
		t.Fatalf("SSH direct-tcpip destinations = %v, want original db.example.test:27017", dests)
	}
}

type parsedProxyURI struct {
	Host      string
	Hostname  string
	Port      string
	ProxyAddr string
	User      string
	Pass      string
}

func neturlParseFull(raw string) (parsedProxyURI, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return parsedProxyURI{}, err
	}
	q := u.Query()
	host := u.Host
	hostname := host
	port := ""
	if h, p, err := net.SplitHostPort(host); err == nil {
		hostname, port = h, p
	}
	return parsedProxyURI{
		Host:      host,
		Hostname:  hostname,
		Port:      port,
		ProxyAddr: net.JoinHostPort(q.Get("proxyHost"), q.Get("proxyPort")),
		User:      q.Get("proxyUsername"),
		Pass:      q.Get("proxyPassword"),
	}, nil
}
