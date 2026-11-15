package server

import (
	"log"

	"arma3modmanager/internal/database"
)

// AgentStatus is what the server add-on reports about a running server. It is
// filled in by the part of Ideal that listens to the add-on; this package only
// carries it in the status snapshot.
type AgentStatus struct {
	// State is one of the AgentState constants.
	State string `json:"state"`
	// Reason says, for the states "off" and "unavailable", why.
	Reason string `json:"reason,omitempty"`

	// What follows is known once the add-on has reported in.
	Mission string `json:"mission,omitempty"`
	World   string `json:"world,omitempty"`
	// MissionSince is when the running mission started, in unix seconds.
	MissionSince int64   `json:"missionSince,omitempty"`
	Players      int     `json:"players"`
	Headless     int     `json:"headless"`
	Units        int     `json:"units"`
	FPS          float64 `json:"fps"`
	FPSMin       float64 `json:"fpsMin"`
	// LastTick is when the game loop last gave a sign of life, in unix seconds.
	LastTick int64 `json:"lastTick,omitempty"`
}

// States of the add-on for one running server.
const (
	AgentOff         = "off"         // switched off for this server
	AgentUnavailable = "unavailable" // this build of Ideal, or this server binary, cannot have it
	AgentWaiting     = "waiting"     // the server runs, the add-on has not reported in (yet)
	AgentConnected   = "connected"   // reported in; no mission is running
	AgentPlaying     = "playing"     // a mission runs and the game loop ticks
	AgentFrozen      = "frozen"      // a mission runs but the game loop has gone quiet
)

// Addon is the server add-on as the manager sees it: something that rides
// along when a server is launched, and through which a running server can be
// spoken to. The manager asks it, and never needs to know what it is.
type Addon interface {
	// ServerMod returns the folder, relative to the server's own folder, that
	// goes into -serverMod for this server, or "" for none.
	ServerMod(srv *database.Server) string
	// Prepare makes that folder ready in instanceDir and returns what the
	// server process needs in its environment (KEY=value). It is called once
	// per launch, right before the process is started. On an error the server
	// is started without the add-on.
	Prepare(srv *database.Server, instanceDir string) (env []string, err error)
	// Tell shows a message to the players. tried is false when the add-on is
	// in no position to: not connected, or no mission is running.
	Tell(serverID int, message string) (tried bool, err error)
	// Shutdown asks the game to shut itself down, and reports whether the
	// game said it would.
	Shutdown(serverID int) bool
}

// SetAddon registers the add-on. Call it before servers are started.
func (m *Manager) SetAddon(addon Addon) {
	m.hookMu.Lock()
	defer m.hookMu.Unlock()
	m.addon = addon
}

func (m *Manager) launchAddon() Addon {
	m.hookMu.Lock()
	defer m.hookMu.Unlock()
	return m.addon
}

// addonServerMod returns the add-on's -serverMod entry for a server, or "".
func addonServerMod(srv *database.Server) string {
	if addon := Default.launchAddon(); addon != nil {
		return addon.ServerMod(srv)
	}
	return ""
}

// prepareAddon readies the add-on for a launch. It reports whether the add-on
// is to be loaded, and with what environment. A server never fails to start
// because its add-on could not be set up.
func (m *Manager) prepareAddon(srv *database.Server) (env []string, load bool) {
	addon := m.launchAddon()
	if addon == nil || addon.ServerMod(srv) == "" {
		return nil, false
	}
	env, err := addon.Prepare(srv, InstanceDir(srv.Slug))
	if err != nil {
		log.Printf("[SERVER] server %d starts without the add-on: %v", srv.ID, err)
		return nil, false
	}
	return env, true
}
