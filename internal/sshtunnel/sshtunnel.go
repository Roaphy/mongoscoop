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

// Package sshtunnel opens an in-process, loopback-only SOCKS5 proxy backed by
// one SSH connection. mongosh (through the Node driver) sends the database
// hostname unchanged to the proxy, so MongoDB TLS SNI and certificate hostname
// checks keep using the original database host name.
package sshtunnel

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

const (
	// DefaultPort is the SSH port when none is entered.
	DefaultPort = "22"

	handshakeTimeout = 15 * time.Second
	socksTimeout     = 15 * time.Second
	closeWait        = 3 * time.Second
)

// Config is one jump host. It holds secrets in memory only; callers seal them
// in the saved config and never put them in state, logs or process arguments.
type Config struct {
	Host        string
	Port        string
	User        string
	Auth        string // "password" or "key"
	Password    string
	KeyPath     string
	Passphrase  string
	KnownHosts  string
	Fingerprint string
}

// Tunnel is a live SSH connection plus its loopback-only SOCKS5 listener.
type Tunnel struct {
	client   *ssh.Client
	listener net.Listener
	host     string
	port     int
	user     string
	password string

	ctx       context.Context
	cancel    context.CancelFunc
	closeOnce sync.Once
	done      chan struct{}

	mu    sync.Mutex
	conns map[net.Conn]struct{}
	wg    sync.WaitGroup
}

// NormalizeFingerprint accepts SHA256:<base64> (the ssh-keygen format) or 64
// hex digits with optional colons, and returns the SHA-256 digest bytes.
func NormalizeFingerprint(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("SSH fingerprint: enter a SHA-256 fingerprint")
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "sha256:") {
		text := strings.TrimSpace(raw[len("sha256:"):])
		text = strings.TrimRight(text, "=")
		sum, err := base64.RawStdEncoding.DecodeString(text)
		if err != nil || len(sum) != sha256.Size {
			return nil, errors.New("SSH fingerprint: use SHA256:<base64> or 64 hex characters")
		}
		return sum, nil
	}
	clean := strings.NewReplacer(":", "", " ", "").Replace(lower)
	if len(clean) != sha256.Size*2 {
		return nil, errors.New("SSH fingerprint: use SHA256:<base64> or 64 hex characters")
	}
	sum, err := hex.DecodeString(clean)
	if err != nil {
		return nil, errors.New("SSH fingerprint: use SHA256:<base64> or 64 hex characters")
	}
	return sum, nil
}

// FingerprintString returns the canonical SHA256:<base64> fingerprint.
func FingerprintString(sum []byte) string {
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum)
}

// checkedSSHFilePath validates an administrator-configured SSH key or
// known_hosts path. It must be an absolute path with no traversal components
// or control characters. The path comes from settings, never from a browser
// request that a standard user can reach, but the checks keep a bad setting
// from reading a directory or another file type.
func checkedSSHFilePath(raw, label string) (string, error) {
	if strings.ContainsRune(raw, 0) || strings.ContainsAny(raw, "\r\n") {
		return "", fmt.Errorf("%s: remove control characters from the file path", label)
	}
	path := strings.TrimSpace(raw)
	if path == "" {
		return "", nil
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%s %s must be an absolute path", label, path)
	}
	if strings.Contains(path, "..") {
		return "", fmt.Errorf(`%s %s must not contain ".." in the file path`, label, path)
	}
	return filepath.Clean(path), nil
}

// CheckKeyFile checks that path is a regular file and, on systems with Unix
// permissions, that no other account can read it.
func CheckKeyFile(raw string) error {
	path, err := checkedSSHFilePath(raw, "SSH private key")
	if err != nil {
		return err
	}
	if path == "" {
		return errors.New("SSH private key: enter the path to the key file")
	}
	// Repeat the traversal guard at the file call so this path flow is closed
	// at the sink as well as at the settings boundary.
	if strings.Contains(path, "..") {
		return errors.New("SSH private key path is not valid")
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("SSH private key %s cannot be read: %w", path, err)
	}
	if info.IsDir() {
		return fmt.Errorf("SSH private key %s is a directory, not a key file", path)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("SSH private key %s has insecure permissions %04o; remove group and other access (chmod 600 %s)", path, info.Mode().Perm(), path)
	}
	return nil
}

