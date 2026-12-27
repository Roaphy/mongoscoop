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
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Roaphy/mongoscoop/internal/config"
	"github.com/Roaphy/mongoscoop/internal/mongosh"
)

const auditForwardQueueSize = 128

// auditForwardSettings is a plain snapshot of the forwarding configuration.
type auditForwardSettings struct {
	Enabled          bool
	SyslogAddr       string
	SyslogTLS        bool
	SyslogCAFile     string
	SyslogCertFile   string
	SyslogKeyFile    string
	WebhookURL       string
	WebhookSecret    string
	WebhookAllowHTTP bool
}

func forwardSettingsFromConfig(cfg *config.Config) auditForwardSettings {
	if cfg == nil {
		return auditForwardSettings{}
	}
	return auditForwardSettings{
		Enabled:          cfg.AuditForwardEnabled,
		SyslogAddr:       cfg.AuditSyslogAddr,
		SyslogTLS:        cfg.AuditSyslogTLS,
		SyslogCAFile:     cfg.AuditSyslogCAFile,
		SyslogCertFile:   cfg.AuditSyslogCertFile,
		SyslogKeyFile:    cfg.AuditSyslogKeyFile,
		WebhookURL:       cfg.AuditWebhookURL,
		WebhookSecret:    cfg.AuditWebhookSecret,
		WebhookAllowHTTP: cfg.AuditWebhookAllowHTTP,
	}
}

// auditForwardEvent is the stable JSON shape sent to syslog and webhooks. It
// never includes passwords, connection strings, API tokens or row data.
type auditForwardEvent struct {
	Time     string         `json:"time"`
	Seq      uint64         `json:"seq"`
	Actor    string         `json:"actor"`
	Action   string         `json:"action"`
	Target   string         `json:"target,omitempty"`
	Detail   string         `json:"detail,omitempty"`
	Metadata map[string]any `json:"metadata,omitempty"`
	PrevHash string         `json:"prev_hash"`
	Hash     string         `json:"hash"`
}

var (
	forwardMongoURI = regexp.MustCompile(`(?i)mongodb(\+srv)?://[^\s"']+`)
	forwardSecretKV = regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|token|api[_-]?key|authorization)\s*[:=]\s*[^\s,;]+`)
	forwardBearer   = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]+`)
)

func redactForwardText(text string) string {
	text = mongosh.Redact(text)
	text = forwardMongoURI.ReplaceAllString(text, "mongodb://[redacted]")
	text = forwardBearer.ReplaceAllString(text, "bearer [redacted]")
	text = forwardSecretKV.ReplaceAllString(text, "$1=[redacted]")
	return text
}

func sensitiveAuditKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	switch lower {
	case "password", "passwd", "pwd", "secret", "token", "api_token", "apikey", "api_key",
		"uri", "connection_string", "connectionstring", "row_values", "rows_data", "authorization":
		return true
	}
	return strings.Contains(lower, "password") || strings.Contains(lower, "secret") ||
		strings.Contains(lower, "token") || strings.Contains(lower, "apikey")
}

func redactAuditValue(value any) any {
	switch typed := value.(type) {
	case string:
		return redactForwardText(typed)
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			if sensitiveAuditKey(key) {
				continue
			}
			out[key] = redactAuditValue(item)
		}
		return out
	case []any:
		out := make([]any, 0, len(typed))
		for _, item := range typed {
			out = append(out, redactAuditValue(item))
		}
		return out
	case []string:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			out = append(out, redactForwardText(item))
		}
		return out
	default:
		return value
	}
}

func redactAuditMetadata(metadata map[string]any) map[string]any {
	if len(metadata) == 0 {
		return nil
	}
	redacted, _ := redactAuditValue(metadata).(map[string]any)
	if len(redacted) == 0 {
		return nil
	}
	return redacted
}

func buildAuditForwardEvent(entry auditEntry) auditForwardEvent {
	return auditForwardEvent{
		Time:     entry.At.UTC().Format(time.RFC3339Nano),
		Seq:      entry.Seq,
		Actor:    entry.Username,
		Action:   entry.Action,
		Target:   redactForwardText(entry.Target),
		Detail:   redactForwardText(entry.Detail),
		Metadata: redactAuditMetadata(entry.Metadata),
		PrevHash: entry.PrevHash,
		Hash:     entry.Hash,
	}
}

