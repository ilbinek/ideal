package automation

import (
	"log"
	"time"

	"arma3modmanager/internal/database"
)

// A restart a person asked for, apart from the schedule: at a time, with the
// players warned on the way, or as soon as the server is empty. Asking is the
// person's decision, so pausing automation does not hold it back; stopping,
// starting or restarting the server by hand replaces it.

const (
	// emptyFor is how long a server must have had no players before a restart
	// that waits for that goes ahead. Someone reconnecting after a crash to
	// desktop, or the first player of the evening still loading, is not "empty".
	emptyFor = 60 * time.Second
	// announceKey marks, in warnKey, the notice that goes out when a timed
	// restart is first seen: it has no warning offset of its own.
	announceKey = -1
)

// playerCounter is the part of the server manager that knows how many players
// a server has. It is optional: without it nothing can wait for "empty".
type playerCounter interface {
	PlayerCount(serverID int) (count int, known bool)
}

func (c *Coordinator) stepRequested(now time.Time, settings *database.AutomationSettings, all map[int]*database.ServerAutomation) {
	for id, a := range all {
		switch {
		case a.AdhocRestartAt > 0:
			c.stepTimedRestart(id, a, now, settings)
		case a.RestartWhenEmpty:
			c.stepRestartWhenEmpty(id, a, now)
		default:
			delete(c.emptySince, id)
		}
	}
}

func (c *Coordinator) stepTimedRestart(id int, a *database.ServerAutomation, now time.Time, settings *database.AutomationSettings) {
	if c.inflight[id] {
		return
	}
	due := time.Unix(a.AdhocRestartAt, 0)
	running, _ := c.ops.Running(id)
	busy := c.ops.CurrentOp(id) != ""

	if !running {
		// Stopped, crashed or being restarted by someone: the request is moot.
		// While an operation runs, leave it; that operation clears it or not.
		if !busy {
			c.dropRequest(id, "the server was not running")
		}
		return
	}

	if now.Before(due) {
		c.warnBeforeTimedRestart(id, a, now, due, settings)
		return
	}
	switch {
	case !due.After(c.startedAt) || now.Sub(due) > slotFireWindow:
		// Ideal was not running at the time, or something held it up for too
		// long. Restarting out of the blue now would be worse than not at all.
		c.dropRequest(id, "the time it was asked for went by")
	case busy:
		// Another operation is in progress; try again on the next tick, until
		// the window above closes.
	default:
		c.runRequested(id, "restart asked for by "+requester(a))
	}
}

// warnBeforeTimedRestart tells the players: once when the restart is first
// seen, with the time that is left, and then at the server's usual warning
// offsets as far as they still lie ahead.
func (c *Coordinator) warnBeforeTimedRestart(id int, a *database.ServerAutomation, now, due time.Time, settings *database.AutomationSettings) {
	slot := a.AdhocRestartAt
	if !c.warned[warnKey{id, slot, announceKey}] {
		c.warned[warnKey{id, slot, announceKey}] = true
		// Offsets that have passed already, or are due this very moment, are
		// covered by the notice going out now.
		for _, minutes := range a.WarnMinutes {
			if !now.Before(due.Add(-time.Duration(minutes) * time.Minute)) {
				c.warned[warnKey{id, slot, minutes}] = true
			}
		}
		left := int((due.Sub(now) + time.Minute - time.Nanosecond) / time.Minute)
		c.sendWarning(id, FormatWarning(settings.WarningTemplate, left), left)
		return
	}
	for _, minutes := range a.WarnMinutes {
		key := warnKey{id, slot, minutes}
		at := due.Add(-time.Duration(minutes) * time.Minute)
		if c.warned[key] || now.Before(at) {
			continue
		}
		c.warned[key] = true
		if now.Sub(at) <= warnGrace {
			c.sendWarning(id, FormatWarning(settings.WarningTemplate, minutes), minutes)
		}
	}
}

func (c *Coordinator) stepRestartWhenEmpty(id int, a *database.ServerAutomation, now time.Time) {
	if c.inflight[id] {
		return
	}
	running, _ := c.ops.Running(id)
	busy := c.ops.CurrentOp(id) != ""
	if !running {
		if !busy {
			delete(c.emptySince, id)
			c.dropRequest(id, "the server was not running")
		}
		return
	}

	counter, ok := c.ops.(playerCounter)
	if !ok {
		delete(c.emptySince, id)
		return
	}
	count, known := counter.PlayerCount(id)
	if !known || count > 0 {
		// Not knowing is not "empty": the request waits until something can tell.
		delete(c.emptySince, id)
		return
	}
	since, seen := c.emptySince[id]
	if !seen {
		c.emptySince[id] = now
		return
	}
	if now.Sub(since) < emptyFor || busy {
		return
	}
	delete(c.emptySince, id)
	c.runRequested(id, "restart when empty, asked for by "+requester(a))
}

func requester(a *database.ServerAutomation) string {
	if a.RequestedBy == "" {
		return "an admin"
	}
	return a.RequestedBy
}

// dropRequest forgets a requested restart that will not happen, and says why
// in the server's history.
func (c *Coordinator) dropRequest(id int, why string) {
	if err := database.ClearRequestedRestart(id); err != nil {
		log.Printf("[AUTOMATION] clearing the requested restart of server %d: %v", id, err)
		return
	}
	addEvent(id, database.EventPlannedSkipped, "the restart that was asked for did not happen: "+why)
}

// runRequested carries out a restart a person asked for. The request is
// cleared first, so it cannot fire twice; the guard then records the owed
// start with the server's lock held, as for a scheduled restart.
func (c *Coordinator) runRequested(serverID int, note string) {
	if err := database.ClearRequestedRestart(serverID); err != nil {
		// Without this it would fire again on every tick.
		log.Printf("[AUTOMATION] clearing the requested restart of server %d: %v", serverID, err)
		return
	}
	c.inflight[serverID] = true
	c.spawn(func() {
		attempted, err := c.ops.RestartPlanned(serverID, func() error {
			a, _, err := currentIntent(serverID)
			if err != nil {
				return err
			}
			if a.UserStopped {
				return errSkipped
			}
			if running, _ := c.ops.Running(serverID); !running {
				return errSkipped
			}
			return database.SetOwedStart(serverID, database.OwedPlanned)
		})
		c.post(event{result: &actionResult{
			serverID:  serverID,
			source:    sourceRequested,
			owed:      database.OwedPlanned,
			attempted: attempted,
			note:      note,
			err:       err,
		}})
	})
}

// requestedView is what status snapshots show of a requested restart.
func requestedView(a *database.ServerAutomation) (at int64, whenEmpty bool) {
	return a.AdhocRestartAt, a.RestartWhenEmpty
}