// Validate checks the jump host settings before a connection is tried or saved.
func Validate(cfg Config) error {
	host := strings.TrimSpace(cfg.Host)
	if host == "" {
		return errors.New("SSH host: enter the jump host name or IP address")
	}
	if strings.ContainsAny(host, " \t\r\n/?#@\\") {
		return fmt.Errorf("SSH host: %q is not a server name or IP address", host)
	}
	port := strings.TrimSpace(cfg.Port)
	if port == "" {
		port = DefaultPort
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("SSH port: %q is not a number between 1 and 65535", port)
	}
	if strings.TrimSpace(cfg.User) == "" {
		return errors.New("SSH user: enter the login name on the jump host")
	}
	if strings.ContainsAny(cfg.User, "\r\n") {
		return errors.New("SSH user: remove line breaks from the user name")
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Auth)) {
	case "password", "pass":
		if cfg.Password == "" {
			return errors.New("SSH password: enter the password for the jump host")
		}
	case "key", "":
		if strings.TrimSpace(cfg.KeyPath) == "" {
			return errors.New("SSH private key: enter the path to the key file")
		}
		if err := CheckKeyFile(cfg.KeyPath); err != nil {
			return err
		}
	default:
		return errors.New(`SSH authentication: pick "password" or "key"`)
	}
	if strings.TrimSpace(cfg.KnownHosts) == "" && strings.TrimSpace(cfg.Fingerprint) == "" {
		return errors.New("SSH host key: set a known_hosts file or a pinned SHA-256 fingerprint; skipping host-key verification is not supported")
	}
	if strings.TrimSpace(cfg.KnownHosts) != "" {
		path, err := checkedSSHFilePath(cfg.KnownHosts, "SSH known_hosts file")
		if err != nil {
			return err
		}
		if strings.Contains(path, "..") {
			return errors.New("SSH known_hosts file path is not valid")
		}
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("SSH known_hosts file %s cannot be read: %w", path, err)
		}
		if info.IsDir() {
			return fmt.Errorf("SSH known_hosts %s is a directory, not a file", path)
		}
	}
	if strings.TrimSpace(cfg.Fingerprint) != "" {
		if _, err := NormalizeFingerprint(cfg.Fingerprint); err != nil {
			return err
		}
	}
	return nil
}

// hostKeyCallback builds the mandatory host-key check. It never returns
// ssh.InsecureIgnoreHostKey; there is no option to skip verification.
func hostKeyCallback(cfg Config) (ssh.HostKeyCallback, error) {
	knownPath, err := checkedSSHFilePath(cfg.KnownHosts, "SSH known_hosts file")
	if err != nil {
		return nil, err
	}
	pinText := strings.TrimSpace(cfg.Fingerprint)
	if knownPath == "" && pinText == "" {
		return nil, errors.New("SSH host key: set a known_hosts file or a pinned SHA-256 fingerprint; skipping host-key verification is not supported")
	}
	var known ssh.HostKeyCallback
	if knownPath != "" {
		if strings.Contains(knownPath, "..") {
			return nil, errors.New("SSH known_hosts file path is not valid")
		}
		cb, err := knownhosts.New(knownPath)
		if err != nil {
			return nil, fmt.Errorf("SSH known_hosts file %s cannot be used: %w", knownPath, err)
		}
		known = cb
	}
	var pin []byte
	if pinText != "" {
		sum, err := NormalizeFingerprint(pinText)
		if err != nil {
			return nil, err
		}
		pin = sum
	}
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		fp := ssh.FingerprintSHA256(key)
		if known != nil {
			if err := known(hostname, remote, key); err != nil {
				reason := "host key is not trusted"
				var keyErr *knownhosts.KeyError
				if errors.As(err, &keyErr) {
					if len(keyErr.Want) == 0 {
						reason = "host key is not in known_hosts"
					} else {
						reason = "host key does not match known_hosts"
					}
				}
				return fmt.Errorf("SSH host key check failed for %s: %s (received %s). Verify the host key and update %s", hostname, reason, fp, knownPath)
			}
		}
		if pin != nil {
			got := sha256.Sum256(key.Marshal())
			if subtle.ConstantTimeCompare(got[:], pin) != 1 {
				return fmt.Errorf("SSH host key check failed for %s: the key does not match the pinned fingerprint (received %s)", hostname, fp)
			}
		}
		return nil
	}, nil
}

