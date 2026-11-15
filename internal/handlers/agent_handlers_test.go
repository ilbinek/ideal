package handlers

import (
	"net/http"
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
