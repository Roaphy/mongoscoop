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
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Roaphy/mongoscoop/internal/auth"
	"github.com/Roaphy/mongoscoop/internal/config"
)

const (
	// sessionCookie carries the sign-in. It is HttpOnly and SameSite=Strict, so
	// another site can neither read it nor post it back.
	sessionCookie = "mongoscoop_session"

	// sessionLife is the longest a sign-in lasts without being used. The real
	// rule is the administrator's idle setting; this is the fallback when that
	// setting is turned off.
	sessionLife = 12 * time.Hour

	// maxLoginUsername limits the name a sign-in may send. A real username is
	// at most 32 letters; the rest is a client error, not a guess.
	maxLoginUsername = 64
)

// idleTimeout is how long a browser may sit unused before its session ends.
// The administrator sets it in minutes; 0 means the long fallback instead.
func (s *Server) idleTimeout() time.Duration {
	s.mu.Lock()
	minutes := s.cfg.IdleMinutes
	s.mu.Unlock()
	if minutes <= 0 {
		return sessionLife
	}
	return time.Duration(minutes) * time.Minute
}

// lockMessage is the words a locked sign-in shows: the wait, and that an
// administrator can open the lock now. It says the setting, not a fixed
// number, because the window is set in Settings ("Lock minutes"). It does not
// name the exact second the lock opens: a stranger who keeps trying gets the
// wait only.
func (s *Server) lockMessage() string {
	return fmt.Sprintf("Account temporarily locked due to too many sign-in attempts. Try again in %d minutes, or contact your administrator to unlock it now.", s.lockMinutes())
}

// session is one signed-in browser.
type session struct {
	username string
	expires  time.Time

	// busy counts the requests this browser is waiting for. A run can take
	// longer than the idle time, and the browser is not idle while it waits for
	// the answer, so the idle clock stops until the last request comes back.
	busy int
}

// viewer is the account behind a request: who asks, and what may they do.
type viewer struct {
	Username   string
	Role       string
	Groups     []string
	MustChange bool

	// Disabled says an administrator turned this account off. The guard asks
	// it on every request, so a browser signed in before the turn-off stops
	// at once instead of keeping its session until it goes idle.
	Disabled bool

	// CreatedAt is when the account was made. The page shows it in Profile, so
	// a person can see how old their own account is.
	CreatedAt time.Time
}

func (v viewer) isAdmin() bool { return v.Role == config.RoleAdmin }

// inGroup reports whether the account belongs to the named group. An account
// can be in several, so every rule asks this instead of comparing one name.
func (v viewer) inGroup(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	for _, group := range v.Groups {
		if strings.EqualFold(group, name) {
			return true
		}
	}
	return false
}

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
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, username string) error {
	token, err := newSessionToken()
	if err != nil {
		return err
	}
	life := s.idleTimeout()
	now := time.Now()
	s.sessionMu.Lock()
	if s.sessions == nil {
		s.sessions = map[string]session{}
	}
	// One account, one browser. A new sign-in ends the older sessions of the same
	// account, so a password cannot be used on two screens at once. The old
	// browser learns this on its next request, which is answered with 401 and
	// sends it back to the sign-in page.
	for key, live := range s.sessions {
		if now.After(live.expires) || strings.EqualFold(live.username, username) {
			delete(s.sessions, key)
		}
	}
	s.sessions[token] = session{username: username, expires: now.Add(life)}
	s.sessionMu.Unlock()

	s.writeSessionCookie(w, r, token)
	return nil
}

// revokeSessions ends every live browser session of one account. The guard
// reads the user record on each request; removing the session too makes an old
// cookie fail at once, without waiting for the idle time.
func (s *Server) revokeSessions(username string) {
	username = strings.TrimSpace(username)
	if username == "" {
		return
	}
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	for key, live := range s.sessions {
		if strings.EqualFold(live.username, username) {
			delete(s.sessions, key)
		}
	}
}

// writeSessionCookie hands the browser its cookie with a fresh life. The browser
// drops a cookie at a fixed time, so it has to be sent again while the person
// works; without that the cookie ended the idle time after the sign-in, even
// though the session itself was still in use, and the page left for /login.
func (s *Server) writeSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   requestIsHTTPS(r),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(s.idleTimeout().Seconds()),
	})
}

