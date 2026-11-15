package auth

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Password sign-in is limited so that the password cannot be guessed at the
// speed of the network. Two limits apply to failed attempts:
//
//   - per client: after freeFailures wrong passwords a client has to wait
//     before each further attempt, longer every time, up to maxLock;
//   - overall: more than globalFailures wrong passwords within globalWindow
//     pause password sign-in for everyone until the window has passed. This is
//     what holds when the guesses come from many addresses.
//
// A correct password clears its client's count. The counts are kept in memory:
// a restart of Ideal forgets them, which costs an attacker a restart they
// cannot cause.
const (
	freeFailures   = 5
	firstLock      = 30 * time.Second
	maxLock        = 15 * time.Minute
	forgetAfter    = time.Hour
	globalFailures = 100
	globalWindow   = time.Minute
	// maxClients bounds the memory the limiter can use.
	maxClients = 10000
)

type clientAttempts struct {
	failures     int
	lastFailure  time.Time
	blockedUntil time.Time
}

// LoginLimiter counts failed password attempts.
type LoginLimiter struct {
	mu      sync.Mutex
	clients map[string]*clientAttempts
	recent  []time.Time // failures inside the global window, oldest first
	now     func() time.Time
}

// NewLoginLimiter returns an empty limiter.
func NewLoginLimiter() *LoginLimiter {
	return &LoginLimiter{clients: make(map[string]*clientAttempts), now: time.Now}
}

// Logins is the limiter of the password sign-in and password change routes.
var Logins = NewLoginLimiter()

// Allow reports whether client may try a password now, and if not, how long to wait.
func (l *LoginLimiter) Allow(client string) (ok bool, wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.pruneLocked(now)

	if len(l.recent) >= globalFailures {
		return false, l.recent[0].Add(globalWindow).Sub(now)
	}
	if c := l.clients[client]; c != nil && now.Before(c.blockedUntil) {
		return false, c.blockedUntil.Sub(now)
	}
	return true, 0
}

// Fail records a wrong password from client and returns how many it has had.
func (l *LoginLimiter) Fail(client string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.pruneLocked(now)
	l.recent = append(l.recent, now)

	c := l.clients[client]
	if c == nil {
		if len(l.clients) >= maxClients {
			l.dropOldestLocked()
		}
		c = &clientAttempts{}
		l.clients[client] = c
	}
	c.failures++
	c.lastFailure = now
	if over := c.failures - freeFailures; over >= 0 {
		lock := firstLock
		for i := 0; i < over && lock < maxLock; i++ {
			lock *= 2
		}
		if lock > maxLock {
			lock = maxLock
		}
		c.blockedUntil = now.Add(lock)
	}
	return c.failures
}

// Succeed clears client's count after a correct password.
func (l *LoginLimiter) Succeed(client string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.clients, client)
}

func (l *LoginLimiter) pruneLocked(now time.Time) {
	cut := 0
	for cut < len(l.recent) && now.Sub(l.recent[cut]) >= globalWindow {
		cut++
	}
	l.recent = l.recent[cut:]
	for key, c := range l.clients {
		if now.Sub(c.lastFailure) >= forgetAfter && !now.Before(c.blockedUntil) {
			delete(l.clients, key)
		}
	}
}

func (l *LoginLimiter) dropOldestLocked() {
	var oldestKey string
	var oldest time.Time
	for key, c := range l.clients {
		if oldestKey == "" || c.lastFailure.Before(oldest) {
			oldestKey, oldest = key, c.lastFailure
		}
	}
	delete(l.clients, oldestKey)
}

// ClientAddress returns the address to count a request's sign-in attempts
// against.
//
// It is the address the connection came from, unless that is this machine or a
// private network and the request names a forwarded address: then Ideal sits
// behind a reverse proxy, every request arrives from the proxy, and the last
// entry of X-Forwarded-For is the address the proxy itself saw. That entry is
// added by the proxy, so a client behind it cannot forge it. A client that
// talks to Ideal directly from a private network could; the overall limit still
// applies to it.
func ClientAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer := net.ParseIP(host)
	if peer == nil || !(peer.IsLoopback() || peer.IsPrivate()) {
		return host
	}
	forwarded := r.Header.Values("X-Forwarded-For")
	if len(forwarded) == 0 {
		return host
	}
	entries := strings.Split(forwarded[len(forwarded)-1], ",")
	last := strings.TrimSpace(entries[len(entries)-1])
	if ip := net.ParseIP(last); ip != nil {
		return ip.String()
	}
	return host
}
