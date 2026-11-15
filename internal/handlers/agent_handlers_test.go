package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"arma3modmanager/internal/database"
)

func TestServerAgentSwitch(t *testing.T) {
	id := newAutomationServer(t)

	view := decode[serverAgentView](t, callAs(t, serverAdmin(id), GetServerAgentHandler, http.MethodGet, id, ""))
	if !view.Enabled {
		t.Fatalf("a new server has the add-on off: %+v", view)
	}
	if view.Players == nil {
		t.Error("players must be a list, not null, for the page")
	}

	for _, bad := range []string{`{}`, `{"enabled":"yes"}`, `nope`} {
		if rec := callAs(t, serverAdmin(id), PutServerAgentHandler, http.MethodPut, id, bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", bad, rec.Code)
		}
	}
	if rec := callAs(t, serverAdmin(id), PutServerAgentHandler, http.MethodPut, id, `{"enabled":false}`); rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if on, _ := database.ServerAgentEnabled(id); on {
		t.Fatal("the switch was not stored")
	}
	view = decode[serverAgentView](t, callAs(t, serverAdmin(id), GetServerAgentHandler, http.MethodGet, id, ""))
	if view.Enabled {
		t.Fatalf("still on: %+v", view)
	}
	events, _ := database.ListServerEvents(id, 5, 0)
	if len(events) == 0 || events[0].Kind != database.EventAgentDisabled {
		t.Errorf("the change is not in the history: %+v", events)
	}

	if rec := callAs(t, fullAdmin(), GetServerAgentHandler, http.MethodGet, id+50, ""); rec.Code != http.StatusNotFound {
		t.Errorf("a server that does not exist: status %d", rec.Code)
	}
}

func TestFrozenThresholdIsPartOfTheMonitorSettings(t *testing.T) {
	newAutomationServer(t)
	view := decode[monitorView](t, callAs(t, fullAdmin(), GetMonitorSettingsHandler, http.MethodGet, 0, ""))
	if view.FrozenAfterSec != 300 || view.LowDiskWarnGB != 10 {
		t.Fatalf("defaults: %+v", view)
	}
	for _, bad := range []string{`{"frozenAfterSec":5}`, `{"frozenAfterSec":999999}`} {
		if rec := callAs(t, fullAdmin(), PutMonitorSettingsHandler, http.MethodPut, 0, bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", bad, rec.Code)
		}
	}
	rec := callAs(t, fullAdmin(), PutMonitorSettingsHandler, http.MethodPut, 0, `{"frozenAfterSec":120}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	// The other settings are left as they were.
	if view := decode[monitorView](t, rec); view.FrozenAfterSec != 120 || view.LowDiskWarnGB != 10 || view.DiskReserveGB != 2 {
		t.Errorf("after the save: %+v", view)
	}
	// And a save that does not mention it leaves it.
	callAs(t, fullAdmin(), PutMonitorSettingsHandler, http.MethodPut, 0, `{"lowDiskWarnGb":5}`)
	if s, _ := database.GetAgentSettings(); s.FrozenAfterSec != 120 {
		t.Errorf("frozen threshold after an unrelated save: %d", s.FrozenAfterSec)
	}
}

func TestPlayerLogPagesAndSearch(t *testing.T) {
	id := newAutomationServer(t)
	other := id + 1000 // no such server: its log is simply empty

	type page struct {
		Sessions []database.PlayerSession `json:"sessions"`
		More     bool                     `json:"more"`
		KeptDays int                      `json:"keptDays"`
	}
	names := []string{"Ann", "Bob", "Cat_50%", "Dan", "Eve"}
	for i, name := range names {
		uid := "7656119800000000" + itoa(int64(i+1))
		if err := database.OpenPlayerSession(id, uid, name, "op.Altis", int64(1000+i*100)); err != nil {
			t.Fatal(err)
		}
		if i < 4 {
			if err := database.ClosePlayerSession(id, uid, int64(1050+i*100), database.LeftByThemselves); err != nil {
				t.Fatal(err)
			}
		}
	}

	get := func(server int, query string) page {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/servers/"+itoa(int64(server))+"/player-log"+query, nil)
		req.SetPathValue("id", itoa(int64(server)))
		rec := callWith(t, serverAdmin(id), GetServerPlayerLogHandler, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", query, rec.Code, rec.Body)
		}
		return decode[page](t, rec)
	}

	first := get(id, "?limit=2")
	if len(first.Sessions) != 2 || !first.More || first.KeptDays != 90 ||
		first.Sessions[0].Name != "Eve" || first.Sessions[0].LeftAt != 0 || first.Sessions[1].Name != "Dan" {
		t.Fatalf("the newest page: %+v", first)
	}
	rest := get(id, "?limit=10&before="+itoa(first.Sessions[1].ID))
	if len(rest.Sessions) != 3 || rest.More || rest.Sessions[2].Name != "Ann" {
		t.Fatalf("the page after: %+v", rest)
	}
	if got := rest.Sessions[2]; got.LeftAt-got.JoinedAt != 50 || got.Reason != database.LeftByThemselves || got.Mission != "op.Altis" {
		t.Errorf("a stay in the log: %+v", got)
	}

	// A part of a name, the start of a Steam id; % and _ mean themselves.
	for query, want := range map[string]string{
		"?q=an":                "DanAnn",
		"?q=76561198000000002": "Bob",
		"?q=50%25":             "Cat_50%",
		"?q=_":                 "Cat_50%",
		"?q=%25%25":            "",
	} {
		got := ""
		for _, s := range get(id, query).Sessions {
			got += s.Name
		}
		if got != want {
			t.Errorf("%s found %q, want %q", query, got, want)
		}
	}
	if got := get(other, ""); len(got.Sessions) != 0 || got.Sessions == nil {
		t.Errorf("another server's log: %+v", got)
	}
}

func TestPlayerLogDaysIsPartOfTheMonitorSettings(t *testing.T) {
	newAutomationServer(t)
	for _, bad := range []string{`{"playerLogDays":0}`, `{"playerLogDays":100000}`} {
		if rec := callAs(t, fullAdmin(), PutMonitorSettingsHandler, http.MethodPut, 0, bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", bad, rec.Code)
		}
	}
	rec := callAs(t, fullAdmin(), PutMonitorSettingsHandler, http.MethodPut, 0, `{"playerLogDays":30}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if view := decode[monitorView](t, rec); view.PlayerLogDays != 30 || view.FrozenAfterSec != 300 {
		t.Errorf("after the save: %+v", view)
	}
}
