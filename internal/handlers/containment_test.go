package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"arma3modmanager/internal/auth"
	"arma3modmanager/internal/database"
)

// serverAdmin is a Steam user who administers only the given server.
func serverAdmin(serverID int) *auth.Principal {
	return &auth.Principal{ServerIDs: []int{serverID}}
}

func fullAdmin() *auth.Principal {
	return &auth.Principal{IsFullAdmin: true, CanManageMods: true, CanManageBranches: true}
}

// callAs calls a handler directly with the principal the route guard would attach.
func callAs(t *testing.T, p *auth.Principal, fn http.HandlerFunc, method string, id int, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/", strings.NewReader(body))
	req.SetPathValue("id", strconv.Itoa(id))
	req = req.WithContext(auth.WithPrincipal(req.Context(), p))
	rec := httptest.NewRecorder()
	fn(rec, req)
	return rec
}

// updateBody builds a PUT /api/servers/{id} body that changes nothing but the given fields.
func updateBody(t *testing.T, id int, change map[string]any) string {
	t.Helper()
	srv, err := database.GetServer(id)
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]any{
		"name":              srv.Name,
		"branchId":          srv.BranchID,
		"modsetId":          srv.ModsetID,
		"gamePort":          srv.GamePort,
		"steamPort":         srv.SteamPort,
		"profileName":       srv.ProfileName,
		"serverBinary":      srv.ServerBinary,
		"extraLaunchParams": srv.ExtraLaunchParams,
		"enabledCdlcs":      srv.EnabledCdlcs,
	}
	for k, v := range change {
		body[k] = v
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestUpdateServerRejectsUnsafeProfileName(t *testing.T) {
	id := newAutomationServer(t)
	for _, name := range []string{"../../bravo", `..\..\bravo`, "a/b", "..", "home", "BattlEye", strings.Repeat("x", 65)} {
		rec := callAs(t, serverAdmin(id), UpdateServerHandler, http.MethodPut, id,
			updateBody(t, id, map[string]any{"profileName": name}))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("profileName %q: status %d, want 400 (%s)", name, rec.Code, rec.Body)
		}
	}
	srv, err := database.GetServer(id)
	if err != nil {
		t.Fatal(err)
	}
	if srv.ProfileName != "Server" {
		t.Fatalf("a rejected profile name was stored: %q", srv.ProfileName)
	}
}

func TestUpdateServerAcceptsOrdinaryProfileName(t *testing.T) {
	id := newAutomationServer(t)
	rec := callAs(t, serverAdmin(id), UpdateServerHandler, http.MethodPut, id,
		updateBody(t, id, map[string]any{"profileName": "  [EU] Server #1 "}))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	srv, err := database.GetServer(id)
	if err != nil {
		t.Fatal(err)
	}
	if srv.ProfileName != "[EU] Server #1" {
		t.Fatalf("profile name stored as %q, want it trimmed", srv.ProfileName)
	}
}

func TestCreateServerRejectsUnsafeProfileName(t *testing.T) {
	id := newAutomationServer(t)
	srv, err := database.GetServer(id)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := database.GetServers()
	for _, name := range []string{"../../../x/addons", "a/b", "home"} {
		body, _ := json.Marshal(map[string]any{
			"name": "Second", "branchId": srv.BranchID, "gamePort": 42402, "steamPort": 42403, "profileName": name,
		})
		rec := callAs(t, fullAdmin(), CreateServerHandler, http.MethodPost, 0, string(body))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("profileName %q: status %d, want 400 (%s)", name, rec.Code, rec.Body)
		}
	}
	after, _ := database.GetServers()
	if len(after) != len(before) {
		t.Fatalf("a server was created despite the rejected profile name: %d -> %d", len(before), len(after))
	}
}

func TestProfileFileHandlersRefuseStoredUnsafeName(t *testing.T) {
	id := newAutomationServer(t)
	srv, err := database.GetServer(id)
	if err != nil {
		t.Fatal(err)
	}
	// A name stored before the check existed, written straight to the database.
	if err := database.UpdateServer(id, srv.Name, srv.BranchID, srv.ModsetID, srv.GamePort, srv.SteamPort,
		"../../bravo", srv.ServerBinary, srv.ExtraLaunchParams, srv.EnabledCdlcs); err != nil {
		t.Fatal(err)
	}
	if rec := callAs(t, serverAdmin(id), ListProfileFilesHandler, http.MethodGet, id, ""); rec.Code != http.StatusBadRequest {
		t.Errorf("list: status %d, want 400 (%s)", rec.Code, rec.Body)
	}
	get := httptest.NewRequest(http.MethodGet, "/", nil)
	get.SetPathValue("id", strconv.Itoa(id))
	get.SetPathValue("filename", "server.cfg")
	rec := httptest.NewRecorder()
	GetProfileFileHandler(rec, get)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("get: status %d, want 400 (%s)", rec.Code, rec.Body)
	}
	put := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"content":"x"}`))
	put.SetPathValue("id", strconv.Itoa(id))
	put.SetPathValue("filename", "server.cfg")
	rec = httptest.NewRecorder()
	PutProfileFileHandler(rec, put)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("put: status %d, want 400 (%s)", rec.Code, rec.Body)
	}
}
