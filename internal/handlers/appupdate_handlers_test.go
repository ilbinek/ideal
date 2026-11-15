package handlers

import (
	"encoding/json"
	"net/http"
	"testing"

	"arma3modmanager/internal/appupdate"
	"arma3modmanager/internal/database"
	"arma3modmanager/internal/version"
)

func TestAppUpdateIsFullAdminOnly(t *testing.T) {
	id := newAutomationServer(t)
	serverAdminCookie := sessionCookie(t, "76561198000000001", false, []int{id})
	fullAdminCookie := sessionCookie(t, "76561198000000002", true, nil)

	routes := []struct{ method, path, body string }{
		{http.MethodGet, "/api/app-update", ""},
		{http.MethodPost, "/api/app-update/check", ""},
		{http.MethodPut, "/api/settings/app-update", `{"checkEnabled":false}`},
	}
	for name, cookie := range map[string]*http.Cookie{"signed out": nil, "per-server admin": serverAdminCookie} {
		for _, r := range routes {
			rec := apiCall(t, r.method, r.path, r.body, cookie)
			if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
				t.Errorf("%s %s %s: status %d, want 401 or 403", name, r.method, r.path, rec.Code)
			}
		}
	}
	if enabled, err := database.GetAppUpdateCheckEnabled(); err != nil || !enabled {
		t.Fatalf("setting changed without full admin rights: %v, %v", enabled, err)
	}

	// Test binaries are not release builds, so none of this contacts GitHub.
	var st appupdate.Status
	rec := apiCall(t, http.MethodGet, "/api/app-update", "", fullAdminCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("full admin GET: status %d: %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.CurrentVersion != version.Version || st.IsRelease || !st.CheckEnabled || st.UpdateAvailable {
		t.Fatalf("status: %+v", st)
	}

	rec = apiCall(t, http.MethodPost, "/api/app-update/check", "", fullAdminCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("full admin check: status %d: %s", rec.Code, rec.Body)
	}

	rec = apiCall(t, http.MethodPut, "/api/settings/app-update", `{"checkEnabled":false}`, fullAdminCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("full admin PUT: status %d: %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if enabled, err := database.GetAppUpdateCheckEnabled(); err != nil || enabled || st.CheckEnabled {
		t.Fatalf("after switching off: stored %v, %v; answered %+v", enabled, err, st)
	}

	for _, bad := range []string{`{}`, `not json`, `{"checkEnabled":"yes"}`, `{"checkEnabled":null}`} {
		if rec := apiCall(t, http.MethodPut, "/api/settings/app-update", bad, fullAdminCookie); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", bad, rec.Code)
		}
	}
	if enabled, _ := database.GetAppUpdateCheckEnabled(); enabled {
		t.Fatal("a rejected request changed the stored setting")
	}

	rec = apiCall(t, http.MethodPut, "/api/settings/app-update", `{"checkEnabled":true}`, fullAdminCookie)
	if enabled, _ := database.GetAppUpdateCheckEnabled(); rec.Code != http.StatusOK || !enabled {
		t.Fatalf("switching back on: status %d, stored %v", rec.Code, enabled)
	}
}

// The main settings form posts every field it knows. It does not know this
// setting, and saving it must leave the setting alone.
func TestMainSettingsFormDoesNotResetAppUpdateSetting(t *testing.T) {
	newAutomationServer(t)
	if err := database.SaveAppUpdateCheckEnabled(false); err != nil {
		t.Fatal(err)
	}
	cookie := sessionCookie(t, "76561198000000002", true, nil)
	rec := apiCall(t, http.MethodPost, "/api/settings", `{"username":"","downloader":"gosteam"}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if enabled, _ := database.GetAppUpdateCheckEnabled(); enabled {
		t.Fatal("saving the main form switched the release check back on")
	}
}

// Visitors who are not signed in must not learn which version is running.
func TestSessionVersionOnlyWhenSignedIn(t *testing.T) {
	id := newAutomationServer(t)
	cookie := sessionCookie(t, "76561198000000001", false, []int{id})

	sessionVersion := func(c *http.Cookie) (string, bool) {
		t.Helper()
		rec := apiCall(t, http.MethodGet, "/api/session", "", c)
		var resp map[string]interface{}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		v, ok := resp["version"].(string)
		return v, ok
	}

	if v, ok := sessionVersion(nil); ok {
		t.Fatalf("signed-out session response has a version: %q", v)
	}
	if v, ok := sessionVersion(cookie); !ok || v == "" {
		t.Fatalf("signed-in session response has no version: %q, %v", v, ok)
	}
}
