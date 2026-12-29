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

// Package web is the browser part: a small HTTP server on loopback that lets a
// non-technical user pick a connection, paste a script and download the result
// as a CSV.
package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Roaphy/mongoscoop/internal/auth"
	"github.com/Roaphy/mongoscoop/internal/config"
	"github.com/Roaphy/mongoscoop/internal/connect"
	"github.com/Roaphy/mongoscoop/internal/errhelp"
	"github.com/Roaphy/mongoscoop/internal/export"
	"github.com/Roaphy/mongoscoop/internal/mongosh"
)

//go:embed assets
var assetsFS embed.FS

const (
	previewRows  = 200
	maxBodyBytes = 8 << 20

	// assetCacheControl is for an asset URL that names the current content.
	// private keeps a shared cache from serving the panel script without a
	// session, while the browser can keep the bytes for a year.
	assetCacheControl = "private, max-age=31536000, immutable"

	// A probe is the Test button or the database list. mongosh's own server
	// selection can spend 30s on a bad host, so give it room to report the
	// address it tried instead of killing it with a vague time-limit error.
	probeTimeout = 45 * time.Second

	// The first sign-in on a fresh install. The page forces a password change
	// before anything else can be used.
	DefaultUsername = config.DefaultUsername
	DefaultPassword = "admin"
)

// hashPassword turns a password into its stored hash. Production uses
// auth.Hash; tests swap in a smaller PBKDF2 work factor so the suite stays fast
// under the race detector.
var hashPassword = auth.Hash

// Server holds the state the handlers share.
type Server struct {
	mu         sync.Mutex
	cfg        *config.Config
	token      string
	version    string
	dataDir    string
	listenPort int
	runs       *runStore
	jobs       *jobManager
	schedules  *scheduleStore
	audit      *auditLog
	forwarder  *auditForwarder
	attempts   *attemptLog
	metrics    *metricsState

	freeSpace  func(string) (uint64, error)
	retryBase  time.Duration
	retrySleep func(context.Context, time.Duration) error

	// sessionMu guards the signed-in browsers. Sessions live in memory, so
	// restarting the service signs everyone out.
	sessionMu sync.Mutex
	sessions  map[string]session

	// preflightMu guards the last mongosh check so opening the GUI does not
	// start a Node process on every state request.
	preflightMu      sync.Mutex
	mongoshBin       string
	mongoshVersion   string
	mongoshErr       error
	mongoshCheckedAt time.Time
}

// New builds the server. token is a one-off plaintext password for the
// administrator account; when it is empty the hashes in the config are used,
// and a fresh install starts on admin / admin with a required password change.
func New(cfg *config.Config, token, version string) (*Server, error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	admin, changed := cfg.EnsureAdmin()
	if strings.TrimSpace(token) != "" && admin.MustChange {
		// --token is the password; there is nothing to replace, and the page
		// would otherwise ask for a change it refuses to make.
		admin.MustChange = false
		cfg.PutUser(admin)
		changed = true
	}
	if changed {
		// A config from 1.1 carries only a password hash; writing the account
		// now means the CLI and the page agree on who the administrator is.
		if err := cfg.Save(); err != nil {
			return nil, err
		}
	}
	runs := &runStore{dir: filepath.Join(dir, "runs")}
	runs.recover()
	audit := newAuditLog(filepath.Join(dir, "audit.json"))
	forwarder := newAuditForwarder(forwardSettingsFromConfig(cfg))
	audit.forward = forwarder.enqueue
	return &Server{
		cfg:       cfg,
		token:     strings.TrimSpace(token),
		version:   version,
		dataDir:   dir,
		runs:      runs,
		jobs:      newJobManager(),
		schedules: newScheduleStore(dir),
		audit:     audit,
		forwarder: forwarder,
		metrics:   newMetricsState(),
		freeSpace: freeDiskBytes,
		retryBase: 250 * time.Millisecond,
		attempts: func() *attemptLog {
			log := newAttemptLog()
			log.setWindow(time.Duration(cfg.SigninLockMinutes) * time.Minute)
			return log
		}(),
		sessions: map[string]session{},
	}, nil
}

// Close stops the background workers that belong to the server, so forwarding
// delivery does not keep running after the server stops serving. It is safe to
// call more than once.
func (s *Server) Close() {
	if s == nil {
		return
	}
	s.forwarder.Close()
}

// Handler is the whole site: the page, its assets and the API.
func (s *Server) Handler() http.Handler {
	sub, err := fs.Sub(assetsFS, "assets")
	if err != nil {
		panic(err)
	}
	files := http.FileServer(http.FS(sub))

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		s.handleIndex(w, r)
	})
	mux.Handle("/assets/", cacheable(http.StripPrefix("/assets/", files)))

	mux.HandleFunc("/api/state", s.handleState)
	mux.HandleFunc("/api/password", s.handlePasswordChange)
	mux.HandleFunc("/api/logout", s.handleLogout)
	mux.HandleFunc("/api/session/touch", s.handleSessionTouch)
	mux.HandleFunc("/api/session/watch", s.handleSessionWatch)
	mux.HandleFunc("/api/connection", s.handleConnectionSave)
	mux.HandleFunc("/api/connection/delete", s.handleConnectionDelete)
	mux.HandleFunc("/api/connection/test", s.handleConnectionTest)
	mux.HandleFunc("/api/connection/databases", s.handleDatabases)
	mux.HandleFunc("/api/script", s.handleScriptSave)
	mux.HandleFunc("/api/script/delete", s.handleScriptDelete)
	mux.HandleFunc("/api/script/share", s.handleScriptShare)
	mux.HandleFunc("/api/run", s.handleRun)
	mux.HandleFunc("/api/run/cancel", s.handleRunCancel)
	mux.HandleFunc("/api/jobs", s.handleJobs)
	mux.HandleFunc("/api/jobs/", s.handleJob)
	mux.HandleFunc("/api/schedules", s.handleSchedules)
	mux.HandleFunc("/api/schedule", s.handleScheduleSave)
	mux.HandleFunc("/api/schedule/cancel", s.handleScheduleCancel)
	mux.HandleFunc("/api/explain", s.handleExplain)
	mux.HandleFunc("/api/shape", s.handleShape)
	mux.HandleFunc("/api/shape/browse", s.handleShapeBrowse)
	mux.HandleFunc("/api/shape/summary/script", s.handleSummaryScript)
	mux.HandleFunc("/api/shape/summary/preview", s.handleSummaryPreview)
	mux.HandleFunc("/api/runs", s.handleRuns)
	mux.HandleFunc("/api/runs/delete", s.handleRunsDelete)
	mux.HandleFunc("/api/runs/share", s.handleRunShare)
	mux.HandleFunc("/api/runs/columns", s.handleRunColumns)
	mux.HandleFunc("/api/runs/", s.handleRunFile)
	mux.HandleFunc("/api/user", s.handleUserSave)
	mux.HandleFunc("/api/user/delete", s.handleUserDelete)
	mux.HandleFunc("/api/user/unlock", s.handleUserUnlock)
	mux.HandleFunc("/api/group", s.handleGroupSave)
	mux.HandleFunc("/api/group/delete", s.handleGroupDelete)
	mux.HandleFunc("/api/settings", s.handleSettingsSave)
	mux.HandleFunc("/api/diagnostics", s.handleDiagnostics)
	mux.HandleFunc("/api/audit", s.handleAudit)
	mux.HandleFunc("/api/audit.csv", s.handleAuditCSV)
	mux.HandleFunc("/api/audit/clear", s.handleAuditClear)
	mux.HandleFunc("/api/audit/forward/test", s.handleAuditForwardTest)
	mux.HandleFunc("/api/audit/test", s.handleAuditForwardTest)
	mux.HandleFunc("/api/users.csv", s.handleUsersCSV)
	mux.HandleFunc("/api/backup", s.handleBackup)
	mux.HandleFunc("/api/backup/restore", s.handleBackupRestore)

	return s.guard(mux)
}

// assetVersion returns a short content hash for an embedded asset. The pages
// put it in the query string, so changed bytes always get a new URL.
func assetVersion(name string) string {
	data, err := assetsFS.ReadFile("assets/" + name)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

var assetLinkPattern = regexp.MustCompile(`(?:"/assets/([A-Za-z0-9._-]+))\?v=[^"]*"`)

// versionAssetURLs replaces each CSS and JS link query with the asset's content
// hash. The page itself is served with no-store, so a changed file always gets
// a new URL and cannot stay behind an old browser cache entry.
func versionAssetURLs(page []byte) []byte {
	return assetLinkPattern.ReplaceAllFunc(page, func(match []byte) []byte {
		parts := assetLinkPattern.FindSubmatch(match)
		if len(parts) != 2 {
			return match
		}
		version := assetVersion(string(parts[1]))
		if version == "" {
			return match
		}
		return []byte(`"/assets/` + string(parts[1]) + `?v=` + version + `"`)
	})
}

func cacheable(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if version := assetVersion(strings.TrimPrefix(r.URL.Path, "/assets/")); version != "" {
			w.Header().Set("ETag", `"`+version+`"`)
			// Only a URL that names the current bytes gets the long cache. A
			// shared cache must not keep app.js because it needs a session.
			if r.URL.Query().Get("v") == version {
				w.Header().Set("Cache-Control", assetCacheControl)
			}
		}
		next.ServeHTTP(w, r)
	})
}

// guard is the sign-in, the pending password change and the cross-origin
// check. The login page, its assets and the login call are open; everything
// else needs a session, and a session whose password change is still pending
// only reaches the page and the password form.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		securityHeaders(w)

		path := r.URL.Path
		switch {
		case path == "/healthz" || path == "/readyz" || path == "/metrics":
			// The operations routes live on their own loopback listener, never
			// on the public UI handler.
			http.NotFound(w, r)
			return
		case strings.HasPrefix(path, "/assets/") || path == "/assets":
			// A folder path serves nothing, and the panel shell is not for a
			// stranger: the browser loads it only after sign-in, so it stays
			// behind the same wall as the API.
			if path == "/assets" || path == "/assets/" || path == "/assets/index.html" {
				http.NotFound(w, r)
				return
			}
			// The panel script belongs to the panel too. The sign-in page needs
			// only the stylesheet, the logo and its own script, so those stay
			// open.
			if path == "/assets/app.js" && !s.sessionAlive(sessionToken(r)) {
				http.NotFound(w, r)
				return
			}
			next.ServeHTTP(w, r)
			return
		case path == "/login" && r.Method == http.MethodGet:
			s.handleLoginPage(w, r)
			return
		case path == "/api/session/watch" && r.Method == http.MethodGet:
			// The live channel checks the cookie itself, and must not make the
			// session any longer.
			s.handleSessionWatch(w, r)
			return
		case path == "/api/login" && r.Method == http.MethodPost:
			if !sameOrigin(r) {
				writeError(w, http.StatusForbidden, "cross-origin request refused")
				return
			}
			s.handleLogin(w, r)
			return
		}

		token, signedIn, ok := s.sessionFor(r)
		if !ok {
			if !strings.HasPrefix(path, "/api/") && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
				return
			}
			writeError(w, http.StatusUnauthorized, "sign in first")
			return
		}

		// Every signed-in request hands the cookie back with a fresh life, so a
		// person who keeps working is never sent to the sign-in page while the
		// session is still in use.
		s.writeSessionCookie(w, r, token)

		user, ok := s.findUser(signedIn.username)
		if !ok {
			// The account was deleted while the browser was still signed in.
			s.endSession(w, r)
			writeError(w, http.StatusUnauthorized, "sign in first")
			return
		}
		if user.Disabled {
			// An administrator turned this account off while the browser was
			// signed in, so the browser stops here instead of keeping its
			// session until it goes idle.
			s.endSession(w, r)
			writeError(w, http.StatusForbidden, "this account is not active")
			return
		}
		me := viewer{
			Username:   user.Username,
			Role:       user.Role,
			Groups:     user.Groups,
			MustChange: user.MustChange,
			Disabled:   user.Disabled,
			CreatedAt:  user.CreatedAt,
		}
		if me.MustChange && !passwordChangeAllowed(r) {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"ok":                   false,
				"error":                "change the password before using the tool",
				"must_change_password": true,
			})
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			writeError(w, http.StatusForbidden, "cross-origin request refused")
			return
		}
		// The request itself is use. A query can run longer than the idle time,
		// and the browser waits for it, so the session is held open until the
		// answer comes back and then starts the idle clock again.
		s.beginUse(token)
		defer s.endUse(token)
		next.ServeHTTP(w, r.WithContext(withViewer(r.Context(), me)))
	})
}

// passwordChangeAllowed is the small surface a first sign-in can reach until the
// password it was given has been replaced.
func passwordChangeAllowed(r *http.Request) bool {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/":
		return true
	case r.Method == http.MethodGet && r.URL.Path == "/login":
		return true
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/assets/"):
		return true
	case r.Method == http.MethodGet && r.URL.Path == "/api/state":
		return true
	case r.Method == http.MethodPost && r.URL.Path == "/api/password":
		return true
	case r.Method == http.MethodPost && r.URL.Path == "/api/logout":
		return true
	default:
		return false
	}
}

