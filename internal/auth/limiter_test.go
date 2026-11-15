package auth

import (
	"fmt"
	"net/http/httptest"
	"testing"
	"time"
)

func newTestLimiter() (*LoginLimiter, *time.Time) {
	l := NewLoginLimiter()
	clock := time.Unix(1_800_000_000, 0)
	l.now = func() time.Time { return clock }
	return l, &clock
}

func TestAFewWrongPasswordsAreFreeThenEachCostsMore(t *testing.T) {
	l, clock := newTestLimiter()
	const client = "203.0.113.7"

	for i := 1; i < freeFailures; i++ {
		if ok, _ := l.Allow(client); !ok {
			t.Fatalf("attempt %d should be allowed", i)
		}
		l.Fail(client)
	}
	if ok, _ := l.Allow(client); !ok {
		t.Fatalf("attempt %d should still be allowed", freeFailures)
	}

	want := firstLock
	for i := 0; i < 8; i++ {
		l.Fail(client)
		ok, wait := l.Allow(client)
		if ok || wait != want {
			t.Fatalf("after %d failures: allowed=%v wait=%v, want a wait of %v", freeFailures+i, ok, wait, want)
		}
		*clock = clock.Add(want - time.Second)
		if ok, _ := l.Allow(client); ok {
			t.Fatal("allowed a second before the wait was over")
		}
		*clock = clock.Add(time.Second)
		if ok, _ := l.Allow(client); !ok {
			t.Fatal("not allowed once the wait was over")
		}
		if want *= 2; want > maxLock {
			want = maxLock
		}
	}

	// Another client is not affected by this one's failures.
	if ok, _ := l.Allow("198.51.100.9"); !ok {
		t.Fatal("one client's failures locked out another")
	}
}

func TestACorrectPasswordClearsTheCount(t *testing.T) {
	l, _ := newTestLimiter()
	const client = "203.0.113.7"
	for i := 0; i < freeFailures-1; i++ {
		l.Fail(client)
	}
	l.Succeed(client)
	for i := 0; i < freeFailures-1; i++ {
		l.Fail(client)
		if ok, _ := l.Allow(client); !ok {
			t.Fatalf("after signing in, the count should start again (failure %d)", i+1)
		}
	}
}

func TestFailuresAreForgottenAfterAWhile(t *testing.T) {
	l, clock := newTestLimiter()
	const client = "203.0.113.7"
	for i := 0; i < freeFailures-1; i++ {
		l.Fail(client)
	}
	*clock = clock.Add(forgetAfter)
	if n := l.Fail(client); n != 1 {
		t.Fatalf("old failures should be forgotten, count is %d", n)
	}
}

func TestGuessingFromManyAddressesPausesSignInForAll(t *testing.T) {
	l, clock := newTestLimiter()
	for i := 0; i < globalFailures; i++ {
		l.Fail(fmt.Sprintf("203.0.113.%d", i%250))
	}
	ok, wait := l.Allow("192.0.2.1")
	if ok || wait <= 0 || wait > globalWindow {
		t.Fatalf("sign-in should pause for everyone: allowed=%v wait=%v", ok, wait)
	}
	*clock = clock.Add(globalWindow)
	if ok, _ := l.Allow("192.0.2.1"); !ok {
		t.Fatal("the pause should end when the window has passed")
	}
}

func TestTheLimiterDoesNotGrowWithoutBound(t *testing.T) {
	l, clock := newTestLimiter()
	for i := 0; i < maxClients+50; i++ {
		// Spread out so the overall pause does not get in the way of the test.
		*clock = clock.Add(globalWindow)
		l.Fail(fmt.Sprintf("client-%d", i))
	}
	if n := len(l.clients); n > maxClients {
		t.Fatalf("limiter holds %d clients, more than the cap of %d", n, maxClients)
	}
}

func TestClientAddress(t *testing.T) {
	cases := []struct {
		name, remote string
		forwarded    []string
		want         string
	}{
		{"direct from the internet", "203.0.113.7:51000", nil, "203.0.113.7"},
		{"direct, forged header ignored", "203.0.113.7:51000", []string{"10.0.0.1"}, "203.0.113.7"},
		{"behind a proxy on this machine", "127.0.0.1:51000", []string{"198.51.100.9"}, "198.51.100.9"},
		{"proxy appends to what the client sent", "127.0.0.1:51000", []string{"1.2.3.4, 198.51.100.9"}, "198.51.100.9"},
		{"several header lines, the last counts", "10.0.0.5:51000", []string{"1.2.3.4", "198.51.100.9"}, "198.51.100.9"},
		{"local with no proxy", "127.0.0.1:51000", nil, "127.0.0.1"},
		{"garbage in the header", "127.0.0.1:51000", []string{"not-an-address"}, "127.0.0.1"},
		{"ipv6 proxy", "[::1]:51000", []string{"2001:db8::7"}, "2001:db8::7"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("POST", "/api/login", nil)
		r.RemoteAddr = c.remote
		for _, v := range c.forwarded {
			r.Header.Add("X-Forwarded-For", v)
		}
		if got := ClientAddress(r); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
