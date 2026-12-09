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
// locked for an administrator to open again. It looks at the last fifteen
// minutes only.
type attemptLog struct {
	mu     sync.Mutex
	tries  map[string][]time.Time
	people map[string][]time.Time
}

// attemptWindow is how far back a failed try counts.
const attemptWindow = 15 * time.Minute

func newAttemptLog() *attemptLog {
	return &attemptLog{tries: map[string][]time.Time{}, people: map[string][]time.Time{}}
}

// remoteHost is the address a request came from, without its port.
func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return host
}

// allowed says whether another try may be made from this address. A limit of 0
// turns the rule off.
func (a *attemptLog) allowed(host string, limit int) bool {
	if limit <= 0 || host == "" {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.recent(a.tries, host)) < limit
}

// failed records one failed try from an address.
func (a *attemptLog) failed(host string) {
	if host == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tries[host] = append(a.recent(a.tries, host), time.Now())
}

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

// userLocked says whether an account has taken too many wrong passwords in the
// window. It is the account that is locked, not the computer, so a person who
// moved to another computer gains nothing. A limit of 0 turns the lock off.
func (a *attemptLog) userLocked(username string, limit int) bool {
	if limit <= 0 || username == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.recent(a.people, foldName(username))) >= limit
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
	cutoff := time.Now().Add(-attemptWindow)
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
