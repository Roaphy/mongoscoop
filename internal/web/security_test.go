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
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// serveWith sends one request the test builds itself, so it can set the address
// the request came from and the TLS state, which a plain httptest request does
// not control.
func serveWith(t *testing.T, handler http.Handler, method, path, body string, tweak func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if tweak != nil {
		tweak(request)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

// Every answer carries the browser rules, the sign-in page included, so a page
// from another site can neither frame this one nor run a script in it.
func TestSecurityHeadersOnEveryAnswer(t *testing.T) {
	handler := newServer(t, "")
	chosen := admin(t, handler)

	pages := []struct {
		name     string
		recorder *httptest.ResponseRecorder
	}{
		{"sign-in page", chosen.do(t, http.MethodGet, "/login", "", nil)},
		{"main page", chosen.get(t, "/")},
		{"stylesheet", chosen.get(t, "/assets/style.css")},
		{"state", chosen.get(t, "/api/state")},
	}
	for _, page := range pages {
		header := page.recorder.Header()
		if got := header.Get("Content-Security-Policy"); !strings.Contains(got, "script-src 'self'") ||
			!strings.Contains(got, "frame-ancestors 'none'") || !strings.Contains(got, "object-src 'none'") ||
			!strings.Contains(got, "base-uri 'none'") {
			t.Errorf("%s: Content-Security-Policy = %q", page.name, got)
		}
		if got := header.Get("Content-Security-Policy"); strings.Contains(got, "unsafe-inline") {
			t.Errorf("%s: Content-Security-Policy allows inline style: %q", page.name, got)
		}
		if got := header.Get("X-Frame-Options"); got != "DENY" {
			t.Errorf("%s: X-Frame-Options = %q", page.name, got)
		}
		if got := header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q", page.name, got)
		}
		if got := header.Get("Referrer-Policy"); got != "no-referrer" {
			t.Errorf("%s: Referrer-Policy = %q", page.name, got)
		}
		if got := header.Get("Cross-Origin-Opener-Policy"); got != "same-origin" {
			t.Errorf("%s: Cross-Origin-Opener-Policy = %q", page.name, got)
		}
		if got := header.Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
			t.Errorf("%s: Cross-Origin-Resource-Policy = %q", page.name, got)
		}
		if got := header.Get("Permissions-Policy"); !strings.Contains(got, "camera=()") {
			t.Errorf("%s: Permissions-Policy = %q", page.name, got)
		}
	}
}

// The sign-in page holds no inline script, which is what lets the policy say
// script-src 'self'. Its script is served as its own file.
func TestSignInPageHasNoInlineScript(t *testing.T) {
	handler := newServer(t, "")
	page := signedOut(handler).get(t, "/login")
	if page.Code != http.StatusOK {
		t.Fatalf("the sign-in page = %d", page.Code)
	}
	body := page.Body.String()
	if strings.Contains(body, "<script>") {
		t.Error("the sign-in page still holds an inline script, which the policy would block")
	}
	if !strings.Contains(body, `src="/assets/login.js`) {
		t.Error("the sign-in page does not load its script file")
	}
	script := signedOut(handler).get(t, "/assets/login.js")
	if script.Code != http.StatusOK {
		t.Fatalf("login.js = %d", script.Code)
	}
	if !strings.Contains(script.Body.String(), "login-form") {
		t.Error("login.js does not hold the sign-in code")
	}
}

// A post from another site is refused even when it names no Origin, because the
// browser states the place it came from in Sec-Fetch-Site.
func TestCrossSitePostIsRefused(t *testing.T) {
	handler := newServer(t, "")
	chosen := admin(t, handler)
	body := `{"id":"20260101-000000-abcd"}`

	cases := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"another site", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"another port on this host", map[string]string{"Sec-Fetch-Site": "same-site"}, http.StatusForbidden},
		{"an opaque origin", map[string]string{"Origin": "null"}, http.StatusForbidden},
		{"another host in Origin", map[string]string{"Origin": "http://evil.example"}, http.StatusForbidden},
	}
	for _, c := range cases {
		recorder := chosen.do(t, http.MethodPost, "/api/script/delete", body, c.headers)
		if recorder.Code != c.want {
			t.Errorf("%s: %d %s", c.name, recorder.Code, recorder.Body)
		}
	}

	// A same-origin post still reaches the handler: it answers "no such script"
	// rather than the cross-origin refusal.
	recorder := chosen.do(t, http.MethodPost, "/api/script/delete", body, map[string]string{"Sec-Fetch-Site": "same-origin"})
	if recorder.Code == http.StatusForbidden {
		t.Errorf("a same-origin post was refused: %s", recorder.Body)
	}
}

