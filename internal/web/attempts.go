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
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// attemptLog counts failed sign-ins per address, so one browser cannot try
// passwords without end, and per account, so an account that is guessed at is
// locked for an administrator to open again. It looks at the last lock window
// only (the administrator sets it in Settings; fifteen minutes by default).
// Each failed try keeps the account name with it, so an administrator's Unlock
// now can clear exactly the tries made for that account and leave the tries
// for other names on the same computer alone.
type attemptLog struct {
	mu     sync.Mutex
	people map[string][]time.Time
	tries  map[string][]attemptTry
	window time.Duration
}

// attemptTry is one failed sign-in from a computer: when, and for which
// typed name. The name is kept with the try, never the password.
type attemptTry struct {
	at       time.Time
	username string
}

// attemptWindow is how far back a failed try counts when no lock window is
// set. It matches the default in the config, and the server copies the
// setting into the log at startup and on every settings save.
const attemptWindow = 15 * time.Minute

func newAttemptLog() *attemptLog {
	return &attemptLog{
		people: map[string][]time.Time{},
		tries:  map[string][]attemptTry{},
		window: attemptWindow,
	}
}

// setWindow sets how far back a failed try counts. A value of 0 or less keeps
// the default, so an old config cannot make the window vanish.
func (a *attemptLog) setWindow(window time.Duration) {
	if window <= 0 {
		window = attemptWindow
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.window = window
}

// lockWindow is the window now in force. The caller holds the lock.
func (a *attemptLog) lockWindow() time.Duration {
	if a.window <= 0 {
		return attemptWindow
	}
	return a.window
}

// remoteHost is the address a request came from, without its port. A request
// that arrives from this machine may come through a proxy on this machine: then
// the last hop the proxy names is the real client, so the wait counts each
// person and not the proxy alone. The same header from any other address is
// ignored, so a stranger cannot choose the address that is counted.
func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	if !isLoopbackHost(host) {
		return host
	}
	if forwarded := lastForwardedHop(r.Header.Get("X-Forwarded-For")); forwarded != "" {
		return forwarded
	}
	if real := strings.TrimSpace(r.Header.Get("X-Real-IP")); real != "" && net.ParseIP(real) != nil {
		return real
	}
	return host
}

