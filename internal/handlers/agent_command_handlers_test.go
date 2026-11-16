package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"arma3modmanager/internal/agent"
	"arma3modmanager/internal/database"
	"arma3modmanager/internal/server"
)

// fakeCommander records what the handlers ask of the add-on.
type fakeCommander struct {
	err   error
	calls []string
	// cannot is what CanCommand answers.
	cannot error
}

func (f *fakeCommander) note(s string) error { f.calls = append(f.calls, s); return f.err }

func (f *fakeCommander) Say(_ int, message string) error { return f.note("say " + message) }
func (f *fakeCommander) Kick(_ int, uid string) (agent.Player, error) {
	return agent.Player{UID: uid, Name: "Ann"}, f.note("kick " + uid)
}
func (f *fakeCommander) Ban(_ int, uid string) (agent.Player, error) {
	return agent.Player{UID: uid, Name: "Ann"}, f.note("ban " + uid)
}
func (f *fakeCommander) Lock(int) error   { return f.note("lock") }
func (f *fakeCommander) Unlock(int) error { return f.note("unlock") }
func (f *fakeCommander) Mission(_ int, action, name string) error {
	return f.note("mission " + action + " " + name)
}
func (f *fakeCommander) CanCommand(int) error { return f.cannot }
func (f *fakeCommander) RunSQF(_ int, code string) (agent.SQFResult, error) {
	return agent.SQFResult{Text: "42"}, f.note("sqf " + code)
}

func useFakeCommander(t *testing.T) *fakeCommander {
	t.Helper()
	f := &fakeCommander{}
	old := agentCommands
	agentCommands = f
	t.Cleanup(func() { agentCommands = old })
	return f
}

func lastEvent(t *testing.T, id int) database.ServerEvent {
	t.Helper()
	events, err := database.ListServerEvents(id, 1, 0)
	if err != nil || len(events) == 0 {
		t.Fatalf("no history: %v", err)
	}
	return events[0]
}

