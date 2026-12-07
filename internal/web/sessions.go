package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/Roaphy/mongoscoop/internal/auth"
	"github.com/Roaphy/mongoscoop/internal/config"
)

const (
	// sessionCookie carries the sign-in. It is HttpOnly and SameSite=Strict, so
	// another site can neither read it nor post it back.
	sessionCookie = "mongoscoop_session"

	// sessionLife is how long a sign-in lasts without being used; every request
	// pushes it out again.
	sessionLife = 12 * time.Hour
)

// session is one signed-in browser.
type session struct {
	username string
	expires  time.Time
}

// viewer is the account behind a request: who asks, and what may they do.
type viewer struct {
	Username   string
	Role       string
	Group      string
	MustChange bool
}

func (v viewer) isAdmin() bool { return v.Role == config.RoleAdmin }

type viewerContextKey struct{}

func withViewer(ctx context.Context, v viewer) context.Context {
	return context.WithValue(ctx, viewerContextKey{}, v)
}

func viewerOf(r *http.Request) viewer {
	v, _ := r.Context().Value(viewerContextKey{}).(viewer)
	return v
}

func newSessionToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// startSession records a signed-in browser and hands it its cookie.
func (s *Server) startSession(w http.ResponseWriter, username string) error {
	token, err := newSessionToken()
	if err != nil {
		return err
	}
	now := time.Now()
	s.sessionMu.Lock()
	if s.sessions == nil {
		s.sessions = map[string]session{}
	}
	for key, live := range s.sessions {
		if now.After(live.expires) {
			delete(s.sessions, key)
		}
	}
	s.sessions[token] = session{username: username, expires: now.Add(sessionLife)}
	s.sessionMu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(sessionLife.Seconds()),
	})
	return nil
}

// sessionFor finds the session behind a request and keeps it alive. An expired
// session is forgotten.
func (s *Server) sessionFor(r *http.Request) (string, session, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return "", session{}, false
	}
	token := strings.TrimSpace(cookie.Value)
	now := time.Now()

	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	live, ok := s.sessions[token]
	if !ok || now.After(live.expires) {
		delete(s.sessions, token)
		return "", session{}, false
	}
	live.expires = now.Add(sessionLife)
	s.sessions[token] = live
	return token, live, true
}

// endSession signs a browser out and takes its cookie away.
func (s *Server) endSession(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		s.sessionMu.Lock()
		delete(s.sessions, strings.TrimSpace(cookie.Value))
		s.sessionMu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

// checkPassword compares a typed password with the account. --token and a fresh
// install's admin / admin both land on the built-in administrator.
func (s *Server) checkPassword(user config.User, password string) bool {
	if password == "" {
		return false
	}
	if s.token != "" && strings.EqualFold(user.Username, DefaultUsername) {
		return subtle.ConstantTimeCompare([]byte(password), []byte(s.token)) == 1
	}
	if user.PasswordHash == "" {
		return strings.EqualFold(user.Username, DefaultUsername) &&
			subtle.ConstantTimeCompare([]byte(password), []byte(DefaultPassword)) == 1
	}
	return auth.Verify(user.PasswordHash, password)
}

type loginBody struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// handleLogin is the form behind the sign-in page: one page, one answer, in
// place of the browser's own Basic-auth pop-up.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body loginBody
	if !decodeJSON(w, r, &body) {
		return
	}
	user, ok := s.findUser(strings.TrimSpace(body.Username))
	if !ok || !s.checkPassword(user, body.Password) {
		writeError(w, http.StatusUnauthorized, "that username and password do not match an account")
		return
	}
	if err := s.startSession(w, user.Username); err != nil {
		writeError(w, http.StatusInternalServerError, "cannot start the session: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                   true,
		"username":             user.Username,
		"role":                 user.Role,
		"must_change_password": user.MustChange,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	s.endSession(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleLoginPage shows the sign-in form, or sends a signed-in browser on to the
// page it came for.
func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.sessionFor(r); ok {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	page, err := assetsFS.ReadFile("assets/login.html")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the sign-in page is missing from this build")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(page)
}

func (s *Server) findUser(username string) (config.User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.FindUser(username)
}
