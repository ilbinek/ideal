package server

import (
	"errors"
	"testing"

	"arma3modmanager/internal/database"
)

// tellingAddon is an add-on that only ever answers Tell.
type tellingAddon struct {
	tried bool
	err   error
	said  []string
}

func (a *tellingAddon) ServerMod(*database.Server) string                  { return "" }
func (a *tellingAddon) Prepare(*database.Server, string) ([]string, error) { return nil, nil }
func (a *tellingAddon) Shutdown(int) bool                                  { return false }
func (a *tellingAddon) Tell(_ int, message string) (bool, error) {
	a.said = append(a.said, message)
	return a.tried, a.err
}

func TestWarnPlayersPrefersTheAddonAndFallsBackToRcon(t *testing.T) {
	var rconSaid []string
	var rconErr error
	old := rconMessage
	rconMessage = func(_ int, message string) error {
		rconSaid = append(rconSaid, message)
		return rconErr
	}
	t.Cleanup(func() { rconMessage = old })

	m := &Manager{}
	failed := errors.New("the server did not answer in time")

	cases := []struct {
		name    string
		addon   *tellingAddon
		rconErr error
		via     string
		rcon    int // messages that went over RCON
		err     error
		routine bool
	}{
		{name: "add-on carries it", addon: &tellingAddon{tried: true}, via: ViaAddon},
		{name: "no mission, RCON carries it", addon: &tellingAddon{err: errors.New("no mission")}, via: ViaRCon, rcon: 1},
		{name: "add-on failed, RCON carries it", addon: &tellingAddon{tried: true, err: failed}, via: ViaRCon, rcon: 1},
		{name: "no add-on at all", via: ViaRCon, rcon: 1},
		{name: "neither can", addon: &tellingAddon{err: errors.New("not connected")}, rconErr: errRConUnavailable, rcon: 1, err: errCannotReachPlayers, routine: true},
		{name: "add-on failed and there is no RCON", addon: &tellingAddon{tried: true, err: failed}, rconErr: errRConUnavailable, rcon: 1, err: failed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rconSaid, rconErr = nil, c.rconErr
			m.addon = nil
			if c.addon != nil {
				m.addon = c.addon
			}
			via, err := m.WarnPlayers(1, "restart in 5 minutes")
			if via != c.via || !errors.Is(err, c.err) || (c.err == nil) != (err == nil) {
				t.Errorf("WarnPlayers = %q, %v; want %q, %v", via, err, c.via, c.err)
			}
			if len(rconSaid) != c.rcon {
				t.Errorf("%d message(s) over RCON, want %d", len(rconSaid), c.rcon)
			}
			if CannotReachPlayers(err) != c.routine {
				t.Errorf("CannotReachPlayers(%v) = %v", err, !c.routine)
			}
		})
	}
}
