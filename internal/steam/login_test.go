package steam

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/0xAozora/go-steam/protocol/steamlang"
	"github.com/tbdevent/gosteam/pkg/client"
	"github.com/tbdevent/gosteam/pkg/state"
)

type answer struct {
	approved *client.Approved
	err      error
	ask      bool // ask for a Steam Guard code or show a QR code first
}

var (
	errDropped     = &client.ConnectionError{Err: io.EOF}
	errUnavailable = &client.LogonError{Result: steamlang.EResult_ServiceUnavailable}
	errExpired     = &client.LogonError{Result: steamlang.EResult_Expired}
	errThrottled   = &client.LogonError{Result: steamlang.EResult_RateLimitExceeded}
	approvedUser   = &client.Approved{Username: "user", RefreshToken: "new"}
)

// script plays the answers of Steam, the last one again and again, and returns
// the options of every login. Like the real one, it stores an approved token.
func script(t *testing.T, answers ...answer) *[]client.Options {
	t.Helper()
	origLogin, origPause := login, retryPause
	t.Cleanup(func() { login, retryPause = origLogin, origPause })
	retryPause = time.Millisecond
	calls := &[]client.Options{}
	login = func(ctx context.Context, opts client.Options) (*client.Session, *client.Approved, error) {
		a := answers[min(len(*calls), len(answers)-1)]
		*calls = append(*calls, opts)
		if a.ask && opts.UseQR {
			opts.OnChallengeURL("https://s.team/q/1")
		} else if a.ask {
			if _, err := opts.Guard(client.GuardDeviceCode); err != nil {
				return nil, nil, err
			}
		}
		if a.approved != nil {
			_ = opts.Store.SaveToken(a.approved.Username, state.Token{RefreshToken: a.approved.RefreshToken})
		}
		if a.err != nil {
			return nil, a.approved, a.err
		}
		return client.UnconnectedSession(), a.approved, nil
	}
	return calls
}

func manager(t *testing.T, savedToken bool) *Manager {
	t.Helper()
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if savedToken {
		if err := st.SaveToken("user", state.Token{RefreshToken: "old"}); err != nil {
			t.Fatal(err)
		}
	}
	return &Manager{store: st, subs: make(map[chan State]struct{})}
}

// finish runs a login to its end, answering a question for a code.
func finish(t *testing.T, m *Manager, method string) State {
	t.Helper()
	user, password := "user", "secret"
	if method == MethodQR {
		user, password = "", ""
	}
	if err := m.StartLogin(method, user, password); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		switch s := m.Status(); s.Phase {
		case PhaseLoggedIn, PhaseError:
			return s
		case PhaseGuardRequired:
			_ = m.SubmitGuardCode("ABCDE")
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("the login did not end: %+v", m.Status())
	return State{}
}

func TestLoginTriesAgainWhenTheServerDropsTheConnection(t *testing.T) {
	calls := script(t, answer{err: errDropped}, answer{err: errDropped}, answer{approved: approvedUser})
	if s := finish(t, manager(t, false), MethodCredentials); s.Phase != PhaseLoggedIn {
		t.Fatalf("state: %+v", s)
	}
	if len(*calls) != 3 {
		t.Errorf("%d logins, want 3", len(*calls))
	}
}

func TestApprovedLoginGoesToOtherServers(t *testing.T) {
	for _, method := range []string{MethodCredentials, MethodQR} {
		t.Run(method, func(t *testing.T) {
			calls := script(t, answer{ask: true, approved: approvedUser, err: errUnavailable}, answer{err: errDropped}, answer{})
			s := finish(t, manager(t, false), method)
			if s.Phase != PhaseLoggedIn || s.Username != "user" {
				t.Fatalf("state: %+v", s)
			}
			if len(*calls) != 3 {
				t.Fatalf("%d logins, want 3", len(*calls))
			}
			for _, o := range (*calls)[1:] {
				if o.UseQR || o.Password != "" || o.Username != "user" || o.Store == nil {
					t.Errorf("a later try did not use the saved token: %+v", o)
				}
			}
		})
	}
}

func TestApprovedLoginNoServerAccepts(t *testing.T) {
	calls := script(t, answer{approved: approvedUser, err: errUnavailable})
	m := manager(t, false)
	s := finish(t, m, MethodCredentials)
	if s.Phase != PhaseError || !strings.Contains(s.Error, "saved") || !strings.Contains(s.Error, "ServiceUnavailable") {
		t.Errorf("state: %+v", s)
	}
	if len(*calls) != 1+logonTries {
		t.Errorf("%d logins, want %d", len(*calls), 1+logonTries)
	}
	if tok, _ := m.store.Token("user"); tok.RefreshToken != "new" {
		t.Errorf("stored token %q", tok.RefreshToken)
	}
}

// Starting over would show another QR code, or ask for another code.
func TestLoginDoesNotStartOverOnceTheUserWasAsked(t *testing.T) {
	for _, method := range []string{MethodCredentials, MethodQR} {
		calls := script(t, answer{ask: true, err: errDropped})
		if s := finish(t, manager(t, false), method); s.Phase != PhaseError {
			t.Errorf("%s: state: %+v", method, s)
		}
		if len(*calls) != 1 {
			t.Errorf("%s: %d logins, want 1", method, len(*calls))
		}
	}
}

func TestPasswordIsUsedWhenTheSavedLoginIsDead(t *testing.T) {
	calls := script(t, answer{err: errExpired}, answer{approved: approvedUser})
	if s := finish(t, manager(t, true), MethodCredentials); s.Phase != PhaseLoggedIn {
		t.Fatalf("state: %+v", s)
	}
	if len(*calls) != 2 || !(*calls)[1].IgnoreStoredToken || (*calls)[1].Password != "secret" {
		t.Errorf("logins: %+v", *calls)
	}
}

func TestThrottledLoginStops(t *testing.T) {
	calls := script(t, answer{approved: approvedUser, err: errThrottled})
	if s := finish(t, manager(t, false), MethodCredentials); s.Phase != PhaseError {
		t.Errorf("state: %+v", s)
	}
	if len(*calls) != 1 {
		t.Errorf("%d logins, want 1", len(*calls))
	}
}

func TestCancelStopsTheRetries(t *testing.T) {
	calls := script(t, answer{err: errDropped})
	retryPause = time.Hour
	m := manager(t, false)
	if err := m.StartLogin(MethodCredentials, "user", "secret"); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	done := m.loginDone
	m.mu.Unlock()
	m.CancelLogin()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the login went on after it was cancelled")
	}
	if len(*calls) != 1 {
		t.Errorf("%d logins, want 1", len(*calls))
	}
}

func TestResumeAsksForALoginOnlyWhenSteamRejectsIt(t *testing.T) {
	for _, c := range []struct {
		name     string
		err      error
		required bool
		logins   int
	}{
		{"unavailable", errUnavailable, false, resumeTries},
		{"dropped", errDropped, false, resumeTries},
		{"throttled", errThrottled, false, 1},
		{"expired", errExpired, true, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			calls := script(t, answer{err: c.err})
			_, err := manager(t, true).EnsureSession(context.Background(), "user")
			if err == nil || errors.Is(err, ErrLoginRequired) != c.required {
				t.Errorf("error %v, login required should be %v", err, c.required)
			}
			if len(*calls) != c.logins {
				t.Errorf("%d logins, want %d", len(*calls), c.logins)
			}
		})
	}

	script(t, answer{err: errUnavailable}, answer{})
	if sess, err := manager(t, true).EnsureSession(context.Background(), "user"); err != nil || sess == nil {
		t.Errorf("resume at the second server: %v", err)
	}
}
