package automation

import (
	"strings"
	"testing"
	"time"

	"arma3modmanager/internal/database"
)

func (h *harness) running(since time.Duration) {
	h.ops.mu.Lock()
	defer h.ops.mu.Unlock()
	h.ops.running[h.id] = true
	h.ops.startedAt[h.id] = h.clock.Add(-since)
}

func (h *harness) said() []string {
	h.ops.mu.Lock()
	defer h.ops.mu.Unlock()
	return append([]string(nil), h.ops.messages...)
}

func (h *harness) restarts() int {
	h.ops.mu.Lock()
	defer h.ops.mu.Unlock()
	return h.ops.restarts
}

func (h *harness) players(n int, known bool) {
	h.ops.mu.Lock()
	defer h.ops.mu.Unlock()
	h.ops.players, h.ops.playersKnown = n, known
}

func (h *harness) requestIn(d time.Duration) {
	h.t.Helper()
	if err := database.RequestRestartAt(h.id, h.clock.Add(d).Unix(), "Alice"); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) lastEvent(kind string) string {
	h.t.Helper()
	events, err := database.ListServerEvents(h.id, 100, 0)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, e := range events {
		if e.Kind == kind {
			return e.Detail
		}
	}
	return ""
}

// A restart in 12 minutes on a server that warns at 15, 5 and 1: the players
// hear "12 minutes" at once, then at 5 and at 1, and then it restarts.
func TestRequestedRestartWarnsAndFires(t *testing.T) {
	h := newHarness(t)
	h.setToggles(false, false)
	// A server that started a minute ago: the schedule would not restart it
	// yet, but this is what someone asked for.
	h.running(time.Minute)
	h.requestIn(12 * time.Minute)

	h.advance(time.Second)
	if got := h.said(); len(got) != 1 || got[0] != "Server restarting in 12 minute(s)" {
		t.Fatalf("at once: %q", got)
	}
	h.advance(6 * time.Minute)
	if got := h.said(); len(got) != 1 {
		t.Fatalf("before the 5-minute mark: %q", got)
	}
	h.advance(time.Minute + time.Second) // 7:02 in, 4:58 left
	if got := h.said(); len(got) != 2 || got[1] != "Server restarting in 5 minute(s)" {
		t.Fatalf("at 5 minutes: %q", got)
	}
	h.advance(4 * time.Minute) // 0:58 left
	if got := h.said(); len(got) != 3 || got[2] != "Server restarting in 1 minute(s)" {
		t.Fatalf("at 1 minute: %q", got)
	}
	if h.restarts() != 0 {
		t.Fatal("restarted early")
	}
	h.advance(time.Minute)
	if h.restarts() != 1 {
		t.Fatalf("restarts = %d", h.restarts())
	}
	if a := h.automation(); a.AdhocRestartAt != 0 || a.OwedStart != database.OwedNone {
		t.Errorf("after the restart: %+v", a)
	}
	if detail := h.lastEvent(database.EventPlannedRestart); !strings.Contains(detail, "Alice") {
		t.Errorf("history: %q", detail)
	}
	// It does not fire again.
	h.advance(time.Minute)
	if h.restarts() != 1 || len(h.said()) != 3 {
		t.Errorf("fired again: %d restarts, %q", h.restarts(), h.said())
	}
}

// Pausing automation holds back what Ideal does on its own, not what a person
// has just asked for.
func TestRequestedRestartIgnoresThePause(t *testing.T) {
	h := newHarness(t)
	h.setToggles(false, false)
	if err := database.SaveAutomationSettings(database.AutomationSettings{Paused: true, WarningTemplate: "Restart in {minutes}"}); err != nil {
		t.Fatal(err)
	}
	h.running(time.Hour)
	h.requestIn(time.Minute)
	h.advance(time.Second)
	h.advance(time.Minute)
	if h.restarts() != 1 {
		t.Fatalf("restarts = %d", h.restarts())
	}
}

func TestRequestedRestartIsDroppedWhenTheServerIsNotRunning(t *testing.T) {
	h := newHarness(t)
	h.setToggles(false, false)
	h.requestIn(5 * time.Minute)
	h.advance(time.Second)
	if a := h.automation(); a.AdhocRestartAt != 0 {
		t.Fatalf("the request survived: %+v", a)
	}
	if detail := h.lastEvent(database.EventPlannedSkipped); !strings.Contains(detail, "not running") {
		t.Errorf("history: %q", detail)
	}
	if len(h.said()) != 0 || h.restarts() != 0 {
		t.Errorf("acted on a stopped server: %q, %d", h.said(), h.restarts())
	}
}

