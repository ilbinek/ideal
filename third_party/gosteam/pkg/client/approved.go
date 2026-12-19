package client

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	steam "github.com/0xAozora/go-steam"
	"github.com/0xAozora/go-steam/protocol/steamlang"

	"github.com/tbdevent/gosteam/pkg/state"
)

// This file is an addition to the upstream module.

// Approved is what Steam hands out once a sign-in is approved.
type Approved struct {
	Username     string
	RefreshToken string
	GuardData    string
}

// LogonError means a Steam server answered the logon with a refusal.
type LogonError struct{ Result steamlang.EResult }

func (e *LogonError) Error() string {
	return "logon failed: " + strings.TrimPrefix(fmt.Sprint(e.Result), "EResult_")
}

// Rejected reports whether the sign-in itself is no good, so that trying it
// again, also at another server, is pointless.
func (e *LogonError) Rejected() bool {
	switch e.Result {
	case steamlang.EResult_InvalidPassword, steamlang.EResult_AccessDenied, steamlang.EResult_Expired,
		steamlang.EResult_Revoked, steamlang.EResult_AccountDisabled, steamlang.EResult_AccountLogonDenied,
		steamlang.EResult_InvalidLoginAuthCode, steamlang.EResult_IllegalPassword:
		return true
	}
	return false
}

// Throttled reports whether Steam asks for fewer logons. More tries right away
// only make that worse.
func (e *LogonError) Throttled() bool {
	return e.Result == steamlang.EResult_RateLimitExceeded || e.Result == steamlang.EResult_AccountLoginDeniedThrottle
}

// ConnectionError means the connection to a Steam server could not be made or
// broke before the logon was answered.
type ConnectionError struct{ Err error }

func (e *ConnectionError) Error() string { return "steam connection error: " + e.Err.Error() }
func (e *ConnectionError) Unwrap() error { return e.Err }

// LoginApproved is Login, except that it also says what Steam approved. That
// matters when the server then refuses the logon: another server may accept the
// same token, and the user need not sign in again. The token is already in
// opts.Store then. Approved is nil when Steam approved nothing, also when the
// login used a stored token.
func LoginApproved(ctx context.Context, opts Options) (*Session, *Approved, error) {
	sc, server, err := connect(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, &ConnectionError{Err: err}
	}

	var refreshToken, guardData string
	if opts.Store != nil && opts.Username != "" && !opts.IgnoreStoredToken {
		if t, ok := opts.Store.Token(opts.Username); ok {
			refreshToken, guardData = t.RefreshToken, t.GuardData
		}
	}
	// Only read after an event: until then the read loop may still write it.
	approved := func() *Approved {
		if d := sc.Auth.Details; d != nil && d.RefreshToken != "" {
			return &Approved{Username: d.Username, RefreshToken: d.RefreshToken, GuardData: d.GuardData}
		}
		return nil
	}
	refused := func(result steamlang.EResult) (*Session, *Approved, error) {
		log.Printf("[STEAM] server %s refused the logon: %v", server, result)
		sc.Disconnect()
		a, err := approved(), &LogonError{Result: result}
		if !err.Rejected() {
			saveApproved(opts, a)
			if !err.Throttled() {
				markFailed(server)
			}
		}
		return nil, a, err
	}

	for {
		select {
		case <-ctx.Done():
			sc.Disconnect()
			return nil, nil, ctx.Err()

		case ev := <-sc.Events():
			switch e := ev.(type) {
			case *steam.ConnectedEvent:
				if err := startLogin(sc, opts, refreshToken, guardData); err != nil {
					sc.Disconnect()
					if errors.Is(err, steam.ErrNotConnected) {
						markFailed(server)
						err = &ConnectionError{Err: err}
					}
					return nil, nil, err
				}

			case *steam.LoggedOnEvent:
				if e.Result != steamlang.EResult_OK {
					return refused(e.Result)
				}
				log.Printf("[STEAM] logged on at server %s, cell %d", server, e.CellId)
				a := approved()
				saveApproved(opts, a)
				return newSession(sc, opts, uint64(e.ClientSteamId), e.CellId), a, nil

			case *steam.LogOnFailedEvent:
				return refused(e.Result)

			case steam.FatalErrorEvent:
				markFailed(server)
				log.Printf("[STEAM] server %s: %v", server, error(e))
				a := approved()
				saveApproved(opts, a)
				return nil, a, &ConnectionError{Err: error(e)}
			}
		}
	}
}

// saveApproved persists the refresh token of an approved credential or QR
// login, so that future logins need no password.
func saveApproved(opts Options, a *Approved) {
	if opts.Store == nil || opts.Anonymous || a == nil {
		return
	}
	user := opts.Username
	if user == "" {
		user = a.Username
	}
	if user == "" {
		return
	}
	if err := opts.Store.SaveToken(user, state.Token{RefreshToken: a.RefreshToken, GuardData: a.GuardData}); err != nil {
		log.Printf("[STEAM] the sign-in could not be saved: %v", err)
	}
}
