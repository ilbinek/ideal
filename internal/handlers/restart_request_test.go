package handlers

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"arma3modmanager/internal/database"
)

// pretendServer makes the handlers see a server that runs (or not) and whose
// player count is known (or not), and collects what the players are told.
func pretendServer(t *testing.T, running, playersKnown bool) (said func() []string) {
	t.Helper()
	oldRunning, oldPlayers, oldTell := serverRunning, serverPlayers, tellPlayers
	var mu sync.Mutex
	var messages []string
	told := make(chan struct{}, 8)
	serverRunning = func(int) bool { return running }
	serverPlayers = func(int) (int, bool) { return 0, playersKnown }
	tellPlayers = func(_ int, message string) error {
		mu.Lock()
		messages = append(messages, message)
		mu.Unlock()
		told <- struct{}{}
		return nil
	}
	t.Cleanup(func() { serverRunning, serverPlayers, tellPlayers = oldRunning, oldPlayers, oldTell })
	return func() []string {
		select {
		case <-told:
		case <-time.After(2 * time.Second):
		}
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), messages...)
	}
}

func TestRequestRestartInSomeMinutes(t *testing.T) {
	id := newAutomationServer(t)
	said := pretendServer(t, true, false)
	admin := serverAdmin(id)
	admin.DisplayName = "Alice"

	for _, bad := range []string{`{"minutes":0}`, `{"minutes":-5}`, `{"minutes":100000}`, `nonsense`} {
		if rec := callAs(t, admin, RequestRestartHandler, "POST", id, bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, rec.Code)
		}
	}
	before := time.Now().Unix()
	rec := callAs(t, admin, RequestRestartHandler, "POST", id, `{"minutes":10}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("request: %d %s", rec.Code, rec.Body)
	}
	a, _ := database.GetServerAutomation(id)
	if a.AdhocRestartAt < before+10*60 || a.AdhocRestartAt > before+10*60+5 || a.RequestedBy != "Alice" {
		t.Fatalf("stored request: %+v", a)
	}
	events, _ := database.ListServerEvents(id, 10, 0)
	if len(events) != 1 || events[0].Kind != database.EventRestartRequested || events[0].Actor != "Alice" {
		t.Errorf("history: %+v", events)
	}

	// Calling it off tells the players who were warned.
	rec = callAs(t, admin, CancelRequestedRestartHandler, "DELETE", id, "")
	if rec.Code != http.StatusOK || !decode[map[string]bool](t, rec)["ok"] {
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body)
	}
	if got := said(); len(got) != 1 || got[0] != restartCancelledMessage {
		t.Errorf("players were told: %q", got)
	}
	if a, _ := database.GetServerAutomation(id); a.AdhocRestartAt != 0 {
		t.Errorf("after the cancel: %+v", a)
	}
	// Nothing left to cancel is not an error.
	rec = callAs(t, admin, CancelRequestedRestartHandler, "DELETE", id, "")
	if rec.Code != http.StatusOK || decode[map[string]bool](t, rec)["ok"] {
		t.Errorf("second cancel: %d %s", rec.Code, rec.Body)
	}
}

func TestRequestRestartNeedsARunningServer(t *testing.T) {
	id := newAutomationServer(t)
	pretendServer(t, false, true)
	if rec := callAs(t, fullAdmin(), RequestRestartHandler, "POST", id, `{"minutes":10}`); rec.Code != http.StatusConflict {
		t.Errorf("timed restart of a stopped server: %d", rec.Code)
	}
	if rec := callAs(t, fullAdmin(), RequestRestartWhenEmptyHandler, "POST", id, ""); rec.Code != http.StatusConflict {
		t.Errorf("when-empty restart of a stopped server: %d", rec.Code)
	}
	if a, _ := database.GetServerAutomation(id); a.AdhocRestartAt != 0 || a.RestartWhenEmpty {
		t.Errorf("a refused request was stored: %+v", a)
	}
}

func TestRestartWhenEmptyNeedsAPlayerCount(t *testing.T) {
	id := newAutomationServer(t)
	pretendServer(t, true, false)
	rec := callAs(t, fullAdmin(), RequestRestartWhenEmptyHandler, "POST", id, "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("without a player count: %d %s", rec.Code, rec.Body)
	}

	pretendServer(t, true, true)
	if rec := callAs(t, fullAdmin(), RequestRestartWhenEmptyHandler, "POST", id, ""); rec.Code != http.StatusOK {
		t.Fatalf("with a player count: %d %s", rec.Code, rec.Body)
	}
	if a, _ := database.GetServerAutomation(id); !a.RestartWhenEmpty {
		t.Errorf("stored request: %+v", a)
	}
	// A timed request takes its place.
	if rec := callAs(t, fullAdmin(), RequestRestartHandler, "POST", id, `{"minutes":5}`); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	if a, _ := database.GetServerAutomation(id); a.RestartWhenEmpty || a.AdhocRestartAt == 0 {
		t.Errorf("after the timed request: %+v", a)
	}
}