func TestAgentCommandsAreCarriedOutAndRecorded(t *testing.T) {
	id := newAutomationServer(t)
	f := useFakeCommander(t)
	admin := serverAdmin(id)

	rec := callAs(t, admin, AgentSayHandler, http.MethodPost, id, `{"message":"  Restart\nsoon "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("say: status %d: %s", rec.Code, rec.Body)
	}
	if e := lastEvent(t, id); e.Kind != database.EventSaid || e.Detail != "Restart soon" || e.Actor == "" {
		t.Errorf("say in the history: %+v", e)
	}

	rec = callAs(t, admin, AgentKickHandler, http.MethodPost, id, `{"uid":" 76561198000000001 "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("kick: status %d: %s", rec.Code, rec.Body)
	}
	if e := lastEvent(t, id); e.Kind != database.EventPlayerKicked || e.Detail != "Ann (76561198000000001)" {
		t.Errorf("kick in the history: %+v", e)
	}
	callAs(t, admin, AgentBanHandler, http.MethodPost, id, `{"uid":"76561198000000001"}`)
	if e := lastEvent(t, id); e.Kind != database.EventPlayerBanned {
		t.Errorf("ban in the history: %+v", e)
	}
	callAs(t, admin, AgentLockHandler, http.MethodPost, id, ``)
	if e := lastEvent(t, id); e.Kind != database.EventServerLocked {
		t.Errorf("lock in the history: %+v", e)
	}
	callAs(t, admin, AgentUnlockHandler, http.MethodPost, id, ``)
	if e := lastEvent(t, id); e.Kind != database.EventServerUnlocked {
		t.Errorf("unlock in the history: %+v", e)
	}

	// A mission to change to has to be in the server's own folder; its name
	// is taken as the file spells it.
	srv, _ := database.GetServer(id)
	missions := filepath.Join(server.InstanceDir(srv.Slug), "mpmissions")
	if err := os.MkdirAll(missions, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(missions, "Co10_Escape.Altis.pbo"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := len(f.calls)
	for _, bad := range []string{
		`{"action":"change","mission":"nothere.Altis"}`,
		`{"action":"change","mission":"../../server"}`,
		`{"action":"change"}`,
		`{"action":"explode"}`,
		`{}`,
	} {
		if rec := callAs(t, admin, AgentMissionHandler, http.MethodPost, id, bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", bad, rec.Code)
		}
	}
	if len(f.calls) != before {
		t.Fatalf("refused mission requests reached the add-on: %v", f.calls[before:])
	}
	rec = callAs(t, admin, AgentMissionHandler, http.MethodPost, id, `{"action":"change","mission":"co10_escape.altis"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("mission change: status %d: %s", rec.Code, rec.Body)
	}
	if got := f.calls[len(f.calls)-1]; got != "mission change Co10_Escape.Altis" {
		t.Errorf("the add-on was asked %q", got)
	}
	if e := lastEvent(t, id); e.Kind != database.EventMissionControl || e.Detail != "changed the mission to Co10_Escape.Altis" {
		t.Errorf("mission change in the history: %+v", e)
	}
	callAs(t, admin, AgentMissionHandler, http.MethodPost, id, `{"action":"restart"}`)
	if e := lastEvent(t, id); e.Detail != "restarted the mission" {
		t.Errorf("mission restart in the history: %+v", e)
	}
}

func TestAgentCommandFailuresSayWhyAndLeaveNoTrace(t *testing.T) {
	id := newAutomationServer(t)
	f := useFakeCommander(t)
	admin := serverAdmin(id)
	callAs(t, admin, AgentLockHandler, http.MethodPost, id, ``)
	marker := lastEvent(t, id).ID

	cases := []struct {
		err    error
		status int
	}{
		{agent.ErrNotConnected, http.StatusConflict},
		{agent.ErrNoMission, http.StatusConflict},
		{agent.ErrNotOnServer, http.StatusConflict},
		{agent.ErrRefused, http.StatusConflict},
		{agent.ErrNoCommandPassword, http.StatusConflict},
		{agent.ErrTimeout, http.StatusGatewayTimeout},
		{errors.New("something else"), http.StatusBadGateway},
	}
	for _, c := range cases {
		f.err = c.err
		rec := callAs(t, admin, AgentKickHandler, http.MethodPost, id, `{"uid":"76561198000000001"}`)
		if rec.Code != c.status {
			t.Errorf("%v: status %d, want %d", c.err, rec.Code, c.status)
		}
		msg := decode[map[string]string](t, rec)["error"]
		if msg == "" || msg[len(msg)-1] != '.' || msg[0] < 'A' || msg[0] > 'Z' {
			t.Errorf("%v: message %q is not a sentence", c.err, msg)
		}
	}
	if e := lastEvent(t, id); e.ID != marker {
		t.Errorf("a failed command is in the history: %+v", e)
	}

	// What the hub itself refuses as wrong input is the caller's mistake.
	agentCommands = agent.Default
	if rec := callAs(t, admin, AgentKickHandler, http.MethodPost, id, `{"uid":"HC1"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("kick of a headless client's id: status %d", rec.Code)
	}
	if rec := callAs(t, admin, AgentSayHandler, http.MethodPost, id, `{"message":"   "}`); rec.Code != http.StatusBadRequest {
		t.Errorf("an empty message: status %d", rec.Code)
	}
	if rec := callAs(t, admin, AgentSayHandler, http.MethodPost, id, `{"message":"hello"}`); rec.Code != http.StatusConflict {
		t.Errorf("a message to a server that is not running: status %d", rec.Code)
	}
}

func TestConsoleRunIsRecordedBeforeItIsSent(t *testing.T) {
	id := newAutomationServer(t)
	f := useFakeCommander(t)
	admin := fullAdmin()
	callAs(t, admin, AgentLockHandler, http.MethodPost, id, "")
	marker := lastEvent(t, id).ID

	// What is not code, and a server that cannot take any, leave no entry.
	for _, bad := range []string{`{}`, `{"code":"  "}`, `nope`} {
		if rec := callAs(t, admin, AgentSQFHandler, http.MethodPost, id, bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", bad, rec.Code)
		}
	}
	f.cannot = agent.ErrNoMission
	if rec := callAs(t, admin, AgentSQFHandler, http.MethodPost, id, `{"code":"1+1"}`); rec.Code != http.StatusConflict {
		t.Errorf("between missions: status %d", rec.Code)
	}
	if e := lastEvent(t, id); e.ID != marker {
		t.Fatalf("a run that never started is in the history: %+v", e)
	}
	if n := len(f.calls); f.calls[n-1] != "lock" {
		t.Fatalf("refused code reached the add-on: %v", f.calls)
	}

	// A run: the answer, and the entry with who ran what.
	f.cannot = nil
	code := "\n  // count them\r\ncount allPlayers"
	body, _ := json.Marshal(map[string]string{"code": code})
	rec := callAs(t, admin, AgentSQFHandler, http.MethodPost, id, string(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if res := decode[agent.SQFResult](t, rec); res.Text != "42" {
		t.Errorf("result: %+v", res)
	}
	e := lastEvent(t, id)
	var data struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal([]byte(e.Data), &data)
	if e.Kind != database.EventSQFRun || e.Actor == "" || e.Detail != "// count them" || data.Code != "\n  // count them\ncount allPlayers" {
		t.Errorf("the run in the history: %+v", e)
	}

	// A run that fails, as one that took the server down would, is on
	// record all the same.
	f.err = agent.ErrTimeout
	rec = callAs(t, admin, AgentSQFHandler, http.MethodPost, id, `{"code":"while {true} do {}"}`)
	if rec.Code != http.StatusGatewayTimeout {
		t.Errorf("a run without an answer: status %d", rec.Code)
	}
	if e := lastEvent(t, id); e.Kind != database.EventSQFRun || e.Detail != "while {true} do {}" {
		t.Errorf("the failed run in the history: %+v", e)
	}
}

func TestConsoleIsForFullAdminsOnly(t *testing.T) {
	id := newAutomationServer(t)
	f := useFakeCommander(t)
	path := "/api/servers/" + itoa(int64(id)) + "/agent/sqf"
	const body = `{"code":"1+1"}`

	// An admin of this very server may kick and ban on it, but not run code.
	rec := apiCall(t, http.MethodPost, path, body, sessionCookie(t, "76561198000000001", false, []int{id}))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("a server's admin got status %d from the console (%s)", rec.Code, rec.Body)
	}
	if len(f.calls) != 0 {
		t.Fatalf("code from a server's admin reached the add-on: %v", f.calls)
	}
	if rec := apiCall(t, http.MethodPost, path, body, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session: status %d", rec.Code)
	}

	rec = apiCall(t, http.MethodPost, path, body, sessionCookie(t, "76561198000000002", true, nil))
	if rec.Code != http.StatusOK || len(f.calls) != 1 {
		t.Fatalf("a full admin: status %d (%s), calls %v", rec.Code, rec.Body, f.calls)
	}
}
