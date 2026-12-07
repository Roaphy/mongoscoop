// Package web is the browser part: a small HTTP server on loopback that lets a
// non-technical user pick a connection, paste a script and download the result
// as a CSV.
package web

import (
	"bytes"
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Roaphy/mongoscoop/internal/auth"
	"github.com/Roaphy/mongoscoop/internal/config"
	"github.com/Roaphy/mongoscoop/internal/export"
	"github.com/Roaphy/mongoscoop/internal/mongosh"
)

//go:embed assets
var assetsFS embed.FS

const (
	previewRows  = 200
	maxBodyBytes = 8 << 20

	// A probe is the Test button or the database list. mongosh's own server
	// selection can spend 30s on a bad host, so give it room to report the
	// address it tried instead of killing it with a vague time-limit error.
	probeTimeout = 45 * time.Second

	appName = "mongoscoop"

	// The first sign-in on a fresh install. The page forces a password change
	// before anything else can be used.
	DefaultUsername = "admin"
	DefaultPassword = "admin"
)

// Server holds the state the handlers share.
type Server struct {
	mu      sync.Mutex
	cfg     *config.Config
	token   string
	version string
	runs    *runStore
	busy    chan struct{}

	// authMu guards the password as it can change while the server runs.
	authMu       sync.RWMutex
	passwordHash string
	mustChange   bool
	verified     map[string]struct{}
}

// New builds the server. token is a one-off plaintext password; when it is
// empty, the salted hash saved by `mongoscoop passwd` is used, and a fresh
// config starts on admin / admin with a required password change.
func New(cfg *config.Config, token, version string) (*Server, error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	hash := strings.TrimSpace(cfg.PasswordHash)
	return &Server{
		cfg:          cfg,
		token:        token,
		passwordHash: hash,
		mustChange:   strings.TrimSpace(token) == "" && hash == "",
		version:      version,
		runs:         &runStore{dir: filepath.Join(dir, "runs")},
		busy:         make(chan struct{}, 1),
		verified:     map[string]struct{}{},
	}, nil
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
	mux.Handle("/assets/", http.StripPrefix("/assets/", cacheable(files)))

	mux.HandleFunc("/api/state", s.handleState)
	mux.HandleFunc("/api/password", s.handlePasswordChange)
	mux.HandleFunc("/api/connection", s.handleConnectionSave)
	mux.HandleFunc("/api/connection/delete", s.handleConnectionDelete)
	mux.HandleFunc("/api/connection/test", s.handleConnectionTest)
	mux.HandleFunc("/api/connection/databases", s.handleDatabases)
	mux.HandleFunc("/api/script", s.handleScriptSave)
	mux.HandleFunc("/api/script/delete", s.handleScriptDelete)
	mux.HandleFunc("/api/run", s.handleRun)
	mux.HandleFunc("/api/runs", s.handleRuns)
	mux.HandleFunc("/api/runs/delete", s.handleRunsDelete)
	mux.HandleFunc("/api/runs/", s.handleRunFile)

	return s.guard(mux)
}

func cacheable(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

// guard is the login, the first-sign-in password change and the cross-origin
// check. The default admin / admin login is accepted so a fresh install can be
// reached, but only the password page works until that password is replaced.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")

		if !s.authorized(r) {
			w.Header().Set("WWW-Authenticate", `Basic realm="`+appName+`"`)
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if s.mustChangePassword() && !passwordChangeAllowed(r) {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"ok":                   false,
				"error":                "change the default password before using the tool",
				"must_change_password": true,
			})
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			writeError(w, http.StatusForbidden, "cross-origin request refused")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// passwordChangeAllowed is the small surface a first sign-in can reach until
// the default admin password has been replaced.
func passwordChangeAllowed(r *http.Request) bool {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/":
		return true
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/assets/"):
		return true
	case r.Method == http.MethodGet && r.URL.Path == "/api/state":
		return true
	case r.Method == http.MethodPost && r.URL.Path == "/api/password":
		return true
	default:
		return false
	}
}