// A JSON body is read only when the caller labels it JSON. A form on another
// site can send text/plain, so that label is refused like any other.
func TestJsonBodyMustBeLabelledJson(t *testing.T) {
	handler := newServer(t, "")
	stranger := signedOut(handler)
	loginBody := `{"username":"admin","password":"wrong-password-1"}`

	plain := stranger.do(t, http.MethodPost, "/api/login", loginBody, map[string]string{"Content-Type": "text/plain"})
	if plain.Code != http.StatusUnsupportedMediaType {
		t.Errorf("a text/plain body = %d %s, want 415", plain.Code, plain.Body)
	}
	form := stranger.do(t, http.MethodPost, "/api/login", "username=admin&password=x", map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	if form.Code != http.StatusUnsupportedMediaType {
		t.Errorf("a form body = %d %s, want 415", form.Code, form.Body)
	}
	charset := stranger.do(t, http.MethodPost, "/api/login", loginBody, map[string]string{"Content-Type": "application/json; charset=utf-8"})
	if charset.Code != http.StatusUnauthorized {
		t.Errorf("a JSON body with charset = %d %s, want 401", charset.Code, charset.Body)
	}
}

// A body that is not JSON gets a short answer. The parser's own words stay on
// the server, so the answer does not name the language or its library.
func TestBadBodyGivesAShortAnswer(t *testing.T) {
	handler := newServer(t, "")
	recorder := signedOut(handler).post(t, "/api/login", `{"username":`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("a broken body = %d %s, want 400", recorder.Code, recorder.Body)
	}
	body := recorder.Body.String()
	if strings.Contains(body, "invalid character") || strings.Contains(body, "cannot read") || strings.Contains(body, "json") {
		t.Errorf("the answer names the parser: %s", body)
	}
	if !strings.Contains(body, "bad request") {
		t.Errorf("the answer does not say bad request: %s", body)
	}
}

// The panel shell and its script belong to a signed-in browser. The sign-in
// page needs only the stylesheet, the logo and its own script.
func TestPanelFilesNeedASession(t *testing.T) {
	handler := newServer(t, "")
	stranger := signedOut(handler)

	for _, path := range []string{"/assets", "/assets/", "/assets/index.html", "/assets/app.js"} {
		if recorder := stranger.get(t, path); recorder.Code != http.StatusNotFound {
			t.Errorf("%s without a session = %d, want 404", path, recorder.Code)
		}
	}
	for _, path := range []string{"/assets/login.js", "/assets/style.css", "/assets/mongoscoop.svg"} {
		if recorder := stranger.get(t, path); recorder.Code != http.StatusOK {
			t.Errorf("%s without a session = %d, want 200", path, recorder.Code)
		}
	}
	if recorder := admin(t, handler).get(t, "/assets/app.js"); recorder.Code != http.StatusOK {
		t.Errorf("/assets/app.js with a session = %d, want 200", recorder.Code)
	}
}

// Versioned CSS and JS links name the embedded bytes, so the browser may keep
// them for a year. Unversioned or stale links stay no-store, and the page HTML
// stays no-store so it always gives the current URLs.
func TestVersionedAssetsUseCacheOnlyForCurrentContent(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	stranger := signedOut(handler)

	assets := []struct {
		name    string
		browser *client
	}{
		{"style.css", stranger},
		{"login.js", stranger},
		{"app.js", boss},
	}
	for _, asset := range assets {
		version := assetVersion(asset.name)
		if version == "" {
			t.Fatalf("no content version for %s", asset.name)
		}
		versioned := "/assets/" + asset.name + "?v=" + version
		cached := asset.browser.get(t, versioned)
		if cached.Code != http.StatusOK {
			t.Fatalf("%s = %d, want 200", versioned, cached.Code)
		}
		if got := cached.Header().Get("Cache-Control"); got != assetCacheControl {
			t.Errorf("%s: Cache-Control = %q, want %q", versioned, got, assetCacheControl)
		}
		if got := cached.Header().Get("ETag"); got != `"`+version+`"` {
			t.Errorf("%s: ETag = %q, want %q", versioned, got, `"`+version+`"`)
		}
		if got := cached.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q, want nosniff", versioned, got)
		}
		plain := asset.browser.get(t, "/assets/"+asset.name)
		if plain.Code != http.StatusOK || plain.Body.String() != cached.Body.String() {
			t.Errorf("/assets/%s did not serve the same bytes as its versioned URL", asset.name)
		}
		for _, unversioned := range []string{"/assets/" + asset.name, "/assets/" + asset.name + "?v=stale", "/assets/" + asset.name + "?v="} {
			recorder := asset.browser.get(t, unversioned)
			if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("%s: Cache-Control = %q, want no-store", unversioned, got)
			}
		}
		notModified := asset.browser.do(t, http.MethodGet, versioned, "", map[string]string{"If-None-Match": `"` + version + `"`})
		if notModified.Code != http.StatusNotModified || notModified.Body.Len() != 0 {
			t.Errorf("%s with If-None-Match = %d with %d bytes, want 304 with no body", versioned, notModified.Code, notModified.Body.Len())
		}
	}

	// The sign-in page and the panel page give the current hashed URLs.
	login := stranger.get(t, "/login")
	if login.Code != http.StatusOK {
		t.Fatalf("/login = %d", login.Code)
	}
	if got := login.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("/login: Cache-Control = %q, want no-store", got)
	}
	for _, want := range []string{
		`href="/assets/style.css?v=` + assetVersion("style.css") + `"`,
		`src="/assets/login.js?v=` + assetVersion("login.js") + `"`,
	} {
		if !strings.Contains(login.Body.String(), want) {
			t.Errorf("the sign-in page does not contain %s", want)
		}
	}
	page := boss.get(t, "/")
	if page.Code != http.StatusOK {
		t.Fatalf("/ = %d", page.Code)
	}
	if got := page.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("/: Cache-Control = %q, want no-store", got)
	}
	for _, want := range []string{
		`href="/assets/style.css?v=` + assetVersion("style.css") + `"`,
		`src="/assets/app.js?v=` + assetVersion("app.js") + `"`,
	} {
		if !strings.Contains(page.Body.String(), want) {
			t.Errorf("the panel page does not contain %s", want)
		}
	}
	if got := stranger.get(t, "/assets/app.js?v="+assetVersion("app.js")); got.Code != http.StatusNotFound {
		t.Errorf("app.js without a session = %d, want 404", got.Code)
	}
}

