package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"arma3modmanager/internal/agent"
	"arma3modmanager/internal/database"
	"arma3modmanager/internal/server"
)

// agentCommander is what these handlers ask of the add-on's hub.
type agentCommander interface {
	Say(serverID int, message string) error
	Kick(serverID int, uid string) (agent.Player, error)
	Ban(serverID int, uid string) (agent.Player, error)
	Lock(serverID int) error
	Unlock(serverID int) error
	Mission(serverID int, action, name string) error
	CanCommand(serverID int) error
	RunSQF(serverID int, code string) (agent.SQFResult, error)
}

// agentCommands is the hub; tests replace it.
var agentCommands agentCommander = agent.Default

// writeAgentError answers a command that did not go through. Most of the
// reasons are a state of the server, not a fault: no mission is running, the
// player has left.
func writeAgentError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	var input *agent.InputError
	switch {
	case errors.As(err, &input):
		status = http.StatusBadRequest
	case agent.Unreachable(err),
		errors.Is(err, agent.ErrNotOnServer),
		errors.Is(err, agent.ErrRefused),
		errors.Is(err, agent.ErrNoCommandPassword):
		status = http.StatusConflict
	case errors.Is(err, agent.ErrTimeout):
		status = http.StatusGatewayTimeout
	}
	msg := err.Error()
	msg = strings.ToUpper(msg[:1]) + msg[1:]
	if !strings.HasSuffix(msg, ".") {
		msg += "."
	}
	writeError(w, status, msg)
}

// agentServerID reads the server id of a command's path.
func agentServerID(w http.ResponseWriter, r *http.Request) (int, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return 0, false
	}
	return id, true
}

// AgentSayHandler shows a message in the chat of everyone playing.
func AgentSayHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := agentServerID(w, r)
	if !ok {
		return
	}
	var body struct {
		Message string `json:"message"`
	}
	if !decodeSmallJSON(w, r, &body) {
		return
	}
	if err := agentCommands.Say(id, body.Message); err != nil {
		writeAgentError(w, err)
		return
	}
	recordRequest(id, database.EventSaid, r, agent.CleanMessage(body.Message))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func playerLabel(p agent.Player) string {
	return fmt.Sprintf("%s (%s)", p.Name, p.UID)
}

// AgentKickHandler removes a connected player from the server.
func AgentKickHandler(w http.ResponseWriter, r *http.Request) {
	agentRemovePlayer(w, r, agentCommands.Kick, database.EventPlayerKicked)
}

// AgentBanHandler puts a connected player on the game's ban list and removes
// them from the server.
func AgentBanHandler(w http.ResponseWriter, r *http.Request) {
	agentRemovePlayer(w, r, agentCommands.Ban, database.EventPlayerBanned)
}

func agentRemovePlayer(w http.ResponseWriter, r *http.Request, remove func(int, string) (agent.Player, error), event string) {
	id, ok := agentServerID(w, r)
	if !ok {
		return
	}
	var body struct {
		UID string `json:"uid"`
	}
	if !decodeSmallJSON(w, r, &body) {
		return
	}
	player, err := remove(id, strings.TrimSpace(body.UID))
	if err != nil {
		writeAgentError(w, err)
		return
	}
	recordRequest(id, event, r, playerLabel(player))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "player": player})
}

// AgentLockHandler keeps new players from joining.
func AgentLockHandler(w http.ResponseWriter, r *http.Request) {
	agentSimple(w, r, agentCommands.Lock, database.EventServerLocked)
}

// AgentUnlockHandler lets new players in again.
func AgentUnlockHandler(w http.ResponseWriter, r *http.Request) {
	agentSimple(w, r, agentCommands.Unlock, database.EventServerUnlocked)
}

func agentSimple(w http.ResponseWriter, r *http.Request, do func(int) error, event string) {
	id, ok := agentServerID(w, r)
	if !ok {
		return
	}
	if err := do(id); err != nil {
		writeAgentError(w, err)
		return
	}
	recordRequest(id, event, r, "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// missionExists reports whether a server's mpmissions folder has that mission,
// and returns its name as the file spells it.
func missionExists(slug, name string) (string, bool) {
	missions, err := server.ListMissions(slug)
	if err != nil {
		return "", false
	}
	for _, m := range missions {
		// ListMissions returns .pbo files only, in whatever case the suffix is.
		if base := m.Name[:len(m.Name)-len(".pbo")]; strings.EqualFold(base, name) {
			return base, true
		}
	}
	return "", false
}

// AgentMissionHandler restarts the running mission, sends everyone back to
// the role or mission selection, or loads another mission from the server's
// mpmissions folder.
func AgentMissionHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := agentServerID(w, r)
	if !ok {
		return
	}
	var body struct {
		Action  string `json:"action"`
		Mission string `json:"mission"`
	}
	if !decodeSmallJSON(w, r, &body) {
		return
	}
	name, detail := "", ""
	switch body.Action {
	case agent.MissionRestart:
		detail = "restarted the mission"
	case agent.MissionReassign:
		detail = "sent everyone back to the role selection"
	case agent.MissionSelect:
		detail = "went back to the mission selection"
	case agent.MissionChange:
		srv, err := database.GetServer(id)
		if err != nil {
			writeError(w, http.StatusNotFound, "server not found")
			return
		}
		found, ok := missionExists(srv.Slug, strings.TrimSpace(body.Mission))
		if !ok {
			writeError(w, http.StatusBadRequest, "This server's mpmissions folder has no such mission.")
			return
		}
		name, detail = found, "changed the mission to "+found
	default:
		writeError(w, http.StatusBadRequest, "unknown action")
		return
	}
	if err := agentCommands.Mission(id, body.Action, name); err != nil {
		writeAgentError(w, err)
		return
	}
	recordRequest(id, database.EventMissionControl, r, detail)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// firstLine is the beginning of some code, for the one line a History entry
// shows of it.
func firstLine(code string) string {
	for _, line := range strings.Split(code, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			if runes := []rune(line); len(runes) > 120 {
				return string(runes[:120]) + "…"
			}
			return line
		}
	}
	return ""
}

// AgentSQFHandler runs code on a server, in the running mission, and returns
// what it came to. For full admins.
//
// The run is written into the server's History before the code is sent, with
// who ran it and the code itself: code that takes the server down must not
// take the record of itself with it. If it cannot be recorded, it is not run.
func AgentSQFHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := agentServerID(w, r)
	if !ok {
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if !decodeSmallJSON(w, r, &body) {
		return
	}
	code, err := agent.CleanSQF(body.Code)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	// A server that cannot take the code now is told so without an entry
	// for something that never ran.
	if err := agentCommands.CanCommand(id); err != nil {
		writeAgentError(w, err)
		return
	}
	data, _ := json.Marshal(map[string]string{"code": code})
	if err := database.AddServerEventData(id, database.EventSQFRun, string(requestActor(r)), firstLine(code), string(data)); err != nil {
		log.Printf("[SERVER] recording a console run for server %d: %v", id, err)
		writeError(w, http.StatusInternalServerError, "The code was not run, because the run could not be written into the server's History.")
		return
	}
	result, err := agentCommands.RunSQF(id, code)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