// securityHeaders are the browser rules for every answer, the sign-in page
// included: no page from another site may frame this one, run a script in it,
// or read an answer, and the page may only load its own files. The page holds
// no inline script and no inline style, so neither needs an exception.
func securityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy",
		"default-src 'self'; script-src 'self'; style-src 'self'; "+
			"img-src 'self' data:; font-src 'self'; connect-src 'self'; "+
			"object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
	w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
}

// sameOrigin refuses a form posted by another site to this port. A request with
// no Origin header (curl, the CLI) has no browser session to abuse.
func sameOrigin(r *http.Request) bool {
	// The browser states where the request came from in Sec-Fetch-Site, and a
	// page cannot change it. A request from another site, or from another port
	// on this host, is refused even when Origin is missing.
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))) {
	case "cross-site", "same-site":
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" {
		// "null" is an opaque origin: a sandboxed frame, or a file on disk.
		return false
	}
	return strings.EqualFold(parsed.Host, r.Host)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		getOnly(w)
		return
	}
	page, err := assetsFS.ReadFile("assets/index.html")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the page is missing from this build")
		return
	}
	page = versionAssetURLs(page)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(page)
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		getOnly(w)
		return
	}
	me := viewerOf(r)

	s.mu.Lock()
	connections := make([]map[string]any, 0, len(s.cfg.Connections))
	for _, conn := range s.cfg.Connections {
		if !canUseConnection(me, conn) {
			continue
		}
		connections = append(connections, map[string]any{
			"id":   conn.ID,
			"name": conn.Name,
			"host": conn.Host,
			"port": conn.Port,
			// A source saved as one connection string has no typed fields, so its
			// database and login are read out of the string for the table.
			"database":       conn.DatabaseName(),
			"auth_database":  conn.AuthDatabase,
			"username":       conn.LoginName(),
			"options":        conn.Options,
			"read_only":      conn.ReadOnly,
			"retry_disabled": conn.RetryDisabled,
			"groups":         conn.Groups,
			"where":          conn.Where(),
			"has_password":   conn.Password != "",
			// The connection string carries the password, so the page is shown
			// the same string with the password masked.
			"uri_set": conn.URIString != "",
			"display": conn.DisplayURI(),
			// The SSH jump host is shown without its password or passphrase.
			"ssh_enabled":        conn.SSHEnabled(),
			"ssh_host":           conn.SSHHost,
			"ssh_port":           conn.SSHPort,
			"ssh_user":           conn.SSHUser,
			"ssh_auth":           conn.SSHAuth,
			"ssh_key_path":       conn.SSHKeyPath,
			"ssh_known_hosts":    conn.SSHKnownHosts,
			"ssh_fingerprint":    conn.SSHFingerprint,
			"ssh_where":          conn.SSHWhere(),
			"ssh_password_set":   conn.SSHPassword != "",
			"ssh_passphrase_set": conn.SSHPassphrase != "",
		})
	}
	scripts := make([]map[string]any, 0, len(s.cfg.Scripts))
	for _, script := range s.cfg.Scripts {
		if !canUseScript(me, script) {
			continue
		}
		scripts = append(scripts, map[string]any{
			"id":              script.ID,
			"name":            script.Name,
			"code":            script.Code,
			"owner":           script.Owner,
			"visibility":      script.Visibility,
			"group":           script.Group,
			"editable":        canEditScript(me, script),
			"plan_descriptor": script.Plan,
		})
	}
	mongoshBin := s.cfg.MongoshBin
	timeout := s.cfg.TimeoutSeconds
	idleMinutes := s.cfg.IdleMinutes
	keepDays := s.cfg.KeepDays
	keepRuns := s.cfg.KeepRuns
	previewRows := s.cfg.PreviewRows
	signinAttempts := s.cfg.SigninAttempts
	signinLockMinutes := s.cfg.SigninLockMinutes
	if signinLockMinutes <= 0 {
		signinLockMinutes = config.DefaultSigninLockMinutes
	}
	auditDays := s.cfg.AuditDays
	forwardCfg := forwardSettingsFromConfig(s.cfg)
	webhookSecretSet := s.cfg.AuditWebhookSecret != ""
	maxRows := s.cfg.MaxRows
	maxTimeout := s.cfg.MaxTimeoutSeconds
	if maxTimeout <= 0 || maxTimeout > 3600 {
		maxTimeout = config.DefaultMaxTimeoutSeconds
	}
	retryDisabled := s.cfg.RetryDisabled
	maxWorkers, queueLimit := s.cfg.MaxWorkers, s.cfg.QueueLimit
	maxQueueWait, maxPerUser := s.cfg.MaxQueueWaitSeconds, s.cfg.MaxPerUser
	if maxWorkers <= 0 {
		maxWorkers = config.DefaultMaxWorkers
	}
	if queueLimit <= 0 {
		queueLimit = config.DefaultQueueLimit
	}
	if maxQueueWait <= 0 {
		maxQueueWait = config.DefaultMaxQueueWaitSeconds
	}
	if maxPerUser <= 0 {
		maxPerUser = config.DefaultMaxPerUser
	}
	companyName := s.cfg.CompanyName
	helpEmail := s.cfg.HelpEmail
	disableExternalLinks := s.cfg.DisableExternalLinks
	weekStart := config.NormalizeWeekStart(s.cfg.WeekStart)
	explainThreshold := s.cfg.ExplainThreshold
	if explainThreshold < 0 {
		explainThreshold = config.DefaultExplainThreshold
	}
	users := []map[string]any{}
	groups := []string{}
	if me.isAdmin() {
		seen := map[string]bool{}
		for _, user := range s.cfg.Users {
			users = append(users, map[string]any{
				"username":             user.Username,
				"role":                 user.Role,
				"groups":               user.Groups,
				"must_change_password": user.MustChange,
				"active":               !user.Disabled,
				"has_password":         user.PasswordHash != "",
				"created_at":           stamp(user.CreatedAt),
				// Locked is a state of the sign-in rule, not of the account file:
				// it clears by itself when the window passes. locked_until
				// tells the page when, so it can show the release time and not
				// only the word Locked. waits_from says whether this account's
				// tries also put some computer in its wait, so
				// the row can offer Unlock now even when the account itself is
				// under the limit but the computer is not.
				"locked":       s.attempts.userLocked(user.Username, signinAttempts),
				"locked_until": stamp(lockedUntilTime(s.attempts, user.Username, signinAttempts)),
				"waits_from":   s.attempts.userWaitsFrom(user.Username, signinAttempts),
			})
			for _, name := range user.Groups {
				name = strings.TrimSpace(name)
				if name == "" || seen[strings.ToLower(name)] {
					continue
				}
				seen[strings.ToLower(name)] = true
				groups = append(groups, name)
			}
		}
		// A group can also exist only on a data source, which has to be listed so
		// the administrator can give it accounts or delete it from the page.
		for _, conn := range s.cfg.Connections {
			for _, name := range conn.Groups {
				name = strings.TrimSpace(name)
				if name == "" || seen[strings.ToLower(name)] {
					continue
				}
				seen[strings.ToLower(name)] = true
				groups = append(groups, name)
			}
		}
	}
	s.mu.Unlock()

	// The Backup card shows when the last config copy was made and which
	// copies can be restored. Only the administrator sees the Settings page,
	// so only she is told.
	lastBackup := ""
	backups := []map[string]any{}
	if me.isAdmin() {
		lastBackup = stamp(latestBackupTime())
		for _, item := range listBackups() {
			backups = append(backups, map[string]any{
				"name":      item.name,
				"at":        stamp(item.at),
				"encrypted": item.encrypted,
			})
		}
	}
	diagnostics := PreflightReport{}
	if me.isAdmin() {
		diagnostics = s.Preflight()
	}

	// The retention settings are applied before the history is read, so a run that
	// is past its days, or over the run count, is gone for everyone who looks.
	_, _ = s.runs.prune(keepDays)
	s.runs.setKeep(keepRuns)
	_, _ = s.runs.trim(keepRuns)
	runs, err := s.runs.list()
	if err != nil {
		runs = []runRecord{}
	}
	visibleRuns := make([]runRecord, 0, len(runs))
	for _, run := range runs {
		if canSeeRun(me, run) {
			visibleRuns = append(visibleRuns, run)
		}
	}

	schedules := []map[string]any{}
	for _, record := range s.schedules.listFor(me) {
		schedules = append(schedules, scheduleView(record))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"version":                  s.version,
		"platform":                 runtime.GOOS + "/" + runtime.GOARCH,
		"disable_external_links":   disableExternalLinks,
		"username":                 me.Username,
		"role":                     me.Role,
		"my_groups":                me.Groups,
		"is_admin":                 me.isAdmin(),
		"must_change_password":     me.MustChange,
		"created_at":               stamp(me.CreatedAt),
		"mongosh_bin":              mongoshBin,
		"timeout_seconds":          timeout,
		"max_timeout_seconds":      maxTimeout,
		"retry_disabled":           retryDisabled,
		"idle_minutes":             idleMinutes,
		"keep_days":                keepDays,
		"keep_runs":                keepRuns,
		"preview_rows":             previewRows,
		"signin_attempts":          signinAttempts,
		"signin_lock_minutes":      signinLockMinutes,
		"audit_days":               auditDays,
		"audit_forward_enabled":    forwardCfg.Enabled,
		"audit_syslog_addr":        forwardCfg.SyslogAddr,
		"audit_syslog_tls":         forwardCfg.SyslogTLS,
		"audit_syslog_ca_file":     forwardCfg.SyslogCAFile,
		"audit_syslog_cert_file":   forwardCfg.SyslogCertFile,
		"audit_syslog_key_file":    forwardCfg.SyslogKeyFile,
		"audit_webhook_url":        forwardCfg.WebhookURL,
		"audit_webhook_secret_set": webhookSecretSet,
		"audit_webhook_allow_http": forwardCfg.WebhookAllowHTTP,
		"max_rows":                 maxRows,
		"max_workers":              maxWorkers,
		"queue_limit":              queueLimit,
		"max_queue_wait_seconds":   maxQueueWait,
		"max_per_user":             maxPerUser,
		"company_name":             companyName,
		"help_email":               helpEmail,
		"week_start":               weekStart,
		"explain_threshold":        explainThreshold,
		"last_backup":              lastBackup,
		"backups":                  backups,
		"diagnostics":              diagnostics,
		"connections":              connections,
		"scripts":                  scripts,
		"runs":                     visibleRuns,
		"schedules":                schedules,
		"users":                    users,
		"groups":                   groups,
	})
}

// stamp is a date for the page: an empty string when it is not known, so an
// account from an older config does not look like it was made in year 1.
func stamp(when time.Time) string {
	if when.IsZero() {
		return ""
	}
	return when.Format(time.RFC3339)
}

type passwordBody struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
	ConfirmPassword string `json:"confirm_password"`
}

// handlePasswordChange replaces the password of the signed-in account. A
// password an administrator handed out is changed without asking for the old
// one; a chosen password has to be typed once more to be replaced.
func (s *Server) handlePasswordChange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body passwordBody
	if !decodeJSON(w, r, &body) {
		return
	}
	me := viewerOf(r)
	if s.token != "" && strings.EqualFold(me.Username, DefaultUsername) {
		writeError(w, http.StatusBadRequest, "this instance uses --token; run `mongoscoop passwd` to set a stored password")
		return
	}
	if err := auth.Check(body.NewPassword); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.NewPassword != body.ConfirmPassword {
		writeError(w, http.StatusBadRequest, "the two passwords do not match")
		return
	}

	s.mu.Lock()
	user, ok := s.cfg.FindUser(me.Username)
	s.mu.Unlock()
	if !ok {
		writeError(w, http.StatusUnauthorized, "sign in again")
		return
	}
	if !me.MustChange && !s.checkPassword(user, body.CurrentPassword) {
		writeError(w, http.StatusUnauthorized, "the current password is wrong")
		return
	}
	if user.PasswordHash != "" && s.checkPassword(user, body.NewPassword) {
		writeError(w, http.StatusBadRequest, "the new password must be different from the current one")
		return
	}
	encoded, err := hashPassword(body.NewPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot hash the password: "+err.Error())
		return
	}

	s.mu.Lock()
	user.PasswordHash = encoded
	user.MustChange = false
	s.cfg.PutUser(user)
	if user.Role == config.RoleAdmin {
		// Keep the older field in step, so `mongoscoop passwd` and the page
		// always describe the same administrator password.
		s.cfg.PasswordHash = encoded
	}
	err = s.cfg.Save()
	s.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the password: "+err.Error())
		return
	}
	logAuditFailure(s.audit.add(auditEntry{At: time.Now(), Username: me.Username, Action: "password changed"}))

	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type connectionBody struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Host         string `json:"host"`
	Port         string `json:"port"`
	Database     string `json:"database"`
	AuthDatabase string `json:"auth_database"`
	Username     string `json:"username"`
	Password     string `json:"password"`
	Options      string `json:"options"`
	URI          string `json:"uri"`
	Mode         string `json:"mode"`

	// ReadOnly stops every write from this connection, even for a powerful login.
	// Writing is not supported for now, so a save ignores a false here and
	// stores true: no request can make a connection writable.
	ReadOnly bool `json:"read_only"`

	// Groups are the groups the connection is for; none keeps it to the
	// administrators.
	Groups []string `json:"groups"`

	// RetryDisabled turns off automatic retries for transient failures on this
	// data source.
	RetryDisabled bool `json:"retry_disabled"`

	// Optional SSH jump host. A non-empty SSHHost enables it; secrets stay on
	// the server and empty boxes on an edit keep the saved value.
	SSHHost        string `json:"ssh_host"`
	SSHPort        string `json:"ssh_port"`
	SSHUser        string `json:"ssh_user"`
	SSHAuth        string `json:"ssh_auth"`
	SSHPassword    string `json:"ssh_password"`
	SSHKeyPath     string `json:"ssh_key_path"`
	SSHPassphrase  string `json:"ssh_passphrase"`
	SSHKnownHosts  string `json:"ssh_known_hosts"`
	SSHFingerprint string `json:"ssh_fingerprint"`
}

