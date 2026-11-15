package handlers

import (
	"net/http"
	"strconv"

	"arma3modmanager/internal/agent"
	"arma3modmanager/internal/agentaddon"
	"arma3modmanager/internal/database"
	"arma3modmanager/internal/server"
)

// serverAgentView is what a server's page shows of the add-on.
type serverAgentView struct {
	// Enabled is the server's own switch. It takes effect at the next start.
	Enabled bool `json:"enabled"`
	// Available says whether this build of Ideal carries the add-on at all,
	// and Reason why not.
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	// Players are who is connected right now, as far as the add-on has said.
	Players []agent.Player `json:"players"`
}

// GetServerAgentHandler returns the add-on's switch for a server and who is
// connected to it. The live status is part of the server's status snapshot.
func GetServerAgentHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	enabled, err := database.ServerAgentEnabled(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	writeJSON(w, http.StatusOK, serverAgentView{
		Enabled:   enabled,
		Available: agentaddon.Available(),
		Reason:    agentaddon.WhyUnavailable(),
		Players:   agent.Default.Players(id),
	})
}

// PutServerAgentHandler switches the add-on on or off for a server.
func PutServerAgentHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !decodeSmallJSON(w, r, &body) {
		return
	}
	if body.Enabled == nil {
		writeError(w, http.StatusBadRequest, "enabled is required")
		return
	}
	if err := database.SetServerAgentEnabled(id, *body.Enabled); err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	recordRequest(id, eventAgentSwitch(*body.Enabled), r, "takes effect at the next start")
	// The launch preview and the status both show it.
	server.Default.Broadcast()
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": *body.Enabled})
}

func eventAgentSwitch(on bool) string {
	if on {
		return database.EventAgentEnabled
	}
	return database.EventAgentDisabled
}