// Dial opens the SSH connection, verifies the host key and starts a loopback
// SOCKS5 listener. The returned Tunnel must be closed by the caller.
func Dial(ctx context.Context, cfg Config) (*Tunnel, error) {
	if err := Validate(cfg); err != nil {
		return nil, err
	}
	callback, err := hostKeyCallback(cfg)
	if err != nil {
		return nil, err
	}
	auth, err := authMethods(cfg)
	if err != nil {
		return nil, err
	}
	host := strings.Trim(strings.TrimSpace(cfg.Host), "[]")
	port := strings.TrimSpace(cfg.Port)
	if port == "" {
		port = DefaultPort
	}
	addr := net.JoinHostPort(host, port)
	sshCfg := &ssh.ClientConfig{
		User:            strings.TrimSpace(cfg.User),
		Auth:            auth,
		HostKeyCallback: callback,
		Timeout:         handshakeTimeout,
	}

	netConn, err := (&net.Dialer{Timeout: handshakeTimeout, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("SSH connection to %s failed: %w", addr, err)
	}
	deadline := time.Now().Add(handshakeTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = netConn.SetDeadline(deadline)
	stopCancel := context.AfterFunc(ctx, func() { _ = netConn.Close() })
	sshConn, chans, reqs, err := ssh.NewClientConn(netConn, addr, sshCfg)
	stopCancel()
	if err != nil {
		_ = netConn.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("SSH connection to %s stopped: %w", addr, ctxErr)
		}
		return nil, fmt.Errorf("SSH connection to %s failed: %w", addr, err)
	}
	_ = netConn.SetDeadline(time.Time{})
	client := ssh.NewClient(sshConn, chans, reqs)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("cannot open the local SSH proxy listener: %w", err)
	}
	user, pass, err := proxyCredentials()
	if err != nil {
		_ = listener.Close()
		_ = client.Close()
		return nil, err
	}
	tcpAddr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		_ = listener.Close()
		_ = client.Close()
		return nil, errors.New("the SSH proxy listener has no TCP address")
	}
	tCtx, cancel := context.WithCancel(ctx)
	t := &Tunnel{
		client:   client,
		listener: listener,
		host:     "127.0.0.1",
		port:     tcpAddr.Port,
		user:     user,
		password: pass,
		ctx:      tCtx,
		cancel:   cancel,
		done:     make(chan struct{}),
		conns:    map[net.Conn]struct{}{},
	}
	go t.acceptLoop()
	go func() {
		select {
		case <-tCtx.Done():
			t.Close()
		case <-t.done:
		}
	}()
	return t, nil
}

