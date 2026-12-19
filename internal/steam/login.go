package steam

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"time"

	"github.com/tbdevent/gosteam/pkg/client"
	"github.com/tbdevent/gosteam/pkg/state"
)

// Every try gets another Steam server. Some of them drop the connection at
// once, others approve a sign-in and then refuse the logon.
const (
	signInTries = 4 // starting an interactive sign-in
	logonTries  = 8 // logging on with a token while someone is waiting for it
	resumeTries = 4 // logging on with a token in the background
)

// tokenLogonLimit ends one logon with a token. Nobody has to do anything for it,
// so a server that stays silent is not worth more.
const tokenLogonLimit = 45 * time.Second

// Seams for tests.
var (
	login      = client.LoginApproved
	retryPause = 2 * time.Second
)

// rejected reports whether Steam turned the sign-in itself down.
func rejected(err error) bool {
	var refusal *client.LogonError
	return errors.As(err, &refusal) && refusal.Rejected()
}

// pointless reports whether another server would give the same answer, or
// asking one would make things worse.
func pointless(err error) bool {
	var refusal *client.LogonError
	return errors.As(err, &refusal) && (refusal.Rejected() || refusal.Throttled())
}

// pause waits before the next try and reports whether there should be one.
func pause(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(retryPause):
		return true
	}
}

// tokenLogon logs on with the token stored for username, at up to tries servers.
func tokenLogon(ctx context.Context, store *state.Store, username string, onDisconnected func(), tries int) (*client.Session, error) {
	for try := 1; ; try++ {
		tryCtx, cancel := context.WithTimeout(ctx, tokenLogonLimit)
		sess, _, err := login(tryCtx, client.Options{Username: username, Store: store, OnDisconnected: onDisconnected})
		cancel()
		if err == nil {
			return sess, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		log.Printf("[STEAM] logon with the saved login, try %d of %d: %v", try, tries, err)
		if try >= tries || pointless(err) || !pause(ctx) {
			return nil, err
		}
	}
}

// interactiveLogin runs the login someone started in the UI and returns the
// session and the name of the account.
func (m *Manager) interactiveLogin(ctx context.Context, opts client.Options) (*client.Session, string, error) {
	if !opts.UseQR {
		if _, ok := opts.Store.Token(opts.Username); ok {
			// Saved earlier, perhaps by a login that Steam approved and no
			// server accepted: that one needs no new code.
			sess, err := tokenLogon(ctx, opts.Store, opts.Username, opts.OnDisconnected, logonTries)
			if err == nil || !rejected(err) {
				return sess, opts.Username, err
			}
			log.Printf("[STEAM] the saved login no longer works, using the password")
			opts.IgnoreStoredToken = true
		}
	}

	// Starting over after the user got a QR code or was asked for a code would
	// ask them again for no reason they can see.
	var asked atomic.Bool
	guard, onURL := opts.Guard, opts.OnChallengeURL
	opts.Guard = func(kind client.GuardKind) (string, error) {
		asked.Store(true)
		return guard(kind)
	}
	opts.OnChallengeURL = func(url string) {
		asked.Store(true)
		onURL(url)
	}

	sess, approved, err := login(ctx, opts)
	for try := 2; try <= signInTries && approved == nil && !asked.Load() && connectionFailed(err) && pause(ctx); try++ {
		log.Printf("[STEAM] starting the sign-in again, try %d of %d", try, signInTries)
		sess, approved, err = login(ctx, opts)
	}
	username := opts.Username
	if approved != nil && approved.Username != "" {
		username = approved.Username
	}
	if err == nil || approved == nil || pointless(err) || ctx.Err() != nil {
		return sess, username, err
	}

	// Steam approved the sign-in, only this server did not take it. The token is
	// in the store by now.
	m.setState(State{
		Phase:    PhaseConnecting,
		Username: username,
		Message:  "Steam approved the sign-in, but the server did not accept it. Trying other servers…",
	})
	if !pause(ctx) {
		return nil, username, ctx.Err()
	}
	sess, err = tokenLogon(ctx, opts.Store, username, opts.OnDisconnected, logonTries)
	if err != nil && ctx.Err() == nil && !rejected(err) {
		next := "Log in again in a few minutes; no new code is needed."
		if opts.UseQR {
			next = "Downloads will use it once Steam accepts it, if this is the Steam username in Settings."
		}
		err = fmt.Errorf("Steam approved the sign-in of %s, but no server accepted it yet (%s). The sign-in is saved. %s", //nolint:staticcheck // shown as it is
			username, strings.TrimPrefix(err.Error(), "logon failed: "), next)
	}
	return sess, username, err
}

func connectionFailed(err error) bool {
	var broken *client.ConnectionError
	return errors.As(err, &broken)
}
