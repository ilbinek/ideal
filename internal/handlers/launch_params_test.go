package handlers

import (
	"net/http"
	"testing"

	"arma3modmanager/internal/database"
)

func storedLaunchParams(t *testing.T, id int) string {
	t.Helper()
	srv, err := database.GetServer(id)
	if err != nil {
		t.Fatal(err)
	}
	return srv.ExtraLaunchParams
}

func TestServerAdminLaunchParamsAreRestricted(t *testing.T) {
	id := newAutomationServer(t)
	for _, params := range []string{
		"-mod=/srv/anything",
		"-serverMod=/srv/anything",
		"-bepath=../bravo/profiles/BattlEye",
		"-profiles=/tmp/x",
		"-config=../bravo/server.cfg",
		"-par=/tmp/params.txt",
		"-malloc=evil",
		"-autoInit -mod=/srv/anything",
	} {
		rec := callAs(t, serverAdmin(id), UpdateServerHandler, http.MethodPut, id,
			updateBody(t, id, map[string]any{"extraLaunchParams": params}))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%q: status %d, want 403 (%s)", params, rec.Code, rec.Body)
		}
	}
	if got := storedLaunchParams(t, id); got != "" {
		t.Fatalf("refused launch parameters were stored: %q", got)
	}

	rec := callAs(t, serverAdmin(id), UpdateServerHandler, http.MethodPut, id,
		updateBody(t, id, map[string]any{"extraLaunchParams": "-limitFPS=60 -autoInit"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("allowed parameters: status %d: %s", rec.Code, rec.Body)
	}
	if got := storedLaunchParams(t, id); got != "-limitFPS=60 -autoInit" {
		t.Fatalf("stored %q", got)
	}
}

func TestFullAdminLaunchParamsAreFreeExceptBEPath(t *testing.T) {
	id := newAutomationServer(t)
	rec := callAs(t, fullAdmin(), UpdateServerHandler, http.MethodPut, id,
		updateBody(t, id, map[string]any{"extraLaunchParams": "-mod=/srv/mods/@x -bepath=custombe"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	for _, params := range []string{"-bepath=../bravo/profiles/BattlEye", "-bepath=.."} {
		rec := callAs(t, fullAdmin(), UpdateServerHandler, http.MethodPut, id,
			updateBody(t, id, map[string]any{"extraLaunchParams": params}))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%q: status %d, want 400 (%s)", params, rec.Code, rec.Body)
		}
	}
	if got := storedLaunchParams(t, id); got != "-mod=/srv/mods/@x -bepath=custombe" {
		t.Fatalf("stored %q", got)
	}
}

// What a full admin set stays in place when a per-server admin saves other
// settings, but the per-server admin cannot edit it into something else.
func TestServerAdminKeepsFullAdminLaunchParams(t *testing.T) {
	id := newAutomationServer(t)
	const set = "-mod=/srv/mods/@x -limitFPS=50"
	if rec := callAs(t, fullAdmin(), UpdateServerHandler, http.MethodPut, id,
		updateBody(t, id, map[string]any{"extraLaunchParams": set})); rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}

	rec := callAs(t, serverAdmin(id), UpdateServerHandler, http.MethodPut, id,
		updateBody(t, id, map[string]any{"gamePort": 42312, "steamPort": 42313}))
	if rec.Code != http.StatusOK {
		t.Fatalf("unchanged parameters: status %d: %s", rec.Code, rec.Body)
	}
	rec = callAs(t, serverAdmin(id), UpdateServerHandler, http.MethodPut, id,
		updateBody(t, id, map[string]any{"extraLaunchParams": "-mod=/srv/mods/@y -limitFPS=50"}))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("edited parameters: status %d, want 403 (%s)", rec.Code, rec.Body)
	}
	if got := storedLaunchParams(t, id); got != set {
		t.Fatalf("stored %q, want %q", got, set)
	}
}