func (s *Server) handleConnectionSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if me := viewerOf(r); !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can add or change connections")
		return
	}
	var body connectionBody
	if !decodeJSON(w, r, &body) {
		return
	}
	if problem := groupListProblem(body.Groups); problem != "" {
		writeError(w, http.StatusBadRequest, problem)
		return
	}
	uriMode := strings.TrimSpace(body.Mode) == "uri"
	savedID := strings.TrimSpace(body.ID)

	s.mu.Lock()
	conn := config.Connection{
		ID:             savedID,
		Name:           body.Name,
		Host:           body.Host,
		Port:           body.Port,
		Database:       body.Database,
		AuthDatabase:   body.AuthDatabase,
		Username:       body.Username,
		Password:       body.Password,
		Options:        body.Options,
		ReadOnly:       true,
		Groups:         body.Groups,
		RetryDisabled:  body.RetryDisabled,
		SSHHost:        strings.TrimSpace(body.SSHHost),
		SSHPort:        strings.TrimSpace(body.SSHPort),
		SSHUser:        strings.TrimSpace(body.SSHUser),
		SSHAuth:        strings.TrimSpace(body.SSHAuth),
		SSHPassword:    body.SSHPassword,
		SSHKeyPath:     strings.TrimSpace(body.SSHKeyPath),
		SSHPassphrase:  body.SSHPassphrase,
		SSHKnownHosts:  strings.TrimSpace(body.SSHKnownHosts),
		SSHFingerprint: strings.TrimSpace(body.SSHFingerprint),
	}
	var saved config.Connection
	var exists bool
	if conn.ID != "" {
		for _, existing := range s.cfg.Connections {
			if existing.ID == conn.ID {
				saved, exists = existing, true
				break
			}
		}
	}

	// A named connection that is not there is not a new one: an edit of a
	// deleted or mistyped id must not skip the checks for a new source or
	// create a connection under a chosen id.
	if conn.ID != "" && !exists {
		s.mu.Unlock()
		writeError(w, http.StatusNotFound, "no such connection")
		return
	}

	// A saved connection keeps its type. Turning a URI into host/port/login (or
	// the reverse) would silently drop the saved connection string, so that is
	// a new connection instead of an edit.
	savedIsURI := exists && saved.URIString != ""
	if exists && savedIsURI != uriMode {
		s.mu.Unlock()
		if savedIsURI {
			writeError(w, http.StatusBadRequest, "this saved connection is a connection string; press New to save host, port and login as a separate connection")
		} else {
			writeError(w, http.StatusBadRequest, "this saved connection uses host, port and login; press New to save a connection string as a separate connection")
		}
		return
	}

	if uriMode {
		conn.URIString = strings.TrimSpace(body.URI)
		// An empty box on an existing connection means "keep the one you
		// saved", exactly like the password field.
		if conn.URIString == "" && exists {
			conn.URIString = saved.URIString
		}
	}
	// An empty password field means "leave the saved one alone", so the form
	// never has to show a password back to the browser. The same rule keeps
	// the saved database and login when an edit leaves those boxes empty.
	if exists && !uriMode {
		if strings.TrimSpace(conn.Database) == "" {
			conn.Database = saved.Database
		}
		if strings.TrimSpace(conn.Username) == "" {
			conn.Username = saved.Username
		}
		if strings.TrimSpace(conn.AuthDatabase) == "" {
			conn.AuthDatabase = saved.AuthDatabase
		}
	}
	if conn.Password == "" && exists {
		conn.Password = saved.Password
	}
	if conn.SSHHost == "" {
		conn.SSHPort, conn.SSHUser, conn.SSHAuth = "", "", ""
		conn.SSHKeyPath, conn.SSHKnownHosts, conn.SSHFingerprint = "", "", ""
		conn.SSHPassword, conn.SSHPassphrase = "", ""
	} else if exists && saved.SSHEnabled() {
		if conn.SSHPort == "" {
			conn.SSHPort = saved.SSHPort
		}
		if conn.SSHUser == "" {
			conn.SSHUser = saved.SSHUser
		}
		if conn.SSHAuth == "" {
			conn.SSHAuth = saved.SSHAuth
		}
		if conn.SSHKeyPath == "" {
			conn.SSHKeyPath = saved.SSHKeyPath
		}
		if conn.SSHKnownHosts == "" {
			conn.SSHKnownHosts = saved.SSHKnownHosts
		}
		if conn.SSHFingerprint == "" {
			conn.SSHFingerprint = saved.SSHFingerprint
		}
		if conn.SSHPassword == "" {
			conn.SSHPassword = saved.SSHPassword
		}
		if conn.SSHPassphrase == "" {
			conn.SSHPassphrase = saved.SSHPassphrase
		}
	}
	// Check the fields before any connection is tried. Each problem names the
	// box and the part of the connection that is wrong.
	if problem := config.ValidateConnection(conn, uriMode); problem != nil {
		s.mu.Unlock()
		writeFieldProblem(w, problem)
		return
	}
	if _, err := conn.URI(); err != nil {
		s.mu.Unlock()
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	bin := s.cfg.MongoshBin
	s.mu.Unlock()

	// Test the connection before saving it, when possible. A connection that
	// cannot be reached, logged in or secured is not saved. If mongosh is not
	// installed there is nothing to test with, so the save still goes ahead
	// and says so. An SSH data source only tests through its tunnel.
	warning := ""
	ctx, cancel := context.WithTimeout(r.Context(), probeTimeout)
	testErr := func() error {
		uri, release, err := connect.MongoURI(ctx, conn, bin)
		if err != nil {
			return err
		}
		defer release()
		_, err = mongosh.Runner{Bin: bin}.Ping(ctx, uri)
		return err
	}()
	cancel()
	if testErr != nil {
		raw := testErr.Error()
		help := errhelp.Explain(raw)
		if help.Kind == errhelp.KindDependencyMissing {
			warning = "the connection was not tested because " + strings.ToLower(help.Title) + ". " + help.Remedy
		} else {
			logAuditFailure(s.audit.add(auditEntry{
				At: time.Now(), Username: viewerOf(r).Username,
				Action: "data source save refused", Detail: auditErrorDetail(conn.Name, raw),
			}))
			field, part := saveTestProblem(help.Kind, uriMode)
			payload := withHelp(map[string]any{
				"ok": false, "error": raw, "field": field, "part": part,
			}, raw)
			writeJSON(w, http.StatusBadRequest, payload)
			return
		}
	}

	s.mu.Lock()
	id := s.cfg.PutConnection(conn)
	err := s.cfg.Save()
	s.mu.Unlock()

	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the config: "+err.Error())
		return
	}
	detail := conn.Name
	if conn.ReadOnly {
		detail += " (read only)"
	}
	logAuditFailure(s.audit.add(auditEntry{At: time.Now(), Username: viewerOf(r).Username, Action: "data source saved", Detail: detail}))
	answer := map[string]any{"ok": true, "id": id}
	if warning != "" {
		answer["warning"] = warning
	}
	writeJSON(w, http.StatusOK, answer)
}

