package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"arma3modmanager/internal/database"
)

func apiCall(t *testing.T, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	APIHandler().ServeHTTP(rec, req)
	return rec
}

func steamLoginEnabledInSession(t *testing.T) bool {
	t.Helper()
	rec := apiCall(t, http.MethodGet, "/api/session", "", nil)
	var resp struct {
		Authenticated     bool  `json:"authenticated"`
		SteamLoginEnabled *bool `json:"steamLoginEnabled"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.SteamLoginEnabled == nil {
		t.Fatalf("session response has no steamLoginEnabled: %s", rec.Body)
	}
	return *resp.SteamLoginEnabled
}

func TestSiteSettingsAreFullAdminOnly(t *testing.T) {
	id := newAutomationServer(t)
	serverAdminCookie := sessionCookie(t, "76561198000000001", false, []int{id})
	fullAdminCookie := sessionCookie(t, "76561198000000002", true, nil)

	if steamLoginEnabledInSession(t) {
		t.Fatal("Steam sign-in reported as available before a site address is set")
	}

	body := `{"siteUrls":["https://Ideal.Example.com/","http://192.168.1.10:8080"]}`
	for name, cookie := range map[string]*http.Cookie{"signed out": nil, "per-server admin": serverAdminCookie} {
		rec := apiCall(t, http.MethodPut, "/api/settings/site", body, cookie)
		if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
			t.Errorf("%s PUT: status %d, want 401 or 403", name, rec.Code)
		}
		rec = apiCall(t, http.MethodGet, "/api/settings/site", "", cookie)
		if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
			t.Errorf("%s GET: status %d, want 401 or 403", name, rec.Code)
		}
	}
	if urls, _ := database.GetSiteURLs(); len(urls) != 0 {
		t.Fatalf("site addresses were changed without full admin rights: %v", urls)
	}

	rec := apiCall(t, http.MethodPut, "/api/settings/site", body, fullAdminCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("full admin PUT: status %d: %s", rec.Code, rec.Body)
	}
	urls, err := database.GetSiteURLs()
	if err != nil || len(urls) != 2 || urls[0] != "https://ideal.example.com" || urls[1] != "http://192.168.1.10:8080" {
		t.Fatalf("stored %v, %v", urls, err)
	}
	if !steamLoginEnabledInSession(t) {
		t.Fatal("Steam sign-in not reported as available after a site address was set")
	}

	for _, bad := range []string{
		`{"siteUrls":["ideal.example.com"]}`,
		`{"siteUrls":["https://ideal.example.com/app"]}`,
		`{"siteUrls":["https://a.example","https://b.example","https://c.example","https://d.example","https://e.example","https://f.example"]}`,
		`not json`,
	} {
		if rec := apiCall(t, http.MethodPut, "/api/settings/site", bad, fullAdminCookie); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", bad, rec.Code)
		}
	}
	if urls, _ := database.GetSiteURLs(); len(urls) != 2 {
		t.Fatalf("a rejected request changed the stored addresses: %v", urls)
	}
}

// The main settings form posts every field it knows. It does not know the site
// addresses, and saving it must leave them alone.
func TestMainSettingsFormDoesNotClearSiteAddresses(t *testing.T) {
	newAutomationServer(t)
	if err := database.SaveSiteURLs([]string{"https://ideal.example.com"}); err != nil {
		t.Fatal(err)
	}
	cookie := sessionCookie(t, "76561198000000002", true, nil)
	rec := apiCall(t, http.MethodPost, "/api/settings", `{"username":"","downloader":"gosteam"}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if urls, _ := database.GetSiteURLs(); len(urls) != 1 {
		t.Fatalf("site addresses after saving the main form: %v", urls)
	}
}