// Ideal was down when the time came. Coming back up and restarting the server
// out of the blue would be worse than not restarting it.
func TestRequestedRestartThatWentByIsNotCaughtUp(t *testing.T) {
	h := newHarness(t)
	h.setToggles(false, false)
	h.running(time.Hour)
	if err := database.RequestRestartAt(h.id, t0.Add(-10*time.Minute).Unix(), "Alice"); err != nil {
		t.Fatal(err)
	}
	h.advance(time.Second)
	if h.restarts() != 0 {
		t.Fatal("restarted for a time that had gone by")
	}
	if a := h.automation(); a.AdhocRestartAt != 0 {
		t.Errorf("the request survived: %+v", a)
	}
	if detail := h.lastEvent(database.EventPlannedSkipped); !strings.Contains(detail, "went by") {
		t.Errorf("history: %q", detail)
	}
}

// Stopping or restarting by hand before the time replaces the request.
func TestManualActionReplacesARequestedRestart(t *testing.T) {
	h := newHarness(t)
	h.setToggles(false, false)
	h.running(time.Hour)
	h.requestIn(10 * time.Minute)
	h.advance(time.Second)
	if err := database.RecordManualRestart(h.id); err != nil {
		t.Fatal(err)
	}
	h.advance(10 * time.Minute)
	if h.restarts() != 0 {
		t.Fatal("the replaced request still fired")
	}
	if err := database.RequestRestartWhenEmpty(h.id, "Alice"); err != nil {
		t.Fatal(err)
	}
	if err := database.RecordManualStop(h.id); err != nil {
		t.Fatal(err)
	}
	if a := h.automation(); a.RestartWhenEmpty || a.AdhocRestartAt != 0 {
		t.Errorf("after a manual stop: %+v", a)
	}
}

func TestRestartWhenEmpty(t *testing.T) {
	h := newHarness(t)
	h.setToggles(false, false)
	h.running(time.Hour)
	if err := database.RequestRestartWhenEmpty(h.id, "Alice"); err != nil {
		t.Fatal(err)
	}

	// Nobody can tell how many players there are: that is not "empty".
	h.players(0, false)
	h.advance(5 * time.Minute)
	if h.restarts() != 0 {
		t.Fatal("restarted without knowing the player count")
	}

	h.players(3, true)
	h.advance(5 * time.Minute)
	if h.restarts() != 0 {
		t.Fatal("restarted with players on")
	}

	// The last one leaves, but someone is back within the minute.
	h.players(0, true)
	h.advance(time.Second)
	h.advance(40 * time.Second)
	h.players(1, true)
	h.advance(time.Second)
	h.players(0, true)
	h.advance(time.Second)
	h.advance(40 * time.Second)
	if h.restarts() != 0 {
		t.Fatal("restarted before the server had been empty for a minute")
	}
	h.advance(25 * time.Second)
	if h.restarts() != 1 {
		t.Fatalf("restarts = %d", h.restarts())
	}
	if a := h.automation(); a.RestartWhenEmpty {
		t.Errorf("the request survived: %+v", a)
	}
	if detail := h.lastEvent(database.EventPlannedRestart); !strings.Contains(detail, "when empty") {
		t.Errorf("history: %q", detail)
	}
	// Nobody is told: there is nobody there.
	if len(h.said()) != 0 {
		t.Errorf("warnings on an empty server: %q", h.said())
	}
	// Once only.
	h.advance(5 * time.Minute)
	if h.restarts() != 1 {
		t.Errorf("fired again: %d", h.restarts())
	}
}

func TestRequestedRestartShowsInTheStatus(t *testing.T) {
	h := newHarness(t)
	h.setToggles(false, false)
	h.running(time.Hour)
	h.requestIn(30 * time.Minute)
	h.advance(time.Second)
	view := h.c.view.Load()
	if view == nil || view.servers[h.id].adhocRestartAt != t0.Add(30*time.Minute).Unix() {
		t.Fatalf("status view: %+v", view)
	}
	if err := database.RequestRestartWhenEmpty(h.id, "Bob"); err != nil {
		t.Fatal(err)
	}
	h.advance(time.Second)
	st := h.c.view.Load().servers[h.id]
	if st.adhocRestartAt != 0 || !st.restartWhenEmpty {
		t.Errorf("one request replaces the other: %+v", st)
	}
}