func (s *Server) handleConnectionDelete(w http.ResponseWriter, r *http.Request) {
	if me := viewerOf(r); !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can delete connections")
		return
	}
	var body struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	s.mu.Lock()
	id := strings.TrimSpace(body.ID)
	removed := s.cfg.RemoveConnection(id)
	var err error
	if removed {
		err = s.cfg.Save()
	}
	s.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the config: "+err.Error())
		return
	}
	if !removed {
		writeError(w, http.StatusNotFound, "no such connection")
		return
	}
	logAuditFailure(s.audit.add(auditEntry{At: time.Now(), Username: viewerOf(r).Username, Action: "data source deleted", Detail: id}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// connectionForTest returns what the form is showing without saving it: the
// typed fields or pasted string, with an existing connection's saved password
// filling an empty box, exactly as Save treats it. The old request shape, only
// an id, still tests the saved connection.
func (s *Server) connectionForTest(me viewer, body connectionBody) (config.Connection, string, bool) {
	uriMode := strings.TrimSpace(body.Mode) == "uri"
	conn := config.Connection{
		ID:             strings.TrimSpace(body.ID),
		Name:           strings.TrimSpace(body.Name),
		Host:           strings.TrimSpace(body.Host),
		Port:           strings.TrimSpace(body.Port),
		Database:       strings.Trim(strings.TrimSpace(body.Database), "/"),
		AuthDatabase:   strings.TrimSpace(body.AuthDatabase),
		Username:       strings.TrimSpace(body.Username),
		Password:       body.Password,
		Options:        strings.TrimSpace(body.Options),
		ReadOnly:       body.ReadOnly,
		SSHHost:        strings.TrimSpace(body.SSHHost),
		SSHPort:        strings.TrimSpace(body.SSHPort),
		SSHUser:        strings.TrimSpace(body.SSHUser),
		SSHAuth:        strings.TrimSpace(body.SSHAuth),
		SSHPassword:    body.SSHPassword,
		SSHKeyPath:     strings.TrimSpace(body.SSHKeyPath),
		SSHPassphrase:  body.SSHPassphrase,
		SSHKnownHosts:  strings.TrimSpace(body.SSHKnownHosts),
		SSHFingerprint: strings.TrimSpace(body.SSHFingerprint),
	}
	if uriMode {
		conn.URIString = strings.TrimSpace(body.URI)
	}
	if conn.SSHHost == "" {
		conn.SSHPort, conn.SSHUser, conn.SSHAuth = "", "", ""
		conn.SSHKeyPath, conn.SSHKnownHosts, conn.SSHFingerprint = "", "", ""
		conn.SSHPassword, conn.SSHPassphrase = "", ""
	}
	entered := conn.Host != ""
	if uriMode {
		entered = conn.URIString != ""
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	bin := s.cfg.MongoshBin

	// A standard user may only reach the connections given to them, so for
	// anyone but an administrator the form is reduced to the saved connection.
	if !entered || !me.isAdmin() {
		if conn.ID == "" {
			return config.Connection{}, bin, false
		}
		saved, ok := s.cfg.FindConnection(conn.ID)
		if !ok || !canUseConnection(me, saved) {
			return config.Connection{}, bin, false
		}
		return saved, bin, true
	}

	// An empty password box on an existing connection means "keep the saved
	// one", so Test works on a form that was never saved again.
	if conn.ID != "" {
		if saved, ok := s.cfg.FindConnection(conn.ID); ok {
			if conn.Password == "" {
				conn.Password = saved.Password
			}
			if conn.SSHHost != "" && saved.SSHEnabled() {
				if conn.SSHPort == "" {
					conn.SSHPort = saved.SSHPort
				}
				if conn.SSHUser == "" {
					conn.SSHUser = saved.SSHUser
				}
				if conn.SSHAuth == "" {
					conn.SSHAuth = saved.SSHAuth
				}
				if conn.SSHKeyPath == "" {
					conn.SSHKeyPath = saved.SSHKeyPath
				}
				if conn.SSHKnownHosts == "" {
					conn.SSHKnownHosts = saved.SSHKnownHosts
				}
				if conn.SSHFingerprint == "" {
					conn.SSHFingerprint = saved.SSHFingerprint
				}
				if conn.SSHPassword == "" {
					conn.SSHPassword = saved.SSHPassword
				}
				if conn.SSHPassphrase == "" {
					conn.SSHPassphrase = saved.SSHPassphrase
				}
			}
		}
	}
	return conn, bin, true
}

func (s *Server) handleConnectionTest(w http.ResponseWriter, r *http.Request) {
	var body connectionBody
	if !decodeJSON(w, r, &body) {
		return
	}
	conn, bin, ok := s.connectionForTest(viewerOf(r), body)
	if !ok {
		writeError(w, http.StatusBadRequest, "give the connection a host or a connection string")
		return
	}
	if _, err := conn.URI(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), probeTimeout)
	defer cancel()
	started := time.Now()
	answer, err := func() (string, error) {
		uri, release, err := connect.MongoURI(ctx, conn, bin)
		if err != nil {
			return "", err
		}
		defer release()
		return mongosh.Runner{Bin: bin}.Ping(ctx, uri)
	}()
	result := map[string]any{
		"ok":          err == nil,
		"duration_ms": time.Since(started).Milliseconds(),
		"answer":      answer,
	}
	if err != nil {
		raw := err.Error()
		logAuditFailure(s.audit.add(auditEntry{
			At: time.Now(), Username: viewerOf(r).Username, Action: "connection test failed",
			Target: conn.Name, Detail: auditErrorDetail(conn.Name, raw),
			Metadata: map[string]any{"connection": conn.Name, "duration_ms": time.Since(started).Milliseconds()},
		}))
		result["error"] = raw
		result = withHelp(result, raw)
	} else {
		logAuditFailure(s.audit.add(auditEntry{
			At: time.Now(), Username: viewerOf(r).Username, Action: "connection test passed",
			Target: conn.Name, Detail: "connection test passed on " + conn.Name,
			Metadata: map[string]any{"connection": conn.Name, "duration_ms": time.Since(started).Milliseconds()},
		}))
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleDatabases(w http.ResponseWriter, r *http.Request) {
	var body connectionBody
	if !decodeJSON(w, r, &body) {
		return
	}
	conn, bin, ok := s.connectionForTest(viewerOf(r), body)
	if !ok {
		writeError(w, http.StatusBadRequest, "give the connection a host or a connection string")
		return
	}
	if _, err := conn.URI(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), probeTimeout)
	defer cancel()
	names, err := func() ([]string, error) {
		uri, release, err := connect.MongoURI(ctx, conn, bin)
		if err != nil {
			return nil, err
		}
		defer release()
		return mongosh.Runner{Bin: bin}.Databases(ctx, uri)
	}()
	if err != nil {
		writeJSON(w, http.StatusOK, problemPayload(err.Error()))
		return
	}
	if names == nil {
		names = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "databases": names})
}

type scriptBody struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Code string          `json:"code"`
	Plan json.RawMessage `json:"plan_descriptor"`
}

func (s *Server) handleScriptSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body scriptBody
	if !decodeJSON(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "give the script a name so it can be found again")
		return
	}
	if utf8.RuneCountInString(name) > 120 {
		writeError(w, http.StatusBadRequest, "the script name is at most 120 characters")
		return
	}
	scriptID := strings.TrimSpace(body.ID)
	plan := body.Plan
	if len(plan) > 0 {
		if len(plan) > explainMaxScriptPlan {
			writeError(w, http.StatusBadRequest, "the plan descriptor is too large")
			return
		}
		if bytes.Equal(bytes.TrimSpace(plan), []byte("null")) {
			plan = nil
		} else if !json.Valid(plan) {
			writeError(w, http.StatusBadRequest, "the plan descriptor must be valid JSON")
			return
		}
	}

	me := viewerOf(r)
	owner := me.Username
	visibility := config.SharePrivate
	group := ""

	s.mu.Lock()
	if scriptID != "" {
		existing, found := s.cfg.FindScript(scriptID)
		if !found {
			s.mu.Unlock()
			writeError(w, http.StatusNotFound, "no such script")
			return
		}
		if !canEditScript(me, existing) {
			s.mu.Unlock()
			writeError(w, http.StatusForbidden, "only the person who saved it can change it")
			return
		}
		owner = existing.Owner
		// Saving the code never changes who may use the script; that is the
		// Shared menu's job.
		visibility = existing.Visibility
		group = existing.Group
	}
	// Two scripts of one person with the same name cannot be told apart in the
	// menu, so the second one is refused. Names of other people's private
	// scripts are not compared: the viewer cannot see them.
	for _, script := range s.cfg.Scripts {
		if script.ID == scriptID || script.Owner != me.Username {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(script.Name), name) {
			s.mu.Unlock()
			writeError(w, http.StatusBadRequest, "a script called “"+script.Name+"” already exists; choose another name or open it from the list")
			return
		}
	}
	id := s.cfg.PutScript(config.Script{
		ID: scriptID, Name: name, Code: body.Code, Plan: plan,
		Owner: owner, Visibility: visibility, Group: group,
	})
	err := s.cfg.Save()
	s.mu.Unlock()

	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the config: "+err.Error())
		return
	}
	logAuditFailure(s.audit.add(auditEntry{
		At: time.Now(), Username: me.Username, Action: "script saved", Target: id, Detail: name,
		Metadata: map[string]any{"script_id": id, "script_name": name, "new": scriptID == ""},
	}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleScriptDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	me := viewerOf(r)
	id := strings.TrimSpace(body.ID)
	s.mu.Lock()
	scriptName := ""
	if existing, found := s.cfg.FindScript(id); found {
		if !canEditScript(me, existing) {
			s.mu.Unlock()
			writeError(w, http.StatusForbidden, "only the person who saved it can delete it")
			return
		}
		scriptName = existing.Name
	}
	removed := s.cfg.RemoveScript(id)
	var err error
	if removed {
		err = s.cfg.Save()
	}
	s.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the config: "+err.Error())
		return
	}
	if !removed {
		writeError(w, http.StatusNotFound, "no such script")
		return
	}
	logAuditFailure(s.audit.add(auditEntry{
		At: time.Now(), Username: me.Username, Action: "script deleted", Target: id, Detail: scriptName,
		Metadata: map[string]any{"script_id": id, "script_name": scriptName},
	}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type runBody struct {
	ConnectionID string `json:"connection_id"`
	Code         string `json:"code"`
	Label        string `json:"label"`
	// TextHeader says whether the first printed line names the columns. When
	// it is absent the first line is the header only if it reads like one.
	TextHeader *bool `json:"text_header"`
	// Format is the file the page asked for: "xlsx" for an Excel file, "csv"
	// for plain text. Anything else, and an empty value, makes an Excel file.
	Format string `json:"format"`
	// Async returns a job id at once and lets the page read the result through
	// /api/jobs/<id>. The default false keeps the old one-request answer.
	Async bool `json:"async"`
	// TimeoutSeconds overrides the run timeout for this run only. Only an
	// administrator may set it; nil uses the Settings value. A value outside
	// the configured cap gets 400.
	TimeoutSeconds *int `json:"timeout_seconds"`
	// Retry turns automatic retries off when false. Only an administrator may
	// set it; nil uses the Settings value and the data source rule.
	Retry *bool `json:"retry"`
	// RetryDisabled is a second way an administrator can ask for no retries.
	RetryDisabled bool `json:"retry_disabled"`
	// ScriptID names the saved script this run came from, when it was saved.
	ScriptID string `json:"script_id"`
	// PlanDescriptor is the structured Shape query this run came from. A
	// free-form script sends none and is never gated. When it is present the
	// caller must confirm the plan warning first, so an API caller cannot skip
	// the confirmation step.
	PlanDescriptor json.RawMessage `json:"plan_descriptor,omitempty"`
	PlanConfirmed  bool            `json:"plan_confirmed,omitempty"`
}

// csvFile reports whether the run writes a plain CSV instead of an Excel file.
func (b runBody) csvFile() bool {
	return strings.EqualFold(strings.TrimSpace(b.Format), "csv")
}

// textOption turns the box on the page into the way printed text is read.
func (b runBody) textOption() mongosh.TextOption {
	if b.TextHeader == nil {
		return mongosh.TextAuto
	}
	if *b.TextHeader {
		return mongosh.TextHeader
	}
	return mongosh.TextNoHeader
}

func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body runBody
	if !decodeJSON(w, r, &body) {
		return
	}
	code := strings.TrimSpace(body.Code)
	if code == "" {
		writeError(w, http.StatusBadRequest, "write or pick a script first")
		return
	}
	label := strings.TrimSpace(body.Label)
	if utf8.RuneCountInString(label) > 120 {
		writeError(w, http.StatusBadRequest, "the run label is at most 120 characters")
		return
	}
	if len(body.PlanDescriptor) > explainMaxScriptPlan {
		writeError(w, http.StatusBadRequest, "the plan descriptor is too large")
		return
	}
	if len(bytes.TrimSpace(body.PlanDescriptor)) > 0 && !bytes.Equal(bytes.TrimSpace(body.PlanDescriptor), []byte("null")) && !body.PlanConfirmed {
		raw := "check the query plan and confirm the run before exporting this Shape script"
		writeJSON(w, http.StatusConflict, withHelp(map[string]any{
			"ok": false, "error": raw, "needs_plan_confirmation": true,
		}, raw))
		return
	}
	me := viewerOf(r)
	conn, bin, ok := s.connection(body.ConnectionID)
	if !ok || !canUseConnection(me, conn) {
		writeError(w, http.StatusNotFound, "pick a connection first")
		return
	}
	if _, err := conn.URI(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.TimeoutSeconds != nil && !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can set the run timeout; it is set in Settings")
		return
	}
	timeoutSeconds, err := s.runTimeout(body.TimeoutSeconds)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if (body.Retry != nil || body.RetryDisabled) && !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can change retries; they are set in Settings and on the data source")
		return
	}
	retry := !conn.RetryDisabled && !s.retriesDisabled()
	if retry {
		if body.Retry != nil {
			retry = *body.Retry
		}
		if body.RetryDisabled {
			retry = false
		}
	}
	lim := s.jobLimits()
	jb, err := s.jobs.submit(me.Username, "run", label, conn.Name, lim)
	if err != nil {
		writeQueueError(w, err, lim)
		return
	}
	p := runParams{
		me: me, conn: conn, bin: bin, code: code, label: label,
		csvFile: body.csvFile(), textOption: body.textOption(), lim: lim,
		timeout: time.Duration(timeoutSeconds) * time.Second, retry: retry,
		scriptID: strings.TrimSpace(body.ScriptID),
	}
	s.jobs.setTimeout(jb, timeoutSeconds)
	go s.executeRun(jb, p)
	if body.Async {
		writeJSON(w, http.StatusAccepted, map[string]any{
			"ok": true, "accepted": true, "job_id": jb.ID,
		})
		return
	}
	s.jobs.waitFinished(jb)
	status, payload, _ := s.jobs.resultOf(jb)
	if payload == nil {
		status = http.StatusInternalServerError
		payload = map[string]any{"ok": false, "error": "the run ended without a result"}
	}
	writeJSON(w, status, payload)
}

// runParams is everything one run needs after the request has been checked.
type runParams struct {
	me         viewer
	conn       config.Connection
	bin        string
	uri        string
	code       string
	label      string
	csvFile    bool
	textOption mongosh.TextOption
	lim        jobLimits
	timeout    time.Duration
	retry      bool
	scriptID   string
}

// executeRun waits for its queue turn, runs mongosh, builds the file and
// stores the run. It runs in its own goroutine, so an async request can return
// the job id at once and a closed page does not stop the work.
func (s *Server) executeRun(jb *job, p runParams) {
	finalState := jobFailed
	status := http.StatusInternalServerError
	var payload map[string]any
	defer func() { s.jobs.finishWithResult(jb, finalState, status, payload) }()

	if err := s.jobs.waitForStart(jb, p.lim.maxWait); err != nil {
		if errors.Is(err, errQueueWait) {
			finalState = jobExpired
			code, message, retry := queueProblem(err, p.lim)
			status = code
			payload = map[string]any{"ok": false, "error": message, "retry_after": retry}
			return
		}
		finalState = jobCancelled
		raw := errJobCancelled.Error()
		status = http.StatusOK
		payload = withHelp(map[string]any{
			"ok":          false,
			"error":       raw,
			"job_id":      jb.ID,
			"cancelled":   true,
			"duration_ms": int64(0),
		}, raw)
		return
	}

	// The run timeout starts when the job starts running, not while it waits in
	// the queue. A closed page does not cancel it: only the timeout, an explicit
	// cancel, or a shutdown stops it.
	timeout := p.timeout
	if timeout <= 0 {
		timeout = s.timeout()
	}
	s.jobs.setTimeout(jb, int(timeout/time.Second))
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	s.jobs.setCancel(jb, cancel)
	s.jobs.setPhase(jb, "running", 0)

	started := time.Now()
	exportedRows := 0
	defer func() { s.metrics.recordExportRun(time.Since(started), exportedRows) }()
	uri, release, openErr := connect.MongoURI(ctx, p.conn, p.bin)
	if openErr != nil {
		raw := openErr.Error()
		logAuditFailure(s.audit.add(auditEntry{
			At: time.Now(), Username: p.me.Username,
			Action: "run failed", Detail: auditErrorDetail(p.conn.Name, raw),
		}))
		status = http.StatusOK
		payload = withHelp(map[string]any{
			"ok": false, "error": raw, "duration_ms": time.Since(started).Milliseconds(),
			"job_id": jb.ID, "retry_count": 0,
		}, raw)
		return
	}
	p.uri = uri
	if s.exportsStreaming() {
		finalState, status, payload, exportedRows = s.executeStreamingRun(jb, p, ctx, started)
		release()
		return
	}
	out, retryCount, runErr := s.runWithRetry(ctx, p, jb)
	release()
	if runErr != nil {
		cancelled := errors.Is(runErr, mongosh.ErrCancelled)
		if cancelled {
			finalState = jobCancelled
		}
		raw := runErr.Error()
		action := "run failed"
		if cancelled {
			action = "run cancelled"
		}
		logAuditFailure(s.audit.add(auditEntry{
			At: time.Now(), Username: p.me.Username,
			Action: action, Detail: auditErrorDetail(p.conn.Name, raw),
		}))
		status = http.StatusOK
		payload = map[string]any{
			"ok":          false,
			"error":       raw,
			"log":         logOf(out),
			"duration_ms": time.Since(started).Milliseconds(),
			"job_id":      jb.ID,
			"retry_count": retryCount,
		}
		if cancelled {
			payload["cancelled"] = true
		}
		payload = withHelp(payload, raw)
		return
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		finalState = jobCancelled
		raw := errJobCancelled.Error()
		status = http.StatusOK
		payload = withHelp(map[string]any{
			"ok":          false,
			"error":       raw,
			"job_id":      jb.ID,
			"cancelled":   true,
			"duration_ms": time.Since(started).Milliseconds(),
		}, raw)
		return
	}

	// One query must not fill the disk by accident.
	if limit := s.maxRows(); limit > 0 && len(out.Rows) > limit {
		status = http.StatusBadRequest
		payload = map[string]any{
			"ok":    false,
			"error": fmt.Sprintf("this result has %d rows and the limit is %d. Add a filter, or ask the administrator to raise the limit.", len(out.Rows), limit),
		}
		return
	}

	s.jobs.setPhase(jb, "building", len(out.Rows))
	columns := export.Columns(out.Rows, out.Columns)
	buffer := &bytes.Buffer{}
	// Excel is the default file. A CSV holds text only, so Excel guesses at
	// each value and loses the zeros of a code and the end of a long number;
	// the page writes one only when the person asks for it.
	csvFile := p.csvFile
	if csvFile {
		if err := export.Write(buffer, columns, out.Rows, false); err != nil {
			status = http.StatusInternalServerError
			payload = map[string]any{"ok": false, "error": "cannot build the CSV file: " + err.Error()}
			return
		}
	} else if err := export.WriteXLSX(buffer, columns, out.Rows); err != nil {
		status = http.StatusInternalServerError
		payload = map[string]any{"ok": false, "error": "cannot build the Excel file: " + err.Error()}
		return
	}

	label := p.label
	if label == "" {
		label = p.conn.Name
	}
	layout := defaultColumnLayout(columns)
	available := append([]string(nil), columns...)
	record := runRecord{
		ID:               newRunID(),
		Label:            label,
		Connection:       p.conn.Name,
		StartedAt:        started.UTC(),
		DurationMS:       time.Since(started).Milliseconds(),
		Rows:             len(out.Rows),
		Columns:          len(columns),
		Owner:            p.me.Username,
		Visibility:       config.SharePrivate,
		Excel:            !csvFile,
		ColumnLayout:     layout,
		AvailableColumns: available,
	}
	s.jobs.setPhase(jb, "saving", len(out.Rows))
	s.runs.setKeep(s.keepRuns())
	canonical, err := encodeRunRows(columns, out.Rows)
	if err != nil {
		status = http.StatusInternalServerError
		payload = map[string]any{"ok": false, "error": "cannot save the rows for this run: " + err.Error()}
		return
	}
	need := uint64(buffer.Len() + len(canonical) + 4096)
	if err := s.checkDiskSpace(need); err != nil {
		_ = s.runs.addFailed(record, err.Error())
		status = http.StatusInsufficientStorage
		payload = map[string]any{"ok": false, "error": err.Error(), "job_id": jb.ID, "failed": true}
		return
	}
	if err := s.runs.begin(record); err != nil {
		status = http.StatusInternalServerError
		payload = map[string]any{"ok": false, "error": "cannot save the file: " + err.Error()}
		return
	}
	if err := s.runs.addWithRows(record, buffer.Bytes(), canonical); err != nil {
		reason := "cannot save the file: " + err.Error()
		_ = s.runs.failRun(record.ID, reason)
		status = http.StatusInternalServerError
		payload = map[string]any{"ok": false, "error": reason}
		return
	}
	exportedRows = len(out.Rows)
	fileType := "xlsx"
	if csvFile {
		fileType = "csv"
	}
	logAuditFailure(s.audit.add(auditEntry{
		At: time.Now(), Username: p.me.Username, Action: "export completed", Target: record.ID,
		Detail: fmt.Sprintf("run %s on %s: %d rows, %d columns, %s file", record.ID, p.conn.Name, len(out.Rows), len(columns), fileType),
		Metadata: map[string]any{
			"run_id": record.ID, "connection": p.conn.Name,
			"script_id": p.scriptID, "script_name": label,
			"rows": len(out.Rows), "columns": len(columns),
			"file_type": fileType, "duration_ms": record.DurationMS,
			"retry_count": retryCount,
		},
	}))

	finalState = jobDone
	status = http.StatusOK
	payload = map[string]any{
		"ok":            true,
		"job_id":        jb.ID,
		"run":           record,
		"columns":       columns,
		"rows":          export.Records(out.Rows, columns, s.previewRows()),
		"row_count":     len(out.Rows),
		"log":           out.Log,
		"retry_count":   retryCount,
		"text_fallback": out.TextFallback,
		"download":      "/api/runs/" + record.ID + "/csv",
	}
}

// jobLimits reads the queue rules from the settings, with the safe default
// for any value a hand-edited file leaves empty.
func (s *Server) jobLimits() jobLimits {
	s.mu.Lock()
	defer s.mu.Unlock()
	lim := jobLimits{
		maxWorkers: s.cfg.MaxWorkers,
		queueLimit: s.cfg.QueueLimit,
		perUser:    s.cfg.MaxPerUser,
		maxWait:    time.Duration(s.cfg.MaxQueueWaitSeconds) * time.Second,
	}
	if lim.maxWorkers <= 0 {
		lim.maxWorkers = config.DefaultMaxWorkers
	}
	if lim.queueLimit <= 0 {
		lim.queueLimit = config.DefaultQueueLimit
	}
	if lim.perUser <= 0 {
		lim.perUser = config.DefaultMaxPerUser
	}
	if lim.maxWait <= 0 {
		lim.maxWait = time.Duration(config.DefaultMaxQueueWaitSeconds) * time.Second
	}
	return lim
}

// queueBusyReason tells the page that the account already has a live job, so
// the page can attach to that job without reading the error text.
const queueBusyReason = "user_busy"

// writeQueueError answers a job that cannot enter the queue or waits too long.
// Retry-After tells automation and the page when to try again; the queue state
// never blocks the caller forever.
func writeQueueError(w http.ResponseWriter, err error, lim jobLimits) {
	code, message, retry := queueProblem(err, lim)
	w.Header().Set("Retry-After", strconv.Itoa(retry))
	payload := map[string]any{"ok": false, "error": message}
	if errors.Is(err, errUserBusy) {
		payload["reason"] = queueBusyReason
	}
	writeJSON(w, code, payload)
}

// queueProblem maps a queue refusal to its HTTP status, message and retry wait.
func queueProblem(err error, lim jobLimits) (int, string, int) {
	retry := int(lim.maxWait.Seconds())
	if retry < 1 {
		retry = 5
	}
	switch {
	case errors.Is(err, errUserBusy):
		return http.StatusTooManyRequests, "you already have a job queued or running; wait for it to finish or cancel it", retry
	case errors.Is(err, errQueueFull):
		return http.StatusTooManyRequests, "the job queue is full; try again in a moment", retry
	default:
		return http.StatusServiceUnavailable, "the job waited too long in the queue; try again in a moment", retry
	}
}

// handleJobs lists the queued, running and recent finished jobs the viewer may
// see. Administrators see every account's jobs; others see their own.
func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		getOnly(w)
		return
	}
	me := viewerOf(r)
	answer := map[string]any{"jobs": s.jobs.list(me.Username, me.isAdmin())}
	if me.isAdmin() {
		lim := s.jobLimits()
		stats := s.jobs.stats()
		stats.MaxWorkers = lim.maxWorkers
		stats.QueueLimit = lim.queueLimit
		stats.PerUser = lim.perUser
		answer["stats"] = stats
	}
	writeJSON(w, http.StatusOK, answer)
}