// requestIsHTTPS says whether the browser reached this page over TLS, either
// directly or through a proxy on this machine that ended the TLS itself. The
// cookie carries Secure only then: on plain HTTP a Secure cookie never comes
// back, so the sign-in would fail.
func requestIsHTTPS(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	return isLoopbackHost(remoteHost(r)) &&
		strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

// sessionToken is the value of the session cookie, or an empty string.
func sessionToken(r *http.Request) string {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(cookie.Value)
}

// sessionAlive reports whether a token is still signed in, and leaves the
// session exactly as it was. The live channel asks this, so watching does not
// count as use and the idle rule still ends a page nobody touches.
func (s *Server) sessionAlive(token string) bool {
	if token == "" {
		return false
	}
	now := time.Now()
	s.sessionMu.Lock()
	live, ok := s.sessions[token]
	s.sessionMu.Unlock()
	if !ok {
		return false
	}
	// A browser that is waiting for an answer is not idle, even when the answer
	// takes longer than the idle time. A long run keeps the session alive.
	if live.busy == 0 && now.After(live.expires) {
		return false
	}
	// An account turned off while signed in is not alive either, so the page
	// learns at once instead of waiting for its next request.
	if user, found := s.findUser(live.username); found && user.Disabled {
		return false
	}
	return true
}

// beginUse says that a request from this session is in flight, so the idle
// clock waits for the answer.
func (s *Server) beginUse(token string) {
	if token == "" {
		return
	}
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	live, ok := s.sessions[token]
	if !ok {
		return
	}
	live.busy++
	s.sessions[token] = live
}

// endUse says that a request came back, and starts the idle clock again from
// now. A run that took longer than the idle time leaves a fresh session behind,
// so the answer it brings still reaches a signed-in page.
func (s *Server) endUse(token string) {
	if token == "" {
		return
	}
	life := s.idleTimeout()
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	live, ok := s.sessions[token]
	if !ok {
		return
	}
	if live.busy > 0 {
		live.busy--
	}
	live.expires = time.Now().Add(life)
	s.sessions[token] = live
}

// sessionWatchEvery is how often an open channel asks whether its session is
// still there. A variable so a test can make it short.
var sessionWatchEvery = 5 * time.Second

// handleSessionWatch holds one event stream open for the page, so a browser
// learns at once that its session ended: another sign-in replaced it, or it sat
// idle for too long. The stream does not count as use, so the idle rule holds.
func (s *Server) handleSessionWatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		getOnly(w)
		return
	}
	token := sessionToken(r)
	if !s.sessionAlive(token) {
		writeError(w, http.StatusUnauthorized, "sign in first")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "this server cannot stream")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ticker := time.NewTicker(sessionWatchEvery)
	defer ticker.Stop()
	// A proxy in front of the service should not hold one connection for hours,
	// so the stream is closed now and the page opens a fresh one.
	until := time.NewTimer(10 * time.Minute)
	defer until.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-until.C:
			fmt.Fprint(w, "event: again\ndata: {}\n\n")
			flusher.Flush()
			return
		case <-ticker.C:
			if !s.sessionAlive(token) {
				fmt.Fprint(w, "event: ended\ndata: {\"reason\":\"signed_out\"}\n\n")
				flusher.Flush()
				return
			}
			fmt.Fprint(w, ": keep-alive\n\n")
			flusher.Flush()
		}
	}
}