// auditForwardStats is the delivery state shown on the Activity page.
type auditForwardStats struct {
	Enabled       bool   `json:"enabled"`
	QueueLength   int    `json:"queue_length"`
	QueueCapacity int    `json:"queue_capacity"`
	Delivered     uint64 `json:"delivered"`
	Failed        uint64 `json:"failed"`
	Dropped       uint64 `json:"dropped"`
	LastError     string `json:"last_error,omitempty"`
	LastAttempt   string `json:"last_attempt,omitempty"`
	LastSuccess   string `json:"last_success,omitempty"`
}

// auditForwarder sends entries through a short bounded queue without ever
// blocking sign-in, exports or admin actions. Delivery has bounded retries and
// exponential backoff.
type auditForwarder struct {
	mu          sync.Mutex
	settings    auditForwardSettings
	stats       auditForwardStats
	queue       chan auditEntry
	client      *http.Client
	baseDelay   time.Duration
	maxAttempts int
	ctx         context.Context
	cancel      context.CancelFunc
	stop        chan struct{}
	closeOnce   sync.Once
	wg          sync.WaitGroup
}

func newAuditForwarder(settings auditForwardSettings) *auditForwarder {
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	}
	f := &auditForwarder{
		settings:    settings,
		queue:       make(chan auditEntry, auditForwardQueueSize),
		baseDelay:   100 * time.Millisecond,
		maxAttempts: 3,
		client: &http.Client{
			Timeout:   5 * time.Second,
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				// Never forward a signed payload to a different address.
				return http.ErrUseLastResponse
			},
		},
	}
	f.ctx, f.cancel = context.WithCancel(context.Background())
	f.stop = make(chan struct{})
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		f.run()
	}()
	return f
}

// Close stops the delivery worker and waits for it to exit. Entries still in
// the queue are dropped. It is safe to call more than once.
func (f *auditForwarder) Close() {
	if f == nil {
		return
	}
	f.closeOnce.Do(func() {
		close(f.stop)
		f.cancel()
		f.wg.Wait()
	})
}

func (f *auditForwarder) Update(settings auditForwardSettings) {
	if f == nil {
		return
	}
	f.mu.Lock()
	f.settings = settings
	f.stats.Enabled = settings.Enabled
	f.mu.Unlock()
}

func (f *auditForwarder) Settings() auditForwardSettings {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.settings
}

func (f *auditForwarder) Stats() auditForwardStats {
	f.mu.Lock()
	defer f.mu.Unlock()
	stats := f.stats
	stats.Enabled = f.settings.Enabled
	stats.QueueLength = len(f.queue)
	stats.QueueCapacity = cap(f.queue)
	return stats
}

// enqueue is called from auditLog.add after the local entry is safely stored.
// A full queue drops the forwarded copy and records that; the local log is
// untouched and the caller never waits.
func (f *auditForwarder) enqueue(entry auditEntry) {
	if f == nil {
		return
	}
	f.mu.Lock()
	enabled := f.settings.Enabled && (f.settings.SyslogAddr != "" || f.settings.WebhookURL != "")
	if !enabled || f.ctx.Err() != nil {
		f.mu.Unlock()
		return
	}
	select {
	case <-f.stop:
		f.mu.Unlock()
	case f.queue <- entry:
		f.mu.Unlock()
	default:
		f.stats.Dropped++
		f.stats.LastError = "audit forwarding queue is full; the forwarded copy was dropped"
		f.mu.Unlock()
	}
}

func (f *auditForwarder) run() {
	for {
		select {
		case <-f.stop:
			return
		case entry := <-f.queue:
			f.mu.Lock()
			settings := f.settings
			f.mu.Unlock()
			if !settings.Enabled {
				continue
			}
			err := f.deliverWithRetry(f.ctx, settings, entry)
			f.recordDelivery(err)
			if f.ctx.Err() != nil {
				return
			}
		}
	}
}

func (f *auditForwarder) recordDelivery(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now().UTC().Format(time.RFC3339)
	f.stats.LastAttempt = now
	if err != nil {
		f.stats.Failed++
		f.stats.LastError = err.Error()
		return
	}
	f.stats.Delivered++
	f.stats.LastSuccess = now
	f.stats.LastError = ""
}