// handleJob returns one job and, when it has finished, its saved result. The
// page polls this after an async run to show progress and take the answer.
func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		getOnly(w)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/jobs/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}
	me := viewerOf(r)
	view, status, result, finished, err := s.jobs.detail(id, me.Username, me.isAdmin())
	if err != nil {
		switch {
		case errors.Is(err, errJobNotFound):
			writeError(w, http.StatusNotFound, "no such job; it may have finished")
		case errors.Is(err, errJobForbidden):
			writeError(w, http.StatusForbidden, "you cannot see this job")
		default:
			writeError(w, http.StatusInternalServerError, "cannot read the job: "+err.Error())
		}
		return
	}
	answer := map[string]any{"ok": true, "job": view, "finished": finished}
	if finished && result != nil {
		answer["status"] = status
		answer["result"] = result
	}
	writeJSON(w, http.StatusOK, answer)
}

// handleRunCancel stops a queued or running job. The owner or an administrator
// may cancel; the audit entry records who asked and the outcome.
func (s *Server) handleRunCancel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	me := viewerOf(r)
	outcome, jb, err := s.jobs.cancel(strings.TrimSpace(body.ID), me.Username, me.isAdmin())
	if err != nil {
		switch {
		case errors.Is(err, errJobNotFound):
			writeError(w, http.StatusNotFound, "no such job; it may have finished")
		case errors.Is(err, errJobForbidden):
			writeError(w, http.StatusForbidden, "only the owner or an administrator can cancel this job")
		default:
			writeError(w, http.StatusInternalServerError, "cannot cancel the job: "+err.Error())
		}
		return
	}
	detail := jobAuditDetail(jb)
	if outcome == "cancelled" {
		detail += " (cancelled)"
	} else {
		detail += " (already finished)"
	}
	logAuditFailure(s.audit.add(auditEntry{At: time.Now(), Username: me.Username, Action: "job cancel", Detail: detail}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": outcome, "id": jb.ID})
}

// jobAuditDetail names a job without secrets or row data.
func jobAuditDetail(jb *job) string {
	if jb == nil {
		return ""
	}
	kind := jb.Kind
	if kind == "" {
		kind = "job"
	}
	label := strings.TrimSpace(jb.Label)
	if label == "" {
		label = "query"
	}
	return fmt.Sprintf("%s %q on %s by %s", kind, label, jb.Connection, jb.Owner)
}

func logOf(out *mongosh.Output) []string {
	if out == nil {
		return nil
	}
	lines := out.Log
	if len(lines) == 0 && strings.TrimSpace(out.Stderr) != "" {
		lines = append(lines, strings.Split(strings.TrimRight(out.Stderr, "\n"), "\n")...)
	}
	return lines
}

func (s *Server) handleRuns(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		getOnly(w)
		return
	}
	me := viewerOf(r)
	s.mu.Lock()
	keepDays := s.cfg.KeepDays
	s.mu.Unlock()
	_, _ = s.runs.prune(keepDays)
	runs, err := s.runs.list()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot read the run history: "+err.Error())
		return
	}
	visible := make([]runRecord, 0, len(runs))
	for _, run := range runs {
		if canSeeRun(me, run) {
			visible = append(visible, run)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": visible})
}

// handleRunsDelete prunes the history: mode "empty" drops the runs that
// exported no rows, mode "one" drops the run named by id, mode "all" clears it.
// The CSVs go with the records.
func (s *Server) handleRunsDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode string `json:"mode"`
		ID   string `json:"id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}

	var (
		removed int
		err     error
	)
	me := viewerOf(r)
	switch body.Mode {
	case "empty":
		// Everyone cleans up after themselves; an administrator cleans up after
		// everyone, which is what the screenshot-and-clean-up workflow wants.
		removed, err = s.runs.deleteMatching(func(run runRecord) bool {
			return run.Rows == 0 && canDeleteRun(me, run)
		})
	case "one":
		if !validRunID(body.ID) {
			writeError(w, http.StatusBadRequest, `say which run to delete: {"mode":"one","id":"..."}`)
			return
		}
		removed, err = s.runs.deleteMatching(func(run runRecord) bool {
			return run.ID == body.ID && canDeleteRun(me, run)
		})
	case "all":
		removed, err = s.runs.deleteMatching(func(run runRecord) bool {
			return canDeleteRun(me, run)
		})
	default:
		writeError(w, http.StatusBadRequest, `say what to delete: {"mode":"empty"}, {"mode":"one","id":"..."} or {"mode":"all"}`)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot delete the run history: "+err.Error())
		return
	}
	if removed > 0 {
		logAuditFailure(s.audit.add(auditEntry{
			At: time.Now(), Username: me.Username, Action: "history deleted",
			Detail: fmt.Sprintf("%d run(s), %s", removed, body.Mode),
		}))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": removed})
}

// handleRunFile serves /api/runs/<id>/csv: the Excel file or the CSV file of
// the run, rebuilt from the saved rows when it has a column layout.
func (s *Server) handleRunFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		getOnly(w)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/runs/")
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[1] != "csv" {
		http.NotFound(w, r)
		return
	}
	id := parts[0]
	if !validRunID(id) {
		http.NotFound(w, r)
		return
	}
	record, ok := s.runs.get(id)
	if !ok || !canSeeRun(viewerOf(r), record) {
		http.NotFound(w, r)
		return
	}
	if len(record.ColumnLayout) > 0 {
		if file, err := s.rebuildRunFile(record); err == nil {
			name := file.Name()
			defer func() {
				_ = file.Close()
				_ = os.Remove(name)
			}()
			s.auditDownload(r, record, "csv")
			w.Header().Set("Content-Type", record.contentType())
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", downloadName(record)))
			w.Header().Set("Cache-Control", "no-store")
			http.ServeContent(w, r, downloadName(record), record.StartedAt, file)
			return
		}
		// Keep the previous download working when the rebuild fails.
	}
	file, err := os.Open(s.runs.path(record))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() { _ = file.Close() }()
	s.auditDownload(r, record, "csv")

	w.Header().Set("Content-Type", record.contentType())
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", downloadName(record)))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, downloadName(record), record.StartedAt, file)
}

// auditDownload records who downloaded which run and in which file type,
// without row values or connection strings.
func (s *Server) auditDownload(r *http.Request, record runRecord, kind string) {
	if r.Method != http.MethodGet {
		return
	}
	fileType := kind
	if kind == "csv" && record.Excel {
		fileType = "xlsx"
	}
	logAuditFailure(s.audit.add(auditEntry{
		At: time.Now(), Username: viewerOf(r).Username, Action: "file downloaded", Target: record.ID,
		Detail:   fmt.Sprintf("downloaded run %s as %s", record.ID, fileType),
		Metadata: map[string]any{"run_id": record.ID, "connection": record.Connection, "file_type": fileType},
	}))
}

func downloadBase(record runRecord) string {
	label := strings.TrimSpace(record.Label)
	if label == "" {
		label = "query"
	}
	label = strings.Trim(filenamePattern.ReplaceAllString(label, "-"), "-_")
	if label == "" {
		label = "query"
	}
	return label + "-" + record.StartedAt.Format("2006-01-02-1504")
}

func downloadName(record runRecord) string {
	return downloadBase(record) + record.extension()
}

// extension and contentType describe the file of a run: the Excel file, or the
// CSV of a run saved before the page wrote Excel files.
func (record runRecord) extension() string {
	if record.Excel {
		return ".xlsx"
	}
	return ".csv"
}

func (record runRecord) contentType() string {
	if record.Excel {
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	}
	return "text/csv; charset=utf-8"
}

type settingsBody struct {
	IdleMinutes         int    `json:"idle_minutes"`
	ExplainThreshold    *int   `json:"explain_threshold"`
	KeepDays            int    `json:"keep_days"`
	KeepRuns            int    `json:"keep_runs"`
	PreviewRows         int    `json:"preview_rows"`
	SigninAttempts      int    `json:"signin_attempts"`
	SigninLockMinutes   int    `json:"signin_lock_minutes"`
	AuditDays           int    `json:"audit_days"`
	MaxRows             int    `json:"max_rows"`
	TimeoutSeconds      int    `json:"timeout_seconds"`
	MaxTimeoutSeconds   int    `json:"max_timeout_seconds"`
	RetryDisabled       *bool  `json:"retry_disabled"`
	MaxWorkers          int    `json:"max_workers"`
	QueueLimit          int    `json:"queue_limit"`
	MaxQueueWaitSeconds int    `json:"max_queue_wait_seconds"`
	MaxPerUser          int    `json:"max_per_user"`
	CompanyName         string `json:"company_name"`
	HelpEmail           string `json:"help_email"`
	WeekStart           string `json:"week_start"`

	AuditForwardEnabled   *bool   `json:"audit_forward_enabled"`
	AuditSyslogAddr       *string `json:"audit_syslog_addr"`
	AuditSyslogTLS        *bool   `json:"audit_syslog_tls"`
	AuditSyslogCAFile     *string `json:"audit_syslog_ca_file"`
	AuditSyslogCertFile   *string `json:"audit_syslog_cert_file"`
	AuditSyslogKeyFile    *string `json:"audit_syslog_key_file"`
	AuditWebhookURL       *string `json:"audit_webhook_url"`
	AuditWebhookSecret    *string `json:"audit_webhook_secret"`
	AuditWebhookAllowHTTP *bool   `json:"audit_webhook_allow_http"`
}

// handleSettingsSave stores the server-wide settings: sign-in, history, run
// limits and queue rules.
func (s *Server) handleSettingsSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if me := viewerOf(r); !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can change the settings")
		return
	}
	var body settingsBody
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.IdleMinutes < 0 || body.IdleMinutes > 1440 {
		writeError(w, http.StatusBadRequest, "the idle time is 0 to 1440 minutes; 0 turns the automatic sign-out off")
		return
	}
	if body.KeepDays < 0 || body.KeepDays > 3650 {
		writeError(w, http.StatusBadRequest, "keep the history for 0 to 3650 days; 0 keeps it all")
		return
	}
	if body.KeepRuns < 0 || body.KeepRuns > 1000 {
		writeError(w, http.StatusBadRequest, "keep 0 to 1000 runs in the history")
		return
	}
	if body.PreviewRows < 0 || body.PreviewRows > 5000 {
		writeError(w, http.StatusBadRequest, "show 0 to 5000 rows in the preview")
		return
	}
	if body.SigninAttempts < 0 || body.SigninAttempts > 100 {
		writeError(w, http.StatusBadRequest, "allow 0 to 100 failed sign-ins in the lock window; 0 turns the limit off")
		return
	}
	if body.SigninLockMinutes < 0 || body.SigninLockMinutes > 1440 {
		writeError(w, http.StatusBadRequest, "allow a lock of 0 to 1440 minutes; 0 means the default of 15")
		return
	}
	if body.AuditDays < 0 || body.AuditDays > 3650 {
		writeError(w, http.StatusBadRequest, "keep the activity log for 0 to 3650 days")
		return
	}
	if body.MaxRows < 0 || body.MaxRows > 10000000 {
		writeError(w, http.StatusBadRequest, "allow 0 to 10000000 rows in one run; 0 means no limit")
		return
	}
	if body.ExplainThreshold != nil && (*body.ExplainThreshold < 0 || *body.ExplainThreshold > config.MaxExplainThreshold) {
		writeError(w, http.StatusBadRequest, "set the plan warning threshold to 0 to 10000000 documents; 0 turns the count warning off")
		return
	}
	timeoutSeconds := body.TimeoutSeconds
	if timeoutSeconds == 0 {
		timeoutSeconds = config.DefaultTimeoutSeconds
	}
	if timeoutSeconds < 1 || timeoutSeconds > 3600 {
		writeError(w, http.StatusBadRequest, "allow a run timeout of 1 to 3600 seconds")
		return
	}
	maxTimeoutSeconds := body.MaxTimeoutSeconds
	if maxTimeoutSeconds == 0 {
		maxTimeoutSeconds = config.DefaultMaxTimeoutSeconds
	}
	if maxTimeoutSeconds < 1 || maxTimeoutSeconds > 3600 || maxTimeoutSeconds < timeoutSeconds {
		writeError(w, http.StatusBadRequest, "allow a maximum run timeout of "+strconv.Itoa(timeoutSeconds)+" to 3600 seconds")
		return
	}
	maxWorkers, queueLimit := body.MaxWorkers, body.QueueLimit
	maxQueueWait, maxPerUser := body.MaxQueueWaitSeconds, body.MaxPerUser
	if maxWorkers == 0 {
		maxWorkers = config.DefaultMaxWorkers
	}
	if queueLimit == 0 {
		queueLimit = config.DefaultQueueLimit
	}
	if maxQueueWait == 0 {
		maxQueueWait = config.DefaultMaxQueueWaitSeconds
	}
	if maxPerUser == 0 {
		maxPerUser = config.DefaultMaxPerUser
	}
	if maxWorkers < 1 || maxWorkers > 16 {
		writeError(w, http.StatusBadRequest, "allow 1 to 16 workers that run jobs at the same time")
		return
	}
	if queueLimit < 1 || queueLimit > 100 {
		writeError(w, http.StatusBadRequest, "allow 1 to 100 jobs waiting in the queue")
		return
	}
	if maxQueueWait < 1 || maxQueueWait > 600 {
		writeError(w, http.StatusBadRequest, "allow a queue wait of 1 to 600 seconds")
		return
	}
	if maxPerUser < 1 || maxPerUser > 16 {
		writeError(w, http.StatusBadRequest, "allow 1 to 16 queued or running jobs per account")
		return
	}
	s.mu.Lock()
	forward := forwardSettingsFromConfig(s.cfg)
	s.mu.Unlock()
	if body.AuditForwardEnabled != nil {
		forward.Enabled = *body.AuditForwardEnabled
	}
	if body.AuditSyslogAddr != nil {
		forward.SyslogAddr = strings.TrimSpace(*body.AuditSyslogAddr)
	}
	if body.AuditSyslogTLS != nil {
		forward.SyslogTLS = *body.AuditSyslogTLS
	}
	if body.AuditSyslogCAFile != nil {
		forward.SyslogCAFile = strings.TrimSpace(*body.AuditSyslogCAFile)
	}
	if body.AuditSyslogCertFile != nil {
		forward.SyslogCertFile = strings.TrimSpace(*body.AuditSyslogCertFile)
	}
	if body.AuditSyslogKeyFile != nil {
		forward.SyslogKeyFile = strings.TrimSpace(*body.AuditSyslogKeyFile)
	}
	if body.AuditWebhookURL != nil {
		forward.WebhookURL = strings.TrimSpace(*body.AuditWebhookURL)
	}
	if body.AuditWebhookSecret != nil {
		forward.WebhookSecret = strings.TrimSpace(*body.AuditWebhookSecret)
	}
	if body.AuditWebhookAllowHTTP != nil {
		forward.WebhookAllowHTTP = *body.AuditWebhookAllowHTTP
	}
	if forward.SyslogTLS && strings.HasPrefix(forward.SyslogAddr, "udp://") {
		writeError(w, http.StatusBadRequest, "syslog TLS needs a TCP address, not udp://")
		return
	}
	if err := validateForwardSettings(forward); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	companyName := strings.TrimSpace(body.CompanyName)
	if utf8.RuneCountInString(companyName) > 60 {
		writeError(w, http.StatusBadRequest, "the company name is at most 60 characters")
		return
	}
	helpEmail := strings.TrimSpace(body.HelpEmail)
	if utf8.RuneCountInString(helpEmail) > 120 || (helpEmail != "" && !validHelpEmail(helpEmail)) {
		writeError(w, http.StatusBadRequest, "give a help address with an @ in it, or leave it empty")
		return
	}
	weekStart := strings.ToLower(strings.TrimSpace(body.WeekStart))
	if weekStart == "" {
		weekStart = config.DefaultWeekStart
	}
	if !config.ValidWeekStart(weekStart) {
		writeError(w, http.StatusBadRequest, "pick Monday, Sunday, or Saturday as the start of the week")
		return
	}
	me := viewerOf(r)

	s.mu.Lock()
	s.cfg.IdleMinutes = body.IdleMinutes
	s.cfg.KeepDays = body.KeepDays
	s.cfg.KeepRuns = body.KeepRuns
	s.cfg.PreviewRows = body.PreviewRows
	s.cfg.SigninAttempts = body.SigninAttempts
	signinLockMinutes := body.SigninLockMinutes
	if signinLockMinutes <= 0 {
		signinLockMinutes = config.DefaultSigninLockMinutes
	}
	s.cfg.SigninLockMinutes = signinLockMinutes
	s.cfg.AuditDays = body.AuditDays
	s.cfg.MaxRows = body.MaxRows
	if body.ExplainThreshold != nil {
		s.cfg.ExplainThreshold = *body.ExplainThreshold
	}
	s.cfg.TimeoutSeconds = timeoutSeconds
	s.cfg.MaxTimeoutSeconds = maxTimeoutSeconds
	if body.RetryDisabled != nil {
		s.cfg.RetryDisabled = *body.RetryDisabled
	}
	s.cfg.MaxWorkers = maxWorkers
	s.cfg.QueueLimit = queueLimit
	s.cfg.MaxQueueWaitSeconds = maxQueueWait
	s.cfg.MaxPerUser = maxPerUser
	s.cfg.CompanyName = companyName
	s.cfg.HelpEmail = helpEmail
	s.cfg.WeekStart = weekStart
	s.cfg.AuditForwardEnabled = forward.Enabled
	s.cfg.AuditSyslogAddr = forward.SyslogAddr
	s.cfg.AuditSyslogTLS = forward.SyslogTLS
	s.cfg.AuditSyslogCAFile = forward.SyslogCAFile
	s.cfg.AuditSyslogCertFile = forward.SyslogCertFile
	s.cfg.AuditSyslogKeyFile = forward.SyslogKeyFile
	s.cfg.AuditWebhookURL = forward.WebhookURL
	s.cfg.AuditWebhookSecret = forward.WebhookSecret
	s.cfg.AuditWebhookAllowHTTP = forward.WebhookAllowHTTP
	err := s.cfg.Save()
	idleMinutes, keepDays := s.cfg.IdleMinutes, s.cfg.KeepDays
	keepRuns, previewRows := s.cfg.KeepRuns, s.cfg.PreviewRows
	signinAttempts, signinLockMinutes, auditDays := s.cfg.SigninAttempts, s.cfg.SigninLockMinutes, s.cfg.AuditDays
	maxRows, company := s.cfg.MaxRows, s.cfg.CompanyName
	explainThreshold := s.cfg.ExplainThreshold
	timeoutSeconds = s.cfg.TimeoutSeconds
	maxTimeoutSeconds = s.cfg.MaxTimeoutSeconds
	retryDisabled := s.cfg.RetryDisabled
	maxWorkers, queueLimit = s.cfg.MaxWorkers, s.cfg.QueueLimit
	maxQueueWait, maxPerUser = s.cfg.MaxQueueWaitSeconds, s.cfg.MaxPerUser
	weekStart = config.NormalizeWeekStart(s.cfg.WeekStart)
	s.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the config: "+err.Error())
		return
	}
	s.attempts.setWindow(time.Duration(signinLockMinutes) * time.Minute)
	if s.forwarder != nil {
		s.forwarder.Update(forward)
	}
	_ = s.audit.add(auditEntry{At: time.Now(), Username: me.Username, Action: "settings saved", Target: "settings", Detail: "sign-in, history, queue, retry, date and audit forwarding rules"})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                     true,
		"idle_minutes":           idleMinutes,
		"keep_days":              keepDays,
		"keep_runs":              keepRuns,
		"preview_rows":           previewRows,
		"signin_attempts":        signinAttempts,
		"signin_lock_minutes":    signinLockMinutes,
		"audit_days":             auditDays,
		"max_rows":               maxRows,
		"timeout_seconds":        timeoutSeconds,
		"max_timeout_seconds":    maxTimeoutSeconds,
		"retry_disabled":         retryDisabled,
		"max_workers":            maxWorkers,
		"queue_limit":            queueLimit,
		"max_queue_wait_seconds": maxQueueWait,
		"max_per_user":           maxPerUser,
		"company_name":           company,
		"week_start":             weekStart,
		"explain_threshold":      explainThreshold,
	})
}

// handleAudit lists the activity log for an administrator.
func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		getOnly(w)
		return
	}
	if me := viewerOf(r); !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can read the activity log")
		return
	}
	s.mu.Lock()
	days := s.cfg.AuditDays
	s.mu.Unlock()
	entries := s.audit.entries(days)
	chain := VerifyAuditFile(s.audit.path)
	var forwarding auditForwardStats
	if s.forwarder != nil {
		forwarding = s.forwarder.Stats()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"entries": entries, "chain": chain, "forwarding": forwarding,
	})
}

// handleAuditForwardTest sends one test event to the configured syslog or
// webhook target. It never changes the local chain.
func (s *Server) handleAuditForwardTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	me := viewerOf(r)
	if !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can test audit forwarding")
		return
	}
	if r.ContentLength != 0 {
		var body struct{}
		if !decodeJSON(w, r, &body) {
			return
		}
	}
	if s.forwarder == nil {
		writeError(w, http.StatusBadRequest, "audit forwarding is not available")
		return
	}
	if err := s.forwarder.testDelivery(r.Context(), me.Username); err != nil {
		writeError(w, http.StatusBadGateway, "cannot send the test event: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sent": "audit forwarding test"})
}

// handleAuditCSV downloads the activity log shown on the page, as one CSV file.
// It reads the same entries, newest first, with the same day rule, so the file
// cannot miss a line or include a line the page has already dropped.
func (s *Server) handleAuditCSV(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		getOnly(w)
		return
	}
	if me := viewerOf(r); !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can export the activity log")
		return
	}
	s.mu.Lock()
	days := s.cfg.AuditDays
	s.mu.Unlock()

	var body bytes.Buffer
	writer := csv.NewWriter(&body)
	if err := writer.Write([]string{"When", "Who", "What", "Detail", "Seq", "Target", "Prev hash", "Hash"}); err != nil {
		writeError(w, http.StatusInternalServerError, "cannot make the CSV file: "+err.Error())
		return
	}
	for _, entry := range s.audit.entries(days) {
		when := ""
		if !entry.At.IsZero() {
			when = entry.At.Format(time.RFC3339)
		}
		target := entry.Target
		if target == "" {
			target = entry.Detail
		}
		if err := writer.Write([]string{when, entry.Username, entry.Action, entry.Detail, strconv.FormatUint(entry.Seq, 10), target, entry.PrevHash, entry.Hash}); err != nil {
			writeError(w, http.StatusInternalServerError, "cannot make the CSV file: "+err.Error())
			return
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		writeError(w, http.StatusInternalServerError, "cannot make the CSV file: "+err.Error())
		return
	}

	name := "activity-" + time.Now().Format("2006-01-02-150405") + ".csv"
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body.Bytes())
}

// handleUsersCSV downloads the accounts shown on the Users page, as one CSV
// file in the same order. It never holds a password or its hash, only whether
// a password is set. Only an administrator may take it, the same rule as
// reading the Users page.
func (s *Server) handleUsersCSV(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		getOnly(w)
		return
	}
	if me := viewerOf(r); !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can export the users")
		return
	}
	s.mu.Lock()
	users := append([]config.User(nil), s.cfg.Users...)
	signinAttempts := s.cfg.SigninAttempts
	s.mu.Unlock()

	var body bytes.Buffer
	writer := csv.NewWriter(&body)
	head := []string{"User", "Type", "Group", "Created", "Password", "Active", "Locked", "Locked until"}
	if err := writer.Write(head); err != nil {
		writeError(w, http.StatusInternalServerError, "cannot make the CSV file: "+err.Error())
		return
	}
	for _, user := range users {
		kind := "Standard user"
		if user.Role == "admin" {
			kind = "Administrator"
		}
		password := "set"
		if user.MustChange {
			password = "must be changed"
		}
		if user.PasswordHash == "" {
			password = "none"
		}
		active := "no"
		if !user.Disabled {
			active = "yes"
		}
		locked := ""
		until := ""
		if s.attempts.userLocked(user.Username, signinAttempts) {
			locked = "Locked (timed)"
			until = stamp(lockedUntilTime(s.attempts, user.Username, signinAttempts))
		} else if s.attempts.userWaitsFrom(user.Username, signinAttempts) {
			locked = "Computer wait"
		}
		row := []string{
			user.Username,
			kind,
			strings.Join(user.Groups, ", "),
			stamp(user.CreatedAt),
			password,
			active,
			locked,
			until,
		}
		if err := writer.Write(row); err != nil {
			writeError(w, http.StatusInternalServerError, "cannot make the CSV file: "+err.Error())
			return
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		writeError(w, http.StatusInternalServerError, "cannot make the CSV file: "+err.Error())
		return
	}

	name := "users-" + time.Now().Format("2006-01-02-150405") + ".csv"
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body.Bytes())
}

// handleAuditClear empties the activity log.
func (s *Server) handleAuditClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	me := viewerOf(r)
	if !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can clear the activity log")
		return
	}
	if err := s.audit.clear(); err != nil {
		writeError(w, http.StatusInternalServerError, "cannot clear the activity log: "+err.Error())
		return
	}
	if err := s.audit.add(auditEntry{
		At: time.Now(), Username: me.Username, Action: "activity log cleared",
		Target: "activity log", Detail: "earlier entries were removed; a signed checkpoint keeps the chain verifiable",
		Metadata: map[string]any{"cleared": true},
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "the activity log was cleared but its checkpoint entry could not be written: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleBackup copies config.json to a dated file beside it, so the passwords and
// the accounts can be kept after a bad change. An optional passphrase writes an
// AES-256-GCM encrypted backup instead of a plain config file.
func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	me := viewerOf(r)
	if !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can make a backup")
		return
	}
	passphrase := ""
	if r.ContentLength != 0 {
		var body struct {
			Passphrase string `json:"passphrase"`
		}
		if !decodeJSON(w, r, &body) {
			return
		}
		passphrase = body.Passphrase
	}
	dir, err := config.Dir()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	source := filepath.Join(dir, "config.json")
	data, err := os.ReadFile(source)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot read the config: "+err.Error())
		return
	}
	backupDir := filepath.Join(dir, "backups")
	if err2 := os.MkdirAll(backupDir, 0o700); err2 != nil {
		writeError(w, http.StatusInternalServerError, "cannot make the backup folder: "+err2.Error())
		return
	}
	// The copy holds the data source passwords sealed, so the key goes with it:
	// the backups folder then opens on another server as well. The key is
	// written first, so a failure leaves no half backup behind.
	keyPath, err := config.CopyKeyTo(source, backupDir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot copy the key beside the backup: "+err.Error())
		return
	}
	encrypted := strings.TrimSpace(passphrase) != ""
	name := "config-" + time.Now().Format("20060102-150405") + ".json"
	if encrypted {
		data, err = encryptBackup(data, passphrase)
		if err != nil {
			writeError(w, http.StatusBadRequest, "cannot encrypt the backup: "+err.Error())
			return
		}
		name += ".enc"
	}
	target := filepath.Join(backupDir, name)
	if err2 := os.WriteFile(target, data, 0o600); err2 != nil {
		writeError(w, http.StatusInternalServerError, "cannot write the backup: "+err2.Error())
		return
	}
	// The page gets the file's own time, the same time /api/state reads, so
	// the answer and the state cannot differ across a second boundary.
	info, err := os.Stat(target)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot read the backup: "+err.Error())
		return
	}
	detail := target
	if keyPath != "" {
		detail += " with " + filepath.Base(keyPath)
	}
	logAuditFailure(s.audit.add(auditEntry{At: time.Now(), Username: me.Username, Action: "backup made", Detail: detail}))
	answer := map[string]any{"ok": true, "path": target, "at": stamp(info.ModTime()), "encrypted": encrypted}
	if keyPath != "" {
		answer["key"] = keyPath
	}
	writeJSON(w, http.StatusOK, answer)
}

// backupFile is one saved copy of the config: its name in the backups folder
// and when it was made.
type backupFile struct {
	name      string
	at        time.Time
	encrypted bool
}

// listBackups lists the saved config copies, newest first. Only files with
// the backup name count, and a name that is not a real backup name is never
// listed, so the page can only offer what a restore will take. A folder that
// cannot be read lists nothing.
func listBackups() []backupFile {
	dir, err := config.Dir()
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(dir, "backups"))
	if err != nil {
		return nil
	}
	out := []backupFile{}
	for _, entry := range entries {
		if entry.IsDir() || !validBackupName(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		out = append(out, backupFile{name: entry.Name(), at: info.ModTime(), encrypted: strings.HasSuffix(entry.Name(), ".enc")})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at.After(out[j].at) })
	return out
}

// validBackupName says whether name is exactly a backup file name. It takes
// no path, so a name from the page cannot step outside the backups folder.
func validBackupName(name string) bool {
	if filepath.Base(name) != name || !strings.HasPrefix(name, "config-") {
		return false
	}
	base := name
	switch {
	case strings.HasSuffix(base, ".json.enc"):
		base = strings.TrimSuffix(base, ".json.enc")
	case strings.HasSuffix(base, ".json"):
		base = strings.TrimSuffix(base, ".json")
	default:
		return false
	}
	_, err := time.Parse(backupNameTime, strings.TrimPrefix(base, "config-"))
	return err == nil
}

// backupNameTime is the stamp inside a backup file name.
const backupNameTime = "20060102-150405"

type backupRestoreBody struct {
	Name       string `json:"name"`
	Passphrase string `json:"passphrase"`
}

// handleBackupRestore puts a saved copy back as the config. It is the harsh
// twin of the backup: accounts, data sources and settings all return to that
// moment, so the current config is copied first and is itself restorable.
// The copy is read and checked as JSON before anything changes, and the
// swap is the config's own save, an atomic rename. A backup that does not
// parse changes nothing. Only an administrator may restore, the same rule
// as making a backup.
func (s *Server) handleBackupRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	me := viewerOf(r)
	if !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can restore a backup")
		return
	}
	var body backupRestoreBody
	if !decodeJSON(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.Name)
	if !validBackupName(name) {
		writeError(w, http.StatusBadRequest, "pick a backup from the list")
		return
	}

	dir, err := config.Dir()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	path := filepath.Join(dir, "backups", name)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "that backup is not there any more")
			return
		}
		writeError(w, http.StatusInternalServerError, "cannot read the backup: "+err.Error())
		return
	}
	if strings.HasSuffix(name, ".enc") {
		if strings.TrimSpace(body.Passphrase) == "" {
			writeError(w, http.StatusBadRequest, "this backup is encrypted; enter its passphrase")
			return
		}
		plain, decErr := decryptBackup(data, body.Passphrase)
		if decErr != nil {
			writeError(w, http.StatusBadRequest, "cannot open this encrypted backup: "+decErr.Error())
			return
		}
		data = plain
	}
	// The copy must be a config before it may replace the live one. Parsing
	// proves the shape; LoadData below proves the rest, before the swap.
	var probe json.RawMessage
	if unmarshalErr := json.Unmarshal(data, &probe); unmarshalErr != nil || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		writeError(w, http.StatusBadRequest, "that backup is not a config file; nothing was restored")
		return
	}
	backupPath := filepath.Join(dir, "config.json")
	restored, err := config.LoadData(data, path)
	if err != nil {
		writeError(w, http.StatusBadRequest, "that backup is not a config file; nothing was restored")
		return
	}
	// A restored config must still hold an administrator. EnsureAdmin makes
	// the built-in one only when there is none at all; the check below then
	// still applies to what it made. hasAdmin looks at the loaded users.
	// EnsureAdmin wrote an account into the loaded copy only; the live file
	// gets it when the copy is saved as the live config below.
	_, _ = restored.EnsureAdmin()
	hasAdmin := false
	for _, user := range restored.Users {
		if user.Role == config.RoleAdmin {
			hasAdmin = true
			break
		}
	}
	if !hasAdmin {
		writeError(w, http.StatusBadRequest, "that backup has no administrator account; nothing was restored")
		return
	}

	// Keep the config that is live now, with the same naming, so a restore
	// can be undone by restoring again. The name must be fresh: taking a new
	// backup and restoring it within the same second would otherwise write
	// over that backup instead of keeping a second copy.
	backupDir := filepath.Join(dir, "backups")
	if err2 := os.MkdirAll(backupDir, 0o700); err2 != nil {
		writeError(w, http.StatusInternalServerError, "cannot make the backup folder: "+err2.Error())
		return
	}
	current, err := os.ReadFile(backupPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot read the config: "+err.Error())
		return
	}
	safetyName := "config-" + time.Now().Format(backupNameTime) + ".json"
	for {
		_, err := os.Stat(filepath.Join(backupDir, safetyName))
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "cannot keep the current config before the restore: "+err.Error())
			return
		}
		time.Sleep(1100 * time.Millisecond)
		safetyName = "config-" + time.Now().Format(backupNameTime) + ".json"
	}
	if err := os.WriteFile(filepath.Join(backupDir, safetyName), current, 0o600); err != nil {
		writeError(w, http.StatusInternalServerError, "cannot keep the current config before the restore: "+err.Error())
		return
	}

	// The swap. The loaded copy remembers the backup file, so point its Save
	// at the live config first. The server then works from the copy, and its
	// own save there is the same atomic rename every other save uses. The
	// window is held so no other save can read the old config midway.
	restored.SetPath(backupPath)
	s.mu.Lock()
	previous := s.cfg
	s.cfg = restored
	if err := s.cfg.Save(); err != nil {
		// The disk still holds the old config, so the server keeps working from
		// that one instead of from a copy that was never saved.
		s.cfg = previous
		s.mu.Unlock()
		writeError(w, http.StatusInternalServerError, "cannot write the restored config: "+err.Error())
		return
	}
	s.mu.Unlock()

	// The restored config brings its own sign-in rules and accounts. Locks
	// said nothing about who may sign in, so they stand; the window follows
	// the restored setting. Every signed-in browser holds a session for an
	// account list that may no longer exist, so all sessions end. The admin
	// who restored signs in again with the restored password.
	lockMinutes := restored.SigninLockMinutes
	if lockMinutes <= 0 {
		lockMinutes = config.DefaultSigninLockMinutes
	}
	s.attempts.setWindow(time.Duration(lockMinutes) * time.Minute)
	s.endAllSessions()
	detail := name
	if strings.HasSuffix(name, ".enc") {
		detail += " (encrypted)"
	}
	logAuditFailure(s.audit.add(auditEntry{At: time.Now(), Username: me.Username, Action: "backup restored", Detail: detail}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name, "kept": safetyName})
}

// endAllSessions ends every signed-in browser. Used when the account list
// itself changes under them, as a restore does.
func (s *Server) endAllSessions() {
	s.sessionMu.Lock()
	s.sessions = map[string]session{}
	s.sessionMu.Unlock()
}

// latestBackupTime is when the newest config copy was made, from the backup
// files themselves, so the date stays true after a restart and needs no stored
// setting. It is the zero time when no backup exists or the folder cannot be
// read. Only files with the backup name count, so an unrelated file in the
// folder does not move the date.
func latestBackupTime() time.Time {
	dir, err := config.Dir()
	if err != nil {
		return time.Time{}
	}
	entries, err := os.ReadDir(filepath.Join(dir, "backups"))
	if err != nil {
		return time.Time{}
	}
	latest := time.Time{}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !validBackupName(name) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	return latest
}

func (s *Server) connection(id string) (config.Connection, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	conn, ok := s.cfg.FindConnection(id)
	return conn, s.cfg.MongoshBin, ok
}

// keepRuns is how many runs the history holds.
func (s *Server) keepRuns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	runs := s.cfg.KeepRuns
	if runs <= 0 {
		runs = config.DefaultKeepRuns
	}
	return runs
}

// previewRows is how many rows the page shows under a run.
func (s *Server) previewRows() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := s.cfg.PreviewRows
	if rows <= 0 {
		rows = config.DefaultPreviewRows
	}
	return rows
}

// maxRows is the row limit for one run; 0 means no limit.
func (s *Server) maxRows() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.MaxRows
}

// signinAttempts is how many failed sign-ins one address may make in the
// lock window; 0 turns the rule off.
func (s *Server) signinAttempts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.SigninAttempts
}

// lockMinutes is how long a lock lasts, in minutes, for the sign-in message
// and the page. A value of 0 or less in an old config falls back to the
// default, the same value normalize gives a loaded config.
func (s *Server) lockMinutes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.SigninLockMinutes <= 0 {
		return config.DefaultSigninLockMinutes
	}
	return s.cfg.SigninLockMinutes
}

func (s *Server) timeout() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	seconds := s.cfg.TimeoutSeconds
	if seconds <= 0 {
		seconds = config.DefaultTimeoutSeconds
	}
	return time.Duration(seconds) * time.Second
}

// runTimeout validates an optional per-run timeout against the configured cap.
func (s *Server) runTimeout(requested *int) (int, error) {
	s.mu.Lock()
	def := s.cfg.TimeoutSeconds
	max := s.cfg.MaxTimeoutSeconds
	s.mu.Unlock()
	if def <= 0 {
		def = config.DefaultTimeoutSeconds
	}
	if max <= 0 || max > 3600 {
		max = config.DefaultMaxTimeoutSeconds
	}
	if requested == nil {
		if def > max {
			return max, nil
		}
		return def, nil
	}
	if *requested < 1 || *requested > max {
		return 0, fmt.Errorf("the run timeout must be from 1 to %d seconds", max)
	}
	return *requested, nil
}

// retriesDisabled reports whether an administrator turned automatic retries
// off for the whole server.
func (s *Server) retriesDisabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.RetryDisabled
}

// checkDiskSpace refuses an export when the free space left after writing it
// would be below the reserve. If free space cannot be read, the run continues.
func (s *Server) checkDiskSpace(need uint64) error {
	if s.freeSpace == nil {
		return nil
	}
	free, err := s.freeSpace(s.dataDir)
	if err != nil {
		return nil
	}
	const reserve = 4 << 20
	if free < need+reserve {
		return diskError(need+reserve, free)
	}
	return nil
}

// weekStart is the first day of a UTC week in Shape summary date groups.
func (s *Server) weekStart() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return config.NormalizeWeekStart(s.cfg.WeekStart)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return false
	}
	// A JSON body is read only when the caller labels it as JSON. A form on
	// another site can send text/plain with no check from the browser, so that
	// label is refused like any other.
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !strings.EqualFold(mediaType, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "the request must use Content-Type: application/json")
		return false
	}
	defer func() { _ = r.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes))
	if err != nil {
		log.Printf("bad request from %s: %v", remoteHost(r), err)
		writeError(w, http.StatusBadRequest, "bad request")
		return false
	}
	trimmed := bytes.TrimSpace(data)
	// An empty body and the JSON value null are not a request: decoding null into
	// a struct would silently leave every field empty and look like a valid one.
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		writeError(w, http.StatusBadRequest, "bad request")
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	if err := decoder.Decode(into); err != nil {
		// The detail stays on the server: the caller gets a short answer that
		// does not name the language or the library that read the request.
		log.Printf("bad request from %s: %v", remoteHost(r), err)
		writeError(w, http.StatusBadRequest, "bad request")
		return false
	}
	// One request is one JSON value. A second value after it is refused, so
	// two ends of this code cannot read the same bytes in two ways.
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "the request must hold one JSON value")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		http.Error(w, "cannot encode the answer", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": message})
}

// writeFieldProblem answers a connection save that failed a form check. Field
// tells the page which box to focus; Part names the failing part.
func writeFieldProblem(w http.ResponseWriter, problem *config.ConnectionProblem) {
	writeJSON(w, http.StatusBadRequest, map[string]any{
		"ok": false, "error": problem.Message,
		"field": problem.Field, "part": problem.Part,
	})
}

// withHelp adds the abstract error kind, title and remedy to a response that
// already carries the raw error.
func withHelp(payload map[string]any, raw string) map[string]any {
	help := errhelp.Explain(raw)
	payload["error_kind"] = help.Kind
	payload["error_title"] = help.Title
	payload["remedy"] = help.Remedy
	return payload
}

func problemPayload(raw string) map[string]any {
	return withHelp(map[string]any{"ok": false, "error": raw}, raw)
}

// auditErrorDetail keeps the raw error in the activity log without a password
// from a connection string.
func auditErrorDetail(name, raw string) string {
	raw = mongosh.Redact(raw)
	if strings.TrimSpace(name) == "" {
		return raw
	}
	return name + ": " + raw
}

// saveTestProblem maps an error kind from the save-time test back to the form
// box and the part of the connection the page should point at.
func saveTestProblem(kind string, uriMode bool) (string, string) {
	if uriMode {
		switch kind {
		case errhelp.KindAuthentication, errhelp.KindNotAuthorized:
			return "uri", "Connection string (login)"
		case errhelp.KindTLS:
			return "uri", "Connection string (TLS)"
		case errhelp.KindNetwork, errhelp.KindTimeout:
			return "uri", "Connection string (host/port)"
		default:
			return "uri", "Connection string"
		}
	}
	switch kind {
	case errhelp.KindAuthentication:
		return "password", "User / password / auth database"
	case errhelp.KindNotAuthorized:
		return "username", "User / permissions"
	case errhelp.KindTLS:
		return "options", "Extra options (TLS)"
	case errhelp.KindNetwork, errhelp.KindTimeout:
		return "host", "Host / port"
	default:
		return "host", "Host / port"
	}
}

func methodNotAllowed(w http.ResponseWriter) {
	writeError(w, http.StatusMethodNotAllowed, "this endpoint only takes POST")
}

// getOnly answers a read endpoint called with any other method.
func getOnly(w http.ResponseWriter) {
	writeError(w, http.StatusMethodNotAllowed, "this endpoint only takes GET")
}

// validHelpEmail says whether a help address can go into the mailto link on the
// sign-in page: one @ with text on both sides, and no spaces or markup.
func validHelpEmail(email string) bool {
	if strings.ContainsAny(email, " \t\r\n<>\"'") {
		return false
	}
	at := strings.IndexByte(email, '@')
	return at > 0 && at == strings.LastIndexByte(email, '@') && at < len(email)-1
}

var runIDPattern = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{4}$`)

func newRunID() string {
	now := time.Now().UTC()
	return fmt.Sprintf("%s-%s", now.Format("20060102-150405"), config.NewID()[:4])
}

func validRunID(id string) bool { return runIDPattern.MatchString(id) }

var filenamePattern = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