func (s *Server) authorized(r *http.Request) bool {
	username, password, ok := r.BasicAuth()
	if !ok || !strings.EqualFold(username, DefaultUsername) {
		return false
	}
	if s.token != "" {
		return subtle.ConstantTimeCompare([]byte(password), []byte(s.token)) == 1
	}
	s.authMu.RLock()
	hash := s.passwordHash
	s.authMu.RUnlock()
	if hash == "" {
		return subtle.ConstantTimeCompare([]byte(password), []byte(DefaultPassword)) == 1
	}
	// A page load asks for several assets with the same credentials. The KDF is
	// deliberately slow, so remember a password once it has been verified
	// instead of paying that cost on every request.
	key := auth.CacheKey(password)
	s.authMu.RLock()
	_, seen := s.verified[key]
	s.authMu.RUnlock()
	if seen {
		return true
	}
	if !auth.Verify(hash, password) {
		return false
	}
	s.authMu.Lock()
	if s.verified == nil {
		s.verified = map[string]struct{}{}
	}
	s.verified[key] = struct{}{}
	s.authMu.Unlock()
	return true
}

func (s *Server) mustChangePassword() bool {
	s.authMu.RLock()
	defer s.authMu.RUnlock()
	return s.mustChange
}

// sameOrigin refuses a form posted by another site to this port. A request with
// no Origin header (curl, the CLI) has no browser session to abuse.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(parsed.Host, r.Host)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	page, err := assetsFS.ReadFile("assets/index.html")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the page is missing from this build")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(page)
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	connections := make([]map[string]any, 0, len(s.cfg.Connections))
	for _, conn := range s.cfg.Connections {
		connections = append(connections, map[string]any{
			"id":            conn.ID,
			"name":          conn.Name,
			"host":          conn.Host,
			"port":          conn.Port,
			"database":      conn.Database,
			"auth_database": conn.AuthDatabase,
			"username":      conn.Username,
			"options":       conn.Options,
			"has_password":  conn.Password != "",
			// The connection string itself is a secret (it holds the
			// password), so the page only learns that one is saved.
			"uri_set": conn.URIString != "",
		})
	}
	scripts := append([]config.Script{}, s.cfg.Scripts...)
	mongoshBin := s.cfg.MongoshBin
	timeout := s.cfg.TimeoutSeconds
	s.mu.Unlock()

	runs, err := s.runs.list()
	if err != nil {
		runs = []runRecord{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"version":              s.version,
		"username":             DefaultUsername,
		"must_change_password": s.mustChangePassword(),
		"mongosh_bin":          mongoshBin,
		"timeout_seconds":      timeout,
		"connections":          connections,
		"scripts":              scripts,
		"runs":                 runs,
	})
}

type passwordBody struct {
	NewPassword     string `json:"new_password"`
	ConfirmPassword string `json:"confirm_password"`
}

// handlePasswordChange replaces the default or stored login password. The
// request is already authenticated, and the current password is checked again
// here so a cached Basic credential cannot be used to rotate it blindly.
func (s *Server) handlePasswordChange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body passwordBody
	if !decodeJSON(w, r, &body) {
		return
	}
	if s.token != "" {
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
	_, current, ok := r.BasicAuth()
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	s.authMu.RLock()
	hash := s.passwordHash
	s.authMu.RUnlock()
	if hash == "" {
		if subtle.ConstantTimeCompare([]byte(current), []byte(DefaultPassword)) != 1 {
			writeError(w, http.StatusUnauthorized, "the current password is wrong")
			return
		}
	} else if !auth.Verify(hash, current) {
		writeError(w, http.StatusUnauthorized, "the current password is wrong")
		return
	}
	if current == body.NewPassword {
		writeError(w, http.StatusBadRequest, "the new password must be different from the current one")
		return
	}
	encoded, err := auth.Hash(body.NewPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot hash the password: "+err.Error())
		return
	}

	s.mu.Lock()
	s.cfg.PasswordHash = encoded
	err = s.cfg.Save()
	s.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the password: "+err.Error())
		return
	}

	s.authMu.Lock()
	s.passwordHash = encoded
	s.mustChange = false
	s.verified = map[string]struct{}{}
	s.authMu.Unlock()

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
}