// The wait counts one address as well as one account: after the limit, another
// name from the same computer waits too.
func TestWrongNamesFromOneAddressAreLimited(t *testing.T) {
	server, handler := newTestServer(t, "")
	server.cfg.SigninAttempts = 3
	stranger := signedOut(handler)

	for i, name := range []string{"nobody-one", "nobody-two", "nobody-three"} {
		body := `{"username":"` + name + `","password":"wrong-password-1"}`
		if code := stranger.post(t, "/api/login", body).Code; code != http.StatusUnauthorized {
			t.Fatalf("wrong name %d: %d, want 401", i+1, code)
		}
	}
	body := `{"username":"nobody-four","password":"wrong-password-1"}`
	if code := stranger.post(t, "/api/login", body).Code; code != http.StatusTooManyRequests {
		t.Errorf("another name from the same address: %d, want 429", code)
	}
}

// One request holds one JSON value, so two ends of this code cannot read the
// same bytes in two ways.
func TestOneJSONValuePerRequest(t *testing.T) {
	handler := newServer(t, "")
	chosen := admin(t, handler)

	recorder := chosen.post(t, "/api/script/delete", `{"id":"a"}{"id":"b"}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("two JSON values = %d %s", recorder.Code, recorder.Body)
	}
	if !strings.Contains(recorder.Body.String(), "one JSON value") {
		t.Errorf("the answer does not name the problem: %s", recorder.Body)
	}
}

// A name that does not exist and a wrong password give the same answer, so the
// reply tells a stranger nothing about which accounts are real.
func TestUnknownNameAndWrongPasswordLookTheSame(t *testing.T) {
	handler := newServer(t, "")
	stranger := signedOut(handler)

	unknown := stranger.post(t, "/api/login", `{"username":"nobody","password":"wrong-one-1"}`)
	wrong := stranger.post(t, "/api/login", `{"username":"admin","password":"wrong-one-1"}`)
	if unknown.Code != http.StatusUnauthorized || wrong.Code != http.StatusUnauthorized {
		t.Fatalf("unknown name = %d, wrong password = %d", unknown.Code, wrong.Code)
	}
	if unknown.Body.String() != wrong.Body.String() {
		t.Errorf("the two answers differ:\n%s\n%s", unknown.Body, wrong.Body)
	}
}

// The sign-in cookie carries Secure over TLS, directly or through a proxy on
// this machine, and not on plain HTTP, where a Secure cookie would never come
// back.
func TestSignInCookieIsSecureOverTLS(t *testing.T) {
	handler := newServer(t, "")
	loginBody := `{"username":"admin","password":"` + testPassword + `"}`

	overTLS := serveWith(t, handler, http.MethodPost, "/api/login", loginBody, func(r *http.Request) {
		r.TLS = &tls.ConnectionState{}
	})
	if cookie := answeredCookie(t, overTLS); !cookie.Secure {
		t.Error("the cookie is not Secure on a TLS request")
	}

	behindProxy := serveWith(t, handler, http.MethodPost, "/api/login", loginBody, func(r *http.Request) {
		r.RemoteAddr = "127.0.0.1:5555"
		r.Header.Set("X-Forwarded-Proto", "https")
	})
	if cookie := answeredCookie(t, behindProxy); !cookie.Secure {
		t.Error("the cookie is not Secure behind a proxy on this machine")
	}

	// A header from another machine proves nothing, so the flag stays off.
	elsewhere := serveWith(t, handler, http.MethodPost, "/api/login", loginBody, func(r *http.Request) {
		r.RemoteAddr = "203.0.113.9:5555"
		r.Header.Set("X-Forwarded-Proto", "https")
	})
	if cookie := answeredCookie(t, elsewhere); cookie.Secure {
		t.Error("a proxy header from another machine added Secure to a plain HTTP cookie")
	}

	plain := serveWith(t, handler, http.MethodPost, "/api/login", loginBody, nil)
	if cookie := answeredCookie(t, plain); cookie.Secure {
		t.Error("the cookie is Secure on plain HTTP, so the browser would never send it back")
	}
	if cookie := answeredCookie(t, plain); !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Errorf("the cookie lost HttpOnly or SameSite: %+v", cookie)
	}
}

// A new password needs twelve characters, with a letter and a digit or a symbol.
func TestNewPasswordNeedsTwelveCharacters(t *testing.T) {
	handler := newServer(t, "")
	chosen := admin(t, handler)

	short := chosen.post(t, "/api/user", `{"username":"shorty","password":"short-pass1"}`)
	if short.Code != http.StatusBadRequest || !strings.Contains(short.Body.String(), "at least 12") {
		t.Errorf("an 11-character password = %d %s", short.Code, short.Body)
	}
	good := chosen.post(t, "/api/user", `{"username":"longer","password":"longer-pass1"}`)
	if good.Code != http.StatusOK {
		t.Errorf("a 12-character password = %d %s", good.Code, good.Body)
	}
}

// The sign-in lock counts the real client behind a proxy on this machine, and
// ignores the header from anywhere else, so a stranger cannot pick the address
// that is counted.
func TestRemoteHostBehindAProxy(t *testing.T) {
	cases := []struct {
		name    string
		addr    string
		forward string
		real    string
		want    string
	}{
		{"plain request", "203.0.113.9:5555", "", "", "203.0.113.9"},
		{"proxy on this machine", "127.0.0.1:5555", "198.51.100.7, 198.51.100.8", "", "198.51.100.8"},
		{"proxy on IPv6 loopback", "[::1]:5555", "198.51.100.7", "", "198.51.100.7"},
		{"real address header", "127.0.0.1:5555", "", "198.51.100.9", "198.51.100.9"},
		{"a stranger's header is ignored", "203.0.113.9:5555", "198.51.100.7", "198.51.100.9", "203.0.113.9"},
		{"garbage in the header", "127.0.0.1:5555", "not-an-address", "nonsense", "127.0.0.1"},
	}
	for _, c := range cases {
		request := httptest.NewRequest(http.MethodPost, "/api/login", nil)
		request.RemoteAddr = c.addr
		if c.forward != "" {
			request.Header.Set("X-Forwarded-For", c.forward)
		}
		if c.real != "" {
			request.Header.Set("X-Real-IP", c.real)
		}
		if got := remoteHost(request); got != c.want {
			t.Errorf("%s: remoteHost = %q, want %q", c.name, got, c.want)
		}
	}
}