func (f *auditForwarder) deliverWithRetry(ctx context.Context, settings auditForwardSettings, entry auditEntry) error {
	payload, err := json.Marshal(buildAuditForwardEvent(entry))
	if err != nil {
		return err
	}
	problems := []string{}
	if strings.TrimSpace(settings.SyslogAddr) != "" {
		if err := f.retry(ctx, func() error { return sendAuditSyslog(ctx, settings, payload) }); err != nil {
			problems = append(problems, "syslog: "+err.Error())
		}
	}
	if strings.TrimSpace(settings.WebhookURL) != "" {
		if err := f.retry(ctx, func() error { return f.sendAuditWebhook(ctx, settings, payload) }); err != nil {
			problems = append(problems, "webhook: "+err.Error())
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

type permanentForwardError struct{ err error }

func (e permanentForwardError) Error() string { return e.err.Error() }
func (e permanentForwardError) Unwrap() error { return e.err }

func (f *auditForwarder) retry(ctx context.Context, send func() error) error {
	attempts := f.maxAttempts
	if attempts < 1 {
		attempts = 1
	}
	delay := f.baseDelay
	if delay <= 0 {
		delay = time.Millisecond
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
			delay *= 2
			if delay > 2*time.Second {
				delay = 2 * time.Second
			}
		}
		err := send()
		if err == nil {
			return nil
		}
		lastErr = err
		var permanent permanentForwardError
		if errors.As(err, &permanent) {
			return permanent.err
		}
	}
	return fmt.Errorf("after %d attempts: %w", attempts, lastErr)
}

func (f *auditForwarder) sendAuditWebhook(ctx context.Context, settings auditForwardSettings, payload []byte) error {
	if err := validateWebhookURL(settings.WebhookURL, settings.WebhookAllowHTTP); err != nil {
		return permanentForwardError{err}
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(reqCtx, http.MethodPost, settings.WebhookURL, bytes.NewReader(payload))
	if err != nil {
		return permanentForwardError{err}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "mongoscoop-audit/1")
	if settings.WebhookSecret != "" {
		mac := hmac.New(sha256.New, []byte(settings.WebhookSecret))
		mac.Write(payload)
		request.Header.Set("X-Mongoscoop-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	client := f.client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4<<10))
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return nil
	}
	err = fmt.Errorf("webhook returned HTTP %d", response.StatusCode)
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
		return err
	}
	return permanentForwardError{err}
}

// checkedSyslogFile validates an administrator-configured certificate path. It
// must be an absolute path to a regular file, with no traversal components or
// control characters. The path comes from settings, never from a browser
// request that a standard user can reach, but the checks keep a bad setting
// from reading a directory or another file type.
func checkedSyslogFile(raw string) (string, error) {
	if strings.ContainsRune(raw, 0) || strings.ContainsAny(raw, "\r\n") {
		return "", errors.New("the syslog file path has control characters")
	}
	path := strings.TrimSpace(raw)
	if path == "" {
		return "", nil
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("the syslog file %s must be an absolute path", path)
	}
	if strings.Contains(path, "..") {
		return "", fmt.Errorf("the syslog file %s must not contain a parent path segment", path)
	}
	return filepath.Clean(path), nil
}

func syslogTLSConfig(settings auditForwardSettings, host string) (*tls.Config, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}
	caFile, err := checkedSyslogFile(settings.SyslogCAFile)
	if err != nil {
		return nil, err
	}
	if caFile != "" {
		if strings.Contains(caFile, "..") {
			return nil, errors.New("the syslog CA file path is not valid")
		}
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("cannot read syslog CA file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("the syslog CA file has no PEM certificate")
		}
		cfg.RootCAs = pool
	}
	if settings.SyslogCertFile != "" || settings.SyslogKeyFile != "" {
		certFile, err := checkedSyslogFile(settings.SyslogCertFile)
		if err != nil {
			return nil, err
		}
		keyFile, err := checkedSyslogFile(settings.SyslogKeyFile)
		if err != nil {
			return nil, err
		}
		cert, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return nil, fmt.Errorf("cannot load the syslog client certificate: %w", err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return cfg, nil
}

func sendAuditSyslog(ctx context.Context, settings auditForwardSettings, payload []byte) error {
	if err := validateSyslogAddr(settings.SyslogAddr); err != nil {
		return permanentForwardError{err}
	}
	if err := validateSyslogFiles(settings); err != nil {
		return permanentForwardError{err}
	}
	address := strings.TrimSpace(settings.SyslogAddr)
	useUDP := strings.HasPrefix(address, "udp://")
	address = strings.TrimPrefix(address, "udp://")
	host, _, _ := net.SplitHostPort(address)
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	message := append(append([]byte(nil), payload...), '\n')
	if !settings.SyslogTLS {
		network := "tcp"
		if useUDP {
			network = "udp"
		}
		conn, err := dialer.DialContext(ctx, network, address)
		if err != nil {
			return err
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
		if _, err := conn.Write(message); err != nil {
			return err
		}
		return nil
	}
	tlsCfg, err := syslogTLSConfig(settings, host)
	if err != nil {
		return permanentForwardError{err}
	}
	rawConn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return err
	}
	conn := tls.Client(rawConn, tlsCfg)
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := conn.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		return err
	}
	if _, err := conn.Write(message); err != nil {
		_ = conn.Close()
		return err
	}
	return conn.Close()
}

func validateSyslogAddr(addr string) error {
	addr = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(addr), "udp://"))
	if addr == "" {
		return errors.New("the syslog address is empty")
	}
	if strings.ContainsAny(addr, " \t\r\n/") {
		return errors.New("the syslog address must be host:port")
	}
	host, portText, err := net.SplitHostPort(addr)
	if err != nil || strings.TrimSpace(host) == "" {
		return errors.New("the syslog address must be host:port")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return errors.New("the syslog port must be from 1 to 65535")
	}
	return nil
}

func validateSyslogFiles(settings auditForwardSettings) error {
	if (settings.SyslogCertFile == "") != (settings.SyslogKeyFile == "") {
		return errors.New("give both a syslog client certificate and its key, or neither")
	}
	for _, raw := range []string{settings.SyslogCAFile, settings.SyslogCertFile, settings.SyslogKeyFile} {
		path, err := checkedSyslogFile(raw)
		if err != nil {
			return err
		}
		if path == "" {
			continue
		}
		if strings.Contains(path, "..") {
			return fmt.Errorf("the syslog file path is not valid")
		}
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("the syslog file %s cannot be read", path)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("the syslog file %s is not a regular file", path)
		}
	}
	if settings.SyslogTLS && settings.SyslogCAFile != "" {
		if _, err := syslogTLSConfig(settings, "localhost"); err != nil {
			return err
		}
	}
	return nil
}