// isLoopbackHost reports whether host is this machine.
func isLoopbackHost(host string) bool {
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// lastForwardedHop is the client a proxy names last in X-Forwarded-For, and only
// when it is a plain address.
func lastForwardedHop(header string) string {
	if strings.TrimSpace(header) == "" {
		return ""
	}
	parts := strings.Split(header, ",")
	last := strings.TrimSpace(parts[len(parts)-1])
	if net.ParseIP(last) == nil {
		return ""
	}
	return last
}

// allowed says whether another try may be made from this address. A limit of 0
// turns the rule off.
func (a *attemptLog) allowed(host string, limit int) bool {
	if limit <= 0 || host == "" {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.recentTries(host)) < limit
}

// hostLockedUntil says when this computer's wait opens by itself, the same
// count rule as the account lock but on the tries that came from one address.
func (a *attemptLog) hostLockedUntil(host string, limit int) (time.Time, bool) {
	if limit <= 0 || host == "" {
		return time.Time{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	got := a.recentTries(host)
	if len(got) < limit {
		return time.Time{}, false
	}
	return got[len(got)-limit].at.Add(a.lockWindow()), true
}

// hostFailed records one failed try from an address, for the typed name.
func (a *attemptLog) hostFailed(host string, username string) {
	if host == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tries[host] = append(a.recentTries(host), attemptTry{at: time.Now(), username: foldName(username)})
}

// failed records one failed try from an address. Kept for the older call
// sites and tests that care only about the address.
func (a *attemptLog) failed(host string) { a.hostFailed(host, "") }

// cleared forgets an address after a good sign-in, so a mistyped password does
// not stay against the person who got it right.
func (a *attemptLog) cleared(host string) {
	if host == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.tries, host)
}

// userWaitsFrom says whether clearing this account's tries would open a
// computer that is in its wait. The computer must be at the limit, hold
// tries for this name, and fall under the limit without them. One stray try
// for a name on a computer that other names filled does not count, because
// Unlock now for that name would not let the person sign in.
func (a *attemptLog) userWaitsFrom(username string, limit int) bool {
	if limit <= 0 || username == "" {
		return false
	}
	key := foldName(username)
	a.mu.Lock()
	defer a.mu.Unlock()
	for host := range a.tries {
		got := a.recentTries(host)
		if len(got) < limit {
			continue
		}
		mine, other := 0, 0
		for _, try := range got {
			if try.username == key {
				mine++
			} else {
				other++
			}
		}
		if mine > 0 && other < limit {
			return true
		}
	}
	return false
}

// userTriesCleared forgets the tries for one account: the account lock and,
// on every computer that tried it, the tries kept under that name. Tries for
// other names on the same computer stay, so one account's unlock cannot
// open the computer's wait for everyone.
func (a *attemptLog) userTriesCleared(username string) {
	key := foldName(username)
	if key == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.people, key)
	for host, list := range a.tries {
		kept := list[:0]
		for _, try := range list {
			if try.username != key {
				kept = append(kept, try)
			}
		}
		if len(kept) == 0 {
			delete(a.tries, host)
		} else {
			a.tries[host] = kept
		}
	}
}

// userLocked says whether an account has taken too many wrong passwords in the
// window. It is the account that is locked, not the computer, so a person who
// moved to another computer gains nothing. A limit of 0 turns the lock off.
func (a *attemptLog) userLocked(username string, limit int) bool {
	_, locked := a.userLockedUntil(username, limit)
	return locked
}

// userLockedUntil also says when the lock opens by itself. The tries that
// count are the ones in the last lock window, so the lock opens when the
// oldest of the newest `limit` tries leaves that window. With tries at once,
// that is one window after the first of the ones that reached the limit.
func (a *attemptLog) userLockedUntil(username string, limit int) (time.Time, bool) {
	if limit <= 0 || username == "" {
		return time.Time{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	got := a.recent(a.people, foldName(username))
	if len(got) < limit {
		return time.Time{}, false
	}
	return got[len(got)-limit].Add(a.lockWindow()), true
}

// userFailed records one wrong password for an account.
func (a *attemptLog) userFailed(username string) {
	if username == "" {
		return
	}
	key := foldName(username)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.people[key] = append(a.recent(a.people, key), time.Now())
}

// lockedUntilTime is a small helper for server.go, so the state code can ask
// in one call.
func lockedUntilTime(a *attemptLog, username string, limit int) time.Time {
	when, locked := a.userLockedUntil(username, limit)
	if !locked {
		return time.Time{}
	}
	return when
}

// userCleared opens a locked account. A good sign-in does it, and so does a new
// password from an administrator.
func (a *attemptLog) userCleared(username string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.people, foldName(username))
}

// foldName is the key an account is counted under: its name, in one case.
func foldName(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

// recent drops tries older than the window and returns the rest. The caller
// holds the lock.
func (a *attemptLog) recent(list map[string][]time.Time, key string) []time.Time {
	cutoff := time.Now().Add(-a.lockWindow())
	kept := list[key][:0]
	for _, at := range list[key] {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	if len(kept) == 0 {
		delete(list, key)
	} else {
		list[key] = kept
	}
	return kept
}

// recentTries is recent for the per-computer list. The caller holds the lock.
func (a *attemptLog) recentTries(host string) []attemptTry {
	cutoff := time.Now().Add(-a.lockWindow())
	list := a.tries[host]
	kept := list[:0]
	for _, try := range list {
		if try.at.After(cutoff) {
			kept = append(kept, try)
		}
	}
	if len(kept) == 0 {
		delete(a.tries, host)
	} else {
		a.tries[host] = kept
	}
	return kept
}
