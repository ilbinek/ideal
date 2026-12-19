package client

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	steam "github.com/0xAozora/go-steam"
	"github.com/0xAozora/go-steam/protocol/steamlang"
)

func forgetFailures(t *testing.T) {
	t.Helper()
	reset := func() {
		failed.Lock()
		failed.at = map[string]time.Time{}
		failed.Unlock()
	}
	reset()
	t.Cleanup(reset)
}

func TestPickServer(t *testing.T) {
	forgetFailures(t)
	list := []cmServer{{Endpoint: "busy:1", Load: 99}, {Endpoint: "web:443", Load: 98}}
	for _, name := range []string{"a:1", "b:1", "c:1", "d:1", "e:1"} {
		list = append(list, cmServer{Endpoint: name, Load: 1})
	}
	for range 100 {
		if s := pickServer(list, false); s == "busy:1" || s == "web:443" {
			t.Fatalf("picked %s although others have less load", s)
		}
	}
	if s := pickServer(list, true); s != "web:443" {
		t.Errorf("picked %s for the web port", s)
	}
	if s := pickServer(list[:1], true); s != "busy:1" {
		t.Errorf("picked %s without a server on the web port", s)
	}
	for _, s := range list[1:] {
		markFailed(s.Endpoint)
	}
	if s := pickServer(list, false); s != "busy:1" {
		t.Errorf("picked %s although it failed", s)
	}
	markFailed("busy:1")
	if s := pickServer(list, false); s == "" {
		t.Error("with every server failed, none is tried any more")
	}
}

// directory serves list as Steam's server list.
func directory(t *testing.T, list ...cmServer) {
	t.Helper()
	forgetFailures(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"serverlist": list}})
	}))
	t.Cleanup(srv.Close)
	origURL, origBuiltIn := serversURL, connectBuiltIn
	t.Cleanup(func() { serversURL, connectBuiltIn = origURL, origBuiltIn })
	serversURL = srv.URL
	connectBuiltIn = func(*steam.Client) (string, error) { return "built-in", nil }
}

// closedPort returns an address nothing listens on.
func closedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func TestConnectWithoutAUsableList(t *testing.T) {
	directory(t,
		cmServer{Endpoint: "cn:1", Type: "websockets", Realm: "steamchina"},
		cmServer{Endpoint: "tcp:1", Type: "netfilter", Realm: "steamglobal"})
	if _, server, err := connect(context.Background()); err != nil || server != "built-in" {
		t.Errorf("connected to %q: %v", server, err)
	}
}

func TestConnectFailure(t *testing.T) {
	var list []cmServer
	for range 4 {
		list = append(list, cmServer{Endpoint: closedPort(t), Type: "websockets", Realm: "steamglobal"})
	}
	directory(t, list...)
	_, _, err := LoginApproved(context.Background(), Options{Anonymous: true})
	var broken *ConnectionError
	if !errors.As(err, &broken) {
		t.Errorf("error %v", err)
	}
	if len(failed.at) != connectTries {
		t.Errorf("%d servers tried, want %d different ones", len(failed.at), connectTries)
	}
}

func TestLogonError(t *testing.T) {
	for _, c := range []struct {
		result              steamlang.EResult
		rejected, throttled bool
	}{
		{steamlang.EResult_ServiceUnavailable, false, false},
		{steamlang.EResult_TryAnotherCM, false, false},
		{steamlang.EResult_Expired, true, false},
		{steamlang.EResult_InvalidPassword, true, false},
		{steamlang.EResult_RateLimitExceeded, false, true},
	} {
		e := &LogonError{Result: c.result}
		if e.Rejected() != c.rejected || e.Throttled() != c.throttled {
			t.Errorf("%v: rejected %v, throttled %v", e, e.Rejected(), e.Throttled())
		}
	}
	if msg := (&LogonError{Result: steamlang.EResult_ServiceUnavailable}).Error(); !strings.HasSuffix(msg, ": ServiceUnavailable") {
		t.Errorf("message %q", msg)
	}
}