func (s *Server) handleConnectionSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body connectionBody
	if !decodeJSON(w, r, &body) {
		return
	}
	uriMode := strings.TrimSpace(body.Mode) == "uri"
	if !uriMode && strings.TrimSpace(body.Host) == "" {
		writeError(w, http.StatusBadRequest, "host is required")
		return
	}

	s.mu.Lock()
	conn := config.Connection{
		ID:           body.ID,
		Name:         body.Name,
		Host:         body.Host,
		Port:         body.Port,
		Database:     body.Database,
		AuthDatabase: body.AuthDatabase,
		Username:     body.Username,
		Password:     body.Password,
		Options:      body.Options,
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
		if conn.URIString == "" {
			s.mu.Unlock()
			writeError(w, http.StatusBadRequest, "paste the connection string")
			return
		}
		if _, err := conn.URI(); err != nil {
			s.mu.Unlock()
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	// An empty password field means "leave the saved one alone", so the form
	// never has to show a password back to the browser.
	if conn.Password == "" && exists {
		conn.Password = saved.Password
	}
	id := s.cfg.PutConnection(conn)
	err := s.cfg.Save()
	s.mu.Unlock()

	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the config: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleConnectionDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	s.mu.Lock()
	removed := s.cfg.RemoveConnection(body.ID)
	err := s.cfg.Save()
	s.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the config: "+err.Error())
		return
	}
	if !removed {
		writeError(w, http.StatusNotFound, "no such connection")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// connectionForTest returns what the form is showing without saving it: the
// typed fields or pasted string, with an existing connection's saved password
// filling an empty box, exactly as Save treats it. The old request shape, only
// an id, still tests the saved connection.
func (s *Server) connectionForTest(body connectionBody) (config.Connection, string, bool) {
	uriMode := strings.TrimSpace(body.Mode) == "uri"
	conn := config.Connection{
		ID:           strings.TrimSpace(body.ID),
		Name:         strings.TrimSpace(body.Name),
		Host:         strings.TrimSpace(body.Host),
		Port:         strings.TrimSpace(body.Port),
		Database:     strings.Trim(strings.TrimSpace(body.Database), "/"),
		AuthDatabase: strings.TrimSpace(body.AuthDatabase),
		Username:     strings.TrimSpace(body.Username),
		Password:     body.Password,
		Options:      strings.TrimSpace(body.Options),
	}
	if uriMode {
		conn.URIString = strings.TrimSpace(body.URI)
	}
	entered := conn.Host != ""
	if uriMode {
		entered = conn.URIString != ""
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	bin := s.cfg.MongoshBin

	if !entered {
		if conn.ID == "" {
			return config.Connection{}, bin, false
		}
		saved, ok := s.cfg.FindConnection(conn.ID)
		if !ok {
			return config.Connection{}, bin, false
		}
		return saved, bin, true
	}

	// An empty password box on an existing connection means "keep the saved
	// one", so Test works on a form that was never saved again.
	if conn.Password == "" && conn.ID != "" {
		if saved, ok := s.cfg.FindConnection(conn.ID); ok {
			conn.Password = saved.Password
		}
	}
	return conn, bin, true
}

func (s *Server) handleConnectionTest(w http.ResponseWriter, r *http.Request) {
	var body connectionBody
	if !decodeJSON(w, r, &body) {
		return
	}
	conn, bin, ok := s.connectionForTest(body)
	if !ok {
		writeError(w, http.StatusBadRequest, "give the connection a host or a connection string")
		return
	}
	uri, err := conn.URI()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), probeTimeout)
	defer cancel()
	started := time.Now()
	answer, err := mongosh.Runner{Bin: bin}.Ping(ctx, uri)
	result := map[string]any{
		"ok":          err == nil,
		"duration_ms": time.Since(started).Milliseconds(),
		"answer":      answer,
	}
	if err != nil {
		result["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleDatabases(w http.ResponseWriter, r *http.Request) {
	var body connectionBody
	if !decodeJSON(w, r, &body) {
		return
	}
	conn, bin, ok := s.connectionForTest(body)
	if !ok {
		writeError(w, http.StatusBadRequest, "give the connection a host or a connection string")
		return
	}
	uri, err := conn.URI()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), probeTimeout)
	defer cancel()
	names, err := mongosh.Runner{Bin: bin}.Databases(ctx, uri)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "databases": names})
}