func authMethods(cfg Config) ([]ssh.AuthMethod, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Auth)) {
	case "password", "pass":
		return []ssh.AuthMethod{ssh.Password(cfg.Password)}, nil
	case "key", "":
		if err := CheckKeyFile(cfg.KeyPath); err != nil {
			return nil, err
		}
		keyPath, err := checkedSSHFilePath(cfg.KeyPath, "SSH private key")
		if err != nil {
			return nil, err
		}
		if keyPath == "" {
			return nil, errors.New("SSH private key: enter the path to the key file")
		}
		if strings.Contains(keyPath, "..") {
			return nil, errors.New("SSH private key path is not valid")
		}
		data, err := os.ReadFile(keyPath)
		if err != nil {
			return nil, fmt.Errorf("SSH private key %s cannot be read: %w", keyPath, err)
		}
		var signer ssh.Signer
		if cfg.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(data, []byte(cfg.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey(data)
		}
		if err != nil {
			var missing *ssh.PassphraseMissingError
			if errors.As(err, &missing) {
				return nil, fmt.Errorf("SSH private key %s is encrypted; enter its passphrase", keyPath)
			}
			return nil, fmt.Errorf("SSH private key %s cannot be used: %w", keyPath, err)
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
	default:
		return nil, errors.New(`SSH authentication: pick "password" or "key"`)
	}
}

func proxyCredentials() (string, string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("cannot make the local proxy credentials: %w", err)
	}
	return "mcs-" + hex.EncodeToString(raw[:8]), hex.EncodeToString(raw[8:]), nil
}

// ProxyHost is the loopback address of the SOCKS5 listener.
func (t *Tunnel) ProxyHost() string { return t.host }

// ProxyPort is the local SOCKS5 port.
func (t *Tunnel) ProxyPort() int { return t.port }

// ProxyUsername and ProxyPassword are the per-tunnel SOCKS5 credentials sent
// to mongosh. They are random, ephemeral and never written to the config.
func (t *Tunnel) ProxyUsername() string { return t.user }
func (t *Tunnel) ProxyPassword() string { return t.password }

// ProxyAddr is the local host:port of the SOCKS5 listener.
func (t *Tunnel) ProxyAddr() string {
	return net.JoinHostPort(t.host, strconv.Itoa(t.port))
}

