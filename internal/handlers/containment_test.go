package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"arma3modmanager/internal/auth"
	"arma3modmanager/internal/database"
	"arma3modmanager/internal/utils"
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

// callWith calls a handler with a prepared request and the principal the route
// guard would attach.
func callWith(t *testing.T, p *auth.Principal, fn http.HandlerFunc, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	req = req.WithContext(auth.WithPrincipal(req.Context(), p))
	rec := httptest.NewRecorder()
	fn(rec, req)
	return rec
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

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

// --- profile names ---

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

// --- custom mod paths ---

// modLayout adds addons/ to the test data root, as IDEAL does at start-up, and
// creates two genuine mod folders outside it.
func modLayout(t *testing.T) (dataRoot, modA, modB string) {
	t.Helper()
	dataRoot = utils.DataRoot()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	modA = filepath.Join(base, "@ModA")
	modB = filepath.Join(base, "@ModB")
	for _, d := range []string{filepath.Join(dataRoot, "addons"), filepath.Join(modA, "addons"), filepath.Join(modB, "addons")} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	return dataRoot, modA, modB
}

func modsBody(t *testing.T, entries ...map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// storedCustomPaths maps each stored custom path to whether it is enabled.
func storedCustomPaths(t *testing.T, id int) map[string]bool {
	t.Helper()
	mods, err := database.GetServerMods(id)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, m := range mods {
		if m.CustomPath != "" {
			out[m.CustomPath] = m.Enabled
		}
	}
	return out
}

func TestServerAdminCannotAddOrChangeCustomModPath(t *testing.T) {
	id := newAutomationServer(t)
	dataRoot, modA, modB := modLayout(t)
	sep := string(filepath.Separator)
	if err := database.ReplaceServerMods(id, []database.ServerMod{{CustomPath: modA, Label: "a", Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	keep := map[string]any{"customPath": modA, "label": "a", "enabled": true}

	forbidden := map[string]string{
		"a new genuine mod":           modB,
		"the data root via addons/..": dataRoot + sep + "addons" + sep + "..",
		"the data root":               dataRoot,
		"the stored path re-spelled":  modA + sep,
		"the stored path with /..":    modA + sep + "addons" + sep + "..",
	}
	for what, path := range forbidden {
		rec := callAs(t, serverAdmin(id), PutServerModsHandler, http.MethodPut, id,
			modsBody(t, keep, map[string]any{"customPath": path, "label": "x", "enabled": true}))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403 (%s)", what, rec.Code, rec.Body)
		}
	}
	// A disabled entry is no way in either.
	rec := callAs(t, serverAdmin(id), PutServerModsHandler, http.MethodPut, id,
		modsBody(t, keep, map[string]any{"customPath": dataRoot, "label": "x", "enabled": false}))
	if rec.Code != http.StatusForbidden {
		t.Errorf("disabled entry: status %d, want 403 (%s)", rec.Code, rec.Body)
	}
	if got := storedCustomPaths(t, id); len(got) != 1 || !got[modA] {
		t.Fatalf("stored custom paths changed: %v", got)
	}
}

func TestServerAdminCanToggleAndRemoveExistingCustomMod(t *testing.T) {
	id := newAutomationServer(t)
	_, modA, modB := modLayout(t)
	if err := database.ReplaceServerMods(id, []database.ServerMod{
		{CustomPath: modA, Label: "a", Enabled: true},
		{CustomPath: modB, Label: "b", Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}

	rec := callAs(t, serverAdmin(id), PutServerModsHandler, http.MethodPut, id, modsBody(t,
		map[string]any{"customPath": modB, "label": "b", "enabled": true},
		map[string]any{"customPath": modA, "label": "a", "enabled": false}))
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle and reorder: status %d: %s", rec.Code, rec.Body)
	}
	got := storedCustomPaths(t, id)
	if len(got) != 2 || got[modA] || !got[modB] {
		t.Fatalf("after toggle: %v", got)
	}

	rec = callAs(t, serverAdmin(id), PutServerModsHandler, http.MethodPut, id, modsBody(t,
		map[string]any{"customPath": modB, "label": "b", "enabled": true}))
	if rec.Code != http.StatusOK {
		t.Fatalf("remove: status %d: %s", rec.Code, rec.Body)
	}
	if got := storedCustomPaths(t, id); len(got) != 1 || !got[modB] {
		t.Fatalf("after remove: %v", got)
	}
}

// A path stored by an older version that no longer passes must not stop a
// per-server admin from saving the rest of the list.
func TestBlockedStoredPathDoesNotBlockSaving(t *testing.T) {
	id := newAutomationServer(t)
	dataRoot, modA, _ := modLayout(t)
	sep := string(filepath.Separator)
	legacy := dataRoot + sep + "addons" + sep + ".."
	if err := database.ReplaceServerMods(id, []database.ServerMod{
		{CustomPath: legacy, Label: "legacy", Enabled: true},
		{CustomPath: modA, Label: "a", Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	rec := callAs(t, serverAdmin(id), PutServerModsHandler, http.MethodPut, id, modsBody(t,
		map[string]any{"customPath": legacy, "label": "legacy", "enabled": true},
		map[string]any{"customPath": modA, "label": "a", "enabled": false}))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}

	// The list says why the legacy entry is not used.
	rec = callAs(t, serverAdmin(id), GetServerModsHandler, http.MethodGet, id, "")
	var mods []database.ServerMod
	if err := json.Unmarshal(rec.Body.Bytes(), &mods); err != nil {
		t.Fatal(err)
	}
	if len(mods) != 2 {
		t.Fatalf("got %d mods, want 2", len(mods))
	}
	for _, m := range mods {
		if m.CustomPath == legacy && m.PathError == "" {
			t.Error("the blocked path carries no pathError")
		}
		if m.CustomPath == modA && m.PathError != "" {
			t.Errorf("a genuine mod is reported as blocked: %s", m.PathError)
		}
	}
}

func TestFullAdminCustomModPathIsValidated(t *testing.T) {
	id := newAutomationServer(t)
	dataRoot, modA, _ := modLayout(t)
	sep := string(filepath.Separator)

	bad := map[string]string{
		"the data root":               dataRoot,
		"the data root via addons/..": dataRoot + sep + "addons" + sep + "..",
		"this server's own folder":    filepath.Join(dataRoot, "servers", "main"),
		"a relative path":             "@ModA",
		"a folder that is not a mod":  filepath.Dir(modA),
	}
	for what, path := range bad {
		rec := callAs(t, fullAdmin(), PutServerModsHandler, http.MethodPut, id,
			modsBody(t, map[string]any{"customPath": path, "label": "x", "enabled": true}))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400 (%s)", what, rec.Code, rec.Body)
		}
	}
	if got := storedCustomPaths(t, id); len(got) != 0 {
		t.Fatalf("a rejected path was stored: %v", got)
	}

	rec := callAs(t, fullAdmin(), PutServerModsHandler, http.MethodPut, id,
		modsBody(t, map[string]any{"customPath": modA + sep, "label": "a", "enabled": true}))
	if rec.Code != http.StatusOK {
		t.Fatalf("genuine mod: status %d: %s", rec.Code, rec.Body)
	}
	if got := storedCustomPaths(t, id); len(got) != 1 || !got[modA] {
		t.Fatalf("stored %v, want the cleaned path %q", got, modA)
	}
}

func TestModEntryCannotBeBothWorkshopAndCustom(t *testing.T) {
	id := newAutomationServer(t)
	_, modA, _ := modLayout(t)
	for _, p := range []*auth.Principal{serverAdmin(id), fullAdmin()} {
		rec := callAs(t, p, PutServerModsHandler, http.MethodPut, id,
			modsBody(t, map[string]any{"modId": 1, "customPath": modA, "label": "x", "enabled": true}))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("full admin %v: status %d, want 400 (%s)", p.IsFullAdmin, rec.Code, rec.Body)
		}
	}
}

// sessionCookie signs a Steam user in and returns the cookie, so a request can
// go through the real router and its guards.
func sessionCookie(t *testing.T, steamID string, isFullAdmin bool, serverIDs []int) *http.Cookie {
	t.Helper()
	user, err := database.CreateSteamUser(steamID, "tester", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateUserPermissions(user.ID, isFullAdmin, false, false, serverIDs); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if err := auth.CreateUserSession(rec, httptest.NewRequest(http.MethodGet, "/", nil), user.ID); err != nil {
		t.Fatal(err)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			return c
		}
	}
	t.Fatal("no session cookie was set")
	return nil
}

func TestDiscoverLocalModsIsFullAdminOnly(t *testing.T) {
	id := newAutomationServer(t)
	_, modA, _ := modLayout(t)
	api := APIHandler()
	body := func() *strings.Reader {
		raw, _ := json.Marshal(map[string]string{"path": filepath.Dir(modA)})
		return strings.NewReader(string(raw))
	}

	req := httptest.NewRequest(http.MethodPost, "/api/localmods/discover", body())
	req.AddCookie(sessionCookie(t, "76561198000000001", false, []int{id}))
	rec := httptest.NewRecorder()
	api.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("per-server admin: status %d, want 403 (%s)", rec.Code, rec.Body)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/localmods/discover", body())
	req.AddCookie(sessionCookie(t, "76561198000000002", true, nil))
	rec = httptest.NewRecorder()
	api.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "@ModA") {
		t.Errorf("full admin: status %d, body %s", rec.Code, rec.Body)
	}
}
