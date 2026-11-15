package handlers

import (
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/server"
)

// maxRestartLeadMinutes bounds how far ahead a restart can be asked for.
const maxRestartLeadMinutes = 180

// restartCancelledMessage is what players are told when a restart they were
// warned about is called off.
const restartCancelledMessage = "The server restart has been called off"

// Seams for tests.
var (
	serverRunning = func(id int) bool { running, _ := server.Default.Running(id); return running }
	serverPlayers = func(id int) (int, bool) { return server.Default.PlayerCount(id) }
	tellPlayers   = func(id int, message string) error { _, err := server.Default.WarnPlayers(id, message); return err }
)

func recordRequest(serverID int, kind string, r *http.Request, detail string) {
	if err := database.AddServerEvent(serverID, kind, string(requestActor(r)), detail); err != nil {
		log.Printf("[SERVER] recording %s for server %d: %v", kind, serverID, err)
	}
}

// RequestRestartHandler asks for a restart in so many minutes. The players are
// told at once and again at the server's usual warning times. Stopping,
// starting or restarting the server by hand before then replaces the request.
func RequestRestartHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	var body struct {
		Minutes int `json:"minutes"`
	}
	if !decodeSmallJSON(w, r, &body) {
		return
	}
	if body.Minutes < 1 || body.Minutes > maxRestartLeadMinutes {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("minutes must be between 1 and %d", maxRestartLeadMinutes))
		return
	}
	if !serverRunning(id) {
		writeError(w, http.StatusConflict, "the server is not running")
		return
	}
	at := time.Now().Add(time.Duration(body.Minutes) * time.Minute).Unix()
	if err := database.RequestRestartAt(id, at, string(requestActor(r))); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save the request")
		return
	}
	recordRequest(id, database.EventRestartRequested, r, fmt.Sprintf("in %d minute(s), with warnings to the players", body.Minutes))
	reloadAutomation()
	writeJSON(w, http.StatusOK, map[string]any{"adhocRestartAt": at})
}

// RequestRestartWhenEmptyHandler asks for a restart as soon as the server has
// had no players for a minute. It needs something that can count players.
func RequestRestartWhenEmptyHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	if !serverRunning(id) {
		writeError(w, http.StatusConflict, "the server is not running")
		return
	}
	if _, known := serverPlayers(id); !known {
		writeError(w, http.StatusConflict, "Ideal cannot tell how many players this server has, so it cannot wait for it to be empty. That needs the server add-on, connected.")
		return
	}
	if err := database.RequestRestartWhenEmpty(id, string(requestActor(r))); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save the request")
		return
	}
	recordRequest(id, database.EventRestartRequested, r, "as soon as the server is empty")
	reloadAutomation()
	writeJSON(w, http.StatusOK, map[string]bool{"restartWhenEmpty": true})
}

// CancelRequestedRestartHandler calls off whichever restart was asked for.
// Players who were warned about a timed one are told.
func CancelRequestedRestartHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	a, err := database.GetServerAutomation(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to read the request")
		return
	}
	if a.AdhocRestartAt == 0 && !a.RestartWhenEmpty {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": false})
		return
	}
	if err := database.ClearRequestedRestart(id); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to cancel the restart")
		return
	}
	recordRequest(id, database.EventRestartCancelled, r, "")
	if a.AdhocRestartAt > 0 && serverRunning(id) {
		// Not waited for: a server that cannot be spoken to simply does not hear it.
		go func() {
			if err := tellPlayers(id, restartCancelledMessage); err != nil && !server.CannotReachPlayers(err) {
				log.Printf("[SERVER] telling players of server %d that the restart is off: %v", id, err)
			}
		}()
	}
	reloadAutomation()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