// sessionFor finds the session behind a request and keeps it alive. An expired
// session is forgotten.
func (s *Server) sessionFor(r *http.Request) (string, session, bool) {
	token := sessionToken(r)
	if token == "" {
		return "", session{}, false
	}

	life := s.idleTimeout()
	now := time.Now()

	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	live, ok := s.sessions[token]
	// A browser that waits for a long run is not idle: another request from it
	// must not sign it out just because the run passed the idle time.
	if !ok || (live.busy == 0 && now.After(live.expires)) {
		delete(s.sessions, token)
		return "", session{}, false
	}
	live.expires = now.Add(life)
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
		Secure:   requestIsHTTPS(r),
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
	// One computer cannot try passwords without end. This lock runs first, so
	// its message names the wait and the release time; an administrator's
	// Unlock now also clears the tries made for that account from computers.
	host := remoteHost(r)
	typed := strings.TrimSpace(body.Username)
	if _, blocked := s.attempts.hostLockedUntil(host, s.signinAttempts()); blocked {
		s.audit.add(auditEntry{At: time.Now(), Username: typed, Action: "sign-in refused", Detail: "too many tries from " + host})
		// Its message names the wait.
		writeError(w, http.StatusTooManyRequests, s.lockMessage())
		return
	}
	// A huge name or password is a client mistake, not a password guess. It is
	// refused before it can grow the lock tables or the activity log.
	if utf8.RuneCountInString(typed) > maxLoginUsername || utf8.RuneCountInString(body.Password) > auth.MaxPasswordLength {
		writeError(w, http.StatusBadRequest, "the username or password is too long")
		return
	}
	user, ok := s.findUser(typed)
	if !ok {
		// Spend the same time as a real check, so the answer time does not say
		// which names exist on this server.
		auth.DummyVerify(body.Password)
		s.attempts.hostFailed(host, typed)
		s.audit.add(auditEntry{At: time.Now(), Username: typed, Action: "sign-in failed", Detail: host})
		writeError(w, http.StatusUnauthorized, "that username and password do not match an account")
		return
	}
	// Too many wrong passwords lock the account itself, not only the computer,
	// so moving to another computer gains nothing. The lock is timed: it
	// opens by itself when the tries leave the lock window, and an
	// administrator can open it at once in Users. The message says both.
	if _, locked := s.attempts.userLockedUntil(user.Username, s.signinAttempts()); locked {
		s.audit.add(auditEntry{At: time.Now(), Username: user.Username, Action: "sign-in refused", Detail: "account locked"})
		writeError(w, http.StatusLocked, s.lockMessage())
		return
	}
	if !s.checkPassword(user, body.Password) {
		s.attempts.hostFailed(host, user.Username)
		s.attempts.userFailed(user.Username)
		s.audit.add(auditEntry{At: time.Now(), Username: typed, Action: "sign-in failed", Detail: host})
		writeError(w, http.StatusUnauthorized, "that username and password do not match an account")
		return
	}
	// An account an administrator turned off cannot sign in, even with the
	// right password. This is asked only after the password matches, so it
	// does not tell a stranger the account exists and is off.
	if user.Disabled {
		s.audit.add(auditEntry{At: time.Now(), Username: user.Username, Action: "sign-in refused", Detail: "account not active"})
		writeError(w, http.StatusForbidden, "this account is not active; ask an administrator to turn it on")
		return
	}
	s.attempts.cleared(host)
	s.attempts.userCleared(user.Username)
	if err := s.startSession(w, r, user.Username); err != nil {
		writeError(w, http.StatusInternalServerError, "cannot start the session: "+err.Error())
		return
	}
	s.audit.add(auditEntry{At: time.Now(), Username: user.Username, Action: "signed in", Detail: host})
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

// handleSessionTouch is the page saying "a person is here": a click, a key or a
// wheel. The guard has already made the session fresh on the way in, so this
// only answers that it did. Without it, a person typing a long script sends
// nothing, and the idle rule signs the browser out while it is in use.
func (s *Server) handleSessionTouch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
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
	// The administrator's company name, help address and Support link go into
	// the page.
	s.mu.Lock()
	company := strings.TrimSpace(s.cfg.CompanyName)
	help := strings.TrimSpace(s.cfg.HelpEmail)
	supportURL := strings.TrimSpace(s.cfg.SupportURL)
	disableExternalLinks := s.cfg.DisableExternalLinks
	s.mu.Unlock()
	companyLine := ""
	if company != "" {
		companyLine = `<p class="login-company">` + html.EscapeString(company) + `</p>`
	}
	// The line under the button answers the first visit: no account yet, or a
	// password that does not come back.
	helpLine := ""
	if help != "" {
		safe := html.EscapeString(help)
		helpLine = `First sign-in, or no access? Ask your administrator: <a href="mailto:` + safe + `">` + safe + `</a>`
	}
	supportURL = effectiveSupportURL(supportURL)
	supportLine := loginSupportLine(supportURL, disableExternalLinks)
	page = []byte(strings.ReplaceAll(string(page), "{{company}}", companyLine))
	page = []byte(strings.ReplaceAll(string(page), "{{help}}", helpLine))
	page = []byte(strings.ReplaceAll(string(page), "{{support}}", supportLine))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(page)
}

// effectiveSupportURL returns the configured Support URL, or the default README
// Support link when the setting is empty.
func effectiveSupportURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return config.DefaultSupportURL
	}
	return raw
}

// loginSupportLine renders the footer Support link. External web links open
// in a new tab without an opener or referrer; air-gapped builds get no link.
func loginSupportLine(raw string, disabled bool) string {
	if disabled {
		return ""
	}
	href, external, ok := safeSupportURL(raw)
	if !ok {
		return ""
	}
	attrs := ""
	if external {
		attrs = ` target="_blank" rel="noopener noreferrer"`
	}
	return `<span class="footer-entry" id="login-support-entry"><span class="dot" aria-hidden="true">&middot;</span><a class="footer-link" id="login-support" href="` +
		html.EscapeString(href) + `"` + attrs + `>Support</a></span>`
}

// safeSupportURL accepts only an absolute http(s) link or a mailto address.
// That keeps script schemes, URL credentials and control characters out of the
// sign-in footer. The external result says whether the link leaves the site.
func safeSupportURL(raw string) (href string, external bool, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 300 {
		return "", false, false
	}
	for _, r := range raw {
		if r <= 0x20 || r == 0x7f {
			return "", false, false
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return "", false, false
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "http":
		if u.Host == "" {
			return "", false, false
		}
		return raw, true, true
	case "mailto":
		if u.Opaque == "" || !validHelpEmail(u.Opaque) {
			return "", false, false
		}
		return raw, false, true
	default:
		return "", false, false
	}
}

func (s *Server) findUser(username string) (config.User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.FindUser(username)
}