// ApplyToURI adds the loopback SOCKS5 proxy options to a mongodb:// URI. It
// keeps the original hostname in the URI (and rejects mongodb+srv://, which
// would need a direct SRV/DNS lookup), and it never adds TLS downgrade options.
func (t *Tunnel) ApplyToURI(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("connection string: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "mongodb+srv" {
		return "", errors.New("SSH jump host: mongodb+srv:// is not supported with SSH; use mongodb:// with the database host and port")
	}
	if scheme != "mongodb" {
		return "", errors.New("SSH jump host: use a mongodb:// connection string")
	}
	if u.Host == "" {
		return "", errors.New("SSH jump host: the connection string has no database host")
	}
	q := u.Query()
	for _, key := range []string{"proxyHost", "proxyPort", "proxyUsername", "proxyPassword"} {
		if q.Get(key) != "" {
			return "", errors.New("SSH jump host: remove proxyHost, proxyPort, proxyUsername and proxyPassword from the connection options")
		}
	}
	q.Set("proxyHost", t.host)
	q.Set("proxyPort", strconv.Itoa(t.port))
	q.Set("proxyUsername", t.user)
	q.Set("proxyPassword", t.password)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// Close closes the listener, the SSH connection and every proxy connection.
// It is safe to call more than once.
func (t *Tunnel) Close() {
	if t == nil {
		return
	}
	t.closeOnce.Do(func() {
		close(t.done)
		if t.cancel != nil {
			t.cancel()
		}
		if t.listener != nil {
			_ = t.listener.Close()
		}
		if t.client != nil {
			_ = t.client.Close()
		}
		t.mu.Lock()
		conns := make([]net.Conn, 0, len(t.conns))
		for c := range t.conns {
			conns = append(conns, c)
		}
		t.mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
		finished := make(chan struct{})
		go func() {
			t.wg.Wait()
			close(finished)
		}()
		select {
		case <-finished:
		case <-time.After(closeWait):
		}
	})
}

func (t *Tunnel) track(c net.Conn) {
	t.mu.Lock()
	t.conns[c] = struct{}{}
	t.mu.Unlock()
}

func (t *Tunnel) forget(c net.Conn) {
	t.mu.Lock()
	delete(t.conns, c)
	t.mu.Unlock()
}

func (t *Tunnel) acceptLoop() {
	for {
		conn, err := t.listener.Accept()
		if err != nil {
			select {
			case <-t.done:
				return
			default:
				continue
			}
		}
		t.track(conn)
		t.wg.Add(1)
		go func() {
			defer t.wg.Done()
			defer t.forget(conn)
			defer func() { _ = conn.Close() }()
			t.serveSOCKS(conn)
		}()
	}
}

func (t *Tunnel) serveSOCKS(local net.Conn) {
	deadline := time.Now().Add(socksTimeout)
	if d, ok := t.ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = local.SetDeadline(deadline)

	// Greeting: version 5, methods offered.
	head := make([]byte, 2)
	if _, err := io.ReadFull(local, head); err != nil || head[0] != 5 {
		return
	}
	methods := make([]byte, int(head[1]))
	if _, err := io.ReadFull(local, methods); err != nil {
		return
	}
	offered := false
	for _, m := range methods {
		if m == 0x02 { // username/password
			offered = true
		}
	}
	if !offered {
		_, _ = local.Write([]byte{5, 0xff})
		return
	}
	if _, err := local.Write([]byte{5, 0x02}); err != nil {
		return
	}

	// RFC 1929 username/password sub-negotiation.
	ver := make([]byte, 2)
	if _, err := io.ReadFull(local, ver); err != nil || ver[0] != 1 {
		return
	}
	user := make([]byte, int(ver[1]))
	if _, err := io.ReadFull(local, user); err != nil {
		return
	}
	plen := make([]byte, 1)
	if _, err := io.ReadFull(local, plen); err != nil {
		return
	}
	pass := make([]byte, int(plen[0]))
	if _, err := io.ReadFull(local, pass); err != nil {
		return
	}
	userOK := subtle.ConstantTimeCompare(user, []byte(t.user)) == 1
	passOK := subtle.ConstantTimeCompare(pass, []byte(t.password)) == 1
	if !userOK || !passOK {
		_, _ = local.Write([]byte{1, 1})
		return
	}
	if _, err := local.Write([]byte{1, 0}); err != nil {
		return
	}

	// CONNECT request.
	req := make([]byte, 4)
	if _, err := io.ReadFull(local, req); err != nil || req[0] != 5 {
		return
	}
	if req[1] != 0x01 { // CONNECT only
		_, _ = local.Write([]byte{5, 0x07, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	destHost, err := readAddress(local, req[3])
	if err != nil {
		_, _ = local.Write([]byte{5, 0x08, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	portBytes := make([]byte, 2)
	if _, err2 := io.ReadFull(local, portBytes); err2 != nil {
		return
	}
	dest := net.JoinHostPort(destHost, strconv.Itoa(int(binary.BigEndian.Uint16(portBytes))))

	remote, err := t.client.Dial("tcp", dest)
	if err != nil {
		_, _ = local.Write([]byte{5, 0x05, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	if _, err := local.Write([]byte{5, 0x00, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		_ = remote.Close()
		return
	}
	_ = local.SetDeadline(time.Time{})
	pipe(local, remote)
}

func readAddress(r io.Reader, atyp byte) (string, error) {
	switch atyp {
	case 0x01:
		buf := make([]byte, 4)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", err
		}
		return net.IP(buf).String(), nil
	case 0x03:
		length := make([]byte, 1)
		if _, err := io.ReadFull(r, length); err != nil {
			return "", err
		}
		if length[0] == 0 {
			return "", errors.New("empty destination name")
		}
		buf := make([]byte, int(length[0]))
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", err
		}
		return string(buf), nil
	case 0x04:
		buf := make([]byte, 16)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", err
		}
		return net.IP(buf).String(), nil
	default:
		return "", errors.New("unsupported address type")
	}
}

func pipe(local, remote net.Conn) {
	defer func() { _ = local.Close() }()
	defer func() { _ = remote.Close() }()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(remote, local)
		closeWrite(remote)
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(local, remote)
		closeWrite(local)
	}()
	wg.Wait()
}

func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
		return
	}
	_ = c.Close()
}