type scriptBody struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`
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
	if strings.TrimSpace(body.Name) == "" {
		writeError(w, http.StatusBadRequest, "give the script a name so it can be found again")
		return
	}

	s.mu.Lock()
	id := s.cfg.PutScript(config.Script{ID: body.ID, Name: body.Name, Code: body.Code})
	err := s.cfg.Save()
	s.mu.Unlock()

	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the config: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleScriptDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	s.mu.Lock()
	removed := s.cfg.RemoveScript(body.ID)
	err := s.cfg.Save()
	s.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the config: "+err.Error())
		return
	}
	if !removed {
		writeError(w, http.StatusNotFound, "no such script")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type runBody struct {
	ConnectionID string `json:"connection_id"`
	Code         string `json:"code"`
	Label        string `json:"label"`
	Excel        bool   `json:"excel"`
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
	conn, bin, ok := s.connection(body.ConnectionID)
	if !ok {
		writeError(w, http.StatusNotFound, "pick a connection first")
		return
	}
	uri, err := conn.URI()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	timeout := s.timeout()

	// One query at a time: a reporting server should not be hit by five
	// browsers at once because someone double-clicked.
	select {
	case s.busy <- struct{}{}:
		defer func() { <-s.busy }()
	default:
		writeError(w, http.StatusConflict, "another query is still running, wait for it to finish")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()

	started := time.Now()
	out, runErr := mongosh.Runner{Bin: bin}.Run(ctx, uri, code)
	if runErr != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          false,
			"error":       runErr.Error(),
			"log":         logOf(out),
			"duration_ms": time.Since(started).Milliseconds(),
		})
		return
	}

	columns := export.Columns(out.Rows, out.Columns)
	buffer := &bytes.Buffer{}
	if err := export.Write(buffer, columns, out.Rows, body.Excel); err != nil {
		writeError(w, http.StatusInternalServerError, "cannot build the CSV: "+err.Error())
		return
	}

	label := strings.TrimSpace(body.Label)
	if label == "" {
		label = conn.Name
	}
	record := runRecord{
		ID:         newRunID(),
		Label:      label,
		Connection: conn.Name,
		StartedAt:  started.UTC(),
		DurationMS: time.Since(started).Milliseconds(),
		Rows:       len(out.Rows),
		Columns:    len(columns),
	}
	if err := s.runs.add(record, buffer.Bytes()); err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the CSV: "+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"run":           record,
		"columns":       columns,
		"rows":          export.Records(out.Rows, columns, previewRows),
		"row_count":     len(out.Rows),
		"log":           out.Log,
		"text_fallback": out.TextFallback,
		"download":      "/api/runs/" + record.ID + "/csv",
	})
}

func logOf(out *mongosh.Output) []string {
	if out == nil {
		return nil
	}
	lines := out.Log
	if len(lines) == 0 && strings.TrimSpace(out.Stderr) != "" {
		for _, line := range strings.Split(strings.TrimRight(out.Stderr, "\n"), "\n") {
			lines = append(lines, line)
		}
	}
	return lines
}

func (s *Server) handleRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := s.runs.list()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot read the run history: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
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
	switch body.Mode {
	case "empty":
		removed, err = s.runs.deleteEmpty()
	case "one":
		if !validRunID(body.ID) {
			writeError(w, http.StatusBadRequest, `say which run to delete: {"mode":"one","id":"..."}`)
			return
		}
		removed, err = s.runs.deleteOne(body.ID)
	case "all":
		removed, err = s.runs.clear()
	default:
		writeError(w, http.StatusBadRequest, `say what to delete: {"mode":"empty"}, {"mode":"one","id":"..."} or {"mode":"all"}`)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot delete the run history: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": removed})
}

// handleRunFile serves /api/runs/<id>/csv.
func (s *Server) handleRunFile(w http.ResponseWriter, r *http.Request) {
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
	if !ok {
		http.NotFound(w, r)
		return
	}
	file, err := os.Open(s.runs.csvPath(id))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", downloadName(record)))
	http.ServeContent(w, r, downloadName(record), record.StartedAt, file)
}

func downloadName(record runRecord) string {
	label := strings.TrimSpace(record.Label)
	if label == "" {
		label = "query"
	}
	label = strings.Trim(filenamePattern.ReplaceAllString(label, "-"), "-_")
	if label == "" {
		label = "query"
	}
	return label + "-" + record.StartedAt.Format("2006-01-02-1504") + ".csv"
}

func (s *Server) connection(id string) (config.Connection, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	conn, ok := s.cfg.FindConnection(id)
	return conn, s.cfg.MongoshBin, ok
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

func decodeJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return false
	}
	defer r.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	if err := decoder.Decode(into); err != nil {
		writeError(w, http.StatusBadRequest, "cannot read the request: "+err.Error())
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
	w.Write(body)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": message})
}

func methodNotAllowed(w http.ResponseWriter) {
	writeError(w, http.StatusMethodNotAllowed, "this endpoint only takes POST")
}

var runIDPattern = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{4}$`)

func newRunID() string {
	now := time.Now().UTC()
	return fmt.Sprintf("%s-%s", now.Format("20060102-150405"), config.NewID()[:4])
}

func validRunID(id string) bool { return runIDPattern.MatchString(id) }

var filenamePattern = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
