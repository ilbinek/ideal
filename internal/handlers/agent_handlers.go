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

// connectedPlayer is someone who is on a server right now.
type connectedPlayer struct {
	agent.Player
	// Since is when they joined, in unix seconds; 0 when Ideal did not see it.
	Since int64 `json:"since,omitempty"`
}

// GetServerPlayersHandler returns who is connected to a server, as its add-on
// reports it, with the time each of them joined.
func GetServerPlayersHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	open, err := database.OpenPlayerSessions(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to read the player log")
		return
	}
	players := []connectedPlayer{}
	for _, p := range agent.Default.Players(id) {
		players = append(players, connectedPlayer{Player: p, Since: open[p.UID].JoinedAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"players": players})
}

// GetServerPlayerLogHandler returns a page of a server's player log, newest
// first: ?before= is the last id of the page before, ?q= a part of a name or
// the start of a Steam id.
func GetServerPlayerLogHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	search := q.Get("q")
	if len(search) > 100 {
		search = search[:100]
	}
	// One more than asked for says whether there is a next page.
	sessions, err := database.ListPlayerSessions(id, limit+1, before, search)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to read the player log")
		return
	}
	more := len(sessions) > limit
	if more {
		sessions = sessions[:limit]
	}
	days := 0
	if settings, err := database.GetAgentSettings(); err == nil {
		days = settings.PlayerLogDays
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions, "more": more, "keptDays": days})
}