func validateWebhookURL(raw string, allowHTTP bool) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("the webhook URL is empty")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.Hostname() == "" {
		return errors.New("give a full webhook URL such as https://siem.example.com/audit")
	}
	if parsed.User != nil {
		return errors.New("the webhook URL must not contain a username or password")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		return nil
	case "http":
		if !allowHTTP {
			return errors.New("the webhook URL must use https; plain http needs the explicit allow-http setting")
		}
		return nil
	default:
		return errors.New("the webhook URL must use https (or http with the explicit allow-http setting)")
	}
}

func validateForwardSettings(settings auditForwardSettings) error {
	if settings.Enabled && strings.TrimSpace(settings.SyslogAddr) == "" && strings.TrimSpace(settings.WebhookURL) == "" {
		return errors.New("add a syslog address or an https webhook URL before turning on forwarding")
	}
	if strings.TrimSpace(settings.SyslogAddr) != "" {
		if err := validateSyslogAddr(settings.SyslogAddr); err != nil {
			return err
		}
		if err := validateSyslogFiles(settings); err != nil {
			return err
		}
	}
	if strings.TrimSpace(settings.WebhookURL) != "" {
		if err := validateWebhookURL(settings.WebhookURL, settings.WebhookAllowHTTP); err != nil {
			return err
		}
	}
	return nil
}

// testDelivery sends one synthetic event to every configured target
// immediately, so the Settings button can report success or the error.
func (f *auditForwarder) testDelivery(ctx context.Context, actor string) error {
	settings := f.Settings()
	if !settings.Enabled {
		return errors.New("audit forwarding is turned off")
	}
	if err := validateForwardSettings(settings); err != nil {
		return err
	}
	entry := auditEntry{
		At: time.Now().UTC(), Username: actor, Action: "audit forwarding test",
		Target: "forwarding", Detail: "test event from Settings",
		Metadata: map[string]any{"test": true},
	}
	err := f.deliverWithRetry(ctx, settings, entry)
	f.recordDelivery(err)
	return err
}
