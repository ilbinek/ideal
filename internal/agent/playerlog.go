package agent

import (
	"log"
	"time"

	"arma3modmanager/internal/database"
)

// The player log is written here, from what the add-on reports: a stay opens
// when a player connects and closes when they leave. Every half minute the
// add-on sends the whole list of who is connected, and the log is brought in
// line with it, which is what repairs it after Ideal or the add-on missed
// something.
//
// Only people are logged. Headless clients and the server's own entry have no
// Steam id and are left out.

// leavingFor is how long a kick or ban explains a player's leaving. A player
// the game did not remove after all, and who leaves by themselves much later,
// was not kicked.
const leavingFor = time.Minute

// leavingMark notes that Ideal is removing a player, so that their leaving is
// logged as that and not as their own doing.
type leavingMark struct {
	reason string
	at     time.Time
}

// markLeaving notes, before the command goes out, why a player is about to
// leave: the game reports them gone in the same breath as it answers.
func (h *Hub) markLeaving(serverID int, uid, reason string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if st := h.servers[serverID]; st != nil {
		if st.leaving == nil {
			st.leaving = map[string]leavingMark{}
		}
		st.leaving[uid] = leavingMark{reason: reason, at: h.now()}
	}
}

// unmarkLeaving takes the note back: the command did not go through.
func (h *Hub) unmarkLeaving(serverID int, uid string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if st := h.servers[serverID]; st != nil {
		delete(st.leaving, uid)
	}
}

// takeLeavingLocked returns why a player left, and forgets the note.
func (st *serverState) takeLeavingLocked(uid string, now time.Time, otherwise string) string {
	mark, ok := st.leaving[uid]
	if !ok {
		return otherwise
	}
	delete(st.leaving, uid)
	if now.Sub(mark.at) > leavingFor {
		return otherwise
	}
	return mark.reason
}

func logFailure(what string, serverID int, err error) {
	if err != nil {
		log.Printf("[AGENT] player log of server %d: %s: %v", serverID, what, err)
	}
}

// playerJoined opens a stay.
func playerJoined(serverID int, uid, name, mission string, at time.Time) {
	if !steamID.MatchString(uid) {
		return
	}
	logFailure("recording a join", serverID, database.OpenPlayerSession(serverID, uid, name, mission, at.Unix()))
}

// playerLeft closes a stay.
func playerLeft(serverID int, uid, reason string, at time.Time) {
	logFailure("recording a leave", serverID, database.ClosePlayerSession(serverID, uid, at.Unix(), reason))
}

// everyoneLeft closes every open stay on a server.
func everyoneLeft(serverID int, reason string, at time.Time) {
	logFailure("closing the open stays", serverID, database.CloseServerPlayerSessions(serverID, at.Unix(), reason))
}

// reconcilePlayers brings the log in line with the full list of who is
// connected. Someone on the list without an open stay joined unseen; an open
// stay of someone not on the list ended unseen, unless reasons knows better.
func reconcilePlayers(serverID int, roster []Player, mission string, reasons map[string]string, at time.Time) {
	open, err := database.OpenPlayerSessions(serverID)
	if err != nil {
		logFailure("reading the open stays", serverID, err)
		return
	}
	here := make(map[string]bool, len(roster))
	for _, p := range roster {
		if p.Headless || !steamID.MatchString(p.UID) {
			continue
		}
		here[p.UID] = true
		if _, ok := open[p.UID]; !ok {
			playerJoined(serverID, p.UID, p.Name, mission, at)
		}
	}
	for uid := range open {
		if here[uid] {
			continue
		}
		reason := reasons[uid]
		if reason == "" {
			reason = database.LeftUnseen
		}
		playerLeft(serverID, uid, reason, at)
	}
}

// closeStaleStays ends the stays that are still open on servers which are not
// running: they stopped while Ideal was not there to see it.
func (h *Hub) closeStaleStays() {
	servers, err := database.GetServers()
	if err != nil {
		return
	}
	now := h.now()
	for i := range servers {
		if running, _ := h.running(servers[i].ID); !running {
			everyoneLeft(servers[i].ID, database.LeftUnseen, now)
		}
	}
}

// pruneEvery is how often the log is cleared of what is past its keep time.
const pruneEvery = time.Hour

// prunePlayerLog deletes the stays that ended longer ago than the log is kept.
func (h *Hub) prunePlayerLog() {
	settings, err := database.GetAgentSettings()
	if err != nil || settings.PlayerLogDays <= 0 {
		return
	}
	cutoff := h.now().Add(-time.Duration(settings.PlayerLogDays) * 24 * time.Hour)
	n, err := database.PrunePlayerSessions(cutoff.Unix())
	if err != nil {
		log.Printf("[AGENT] pruning the player log: %v", err)
		return
	}
	if n > 0 {
		log.Printf("[AGENT] removed %d player log entries older than %d days", n, settings.PlayerLogDays)
	}
}
