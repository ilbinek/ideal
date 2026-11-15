package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"arma3modmanager/internal/auth"
	"arma3modmanager/internal/config"
	"arma3modmanager/internal/database"
)

func init() {
	// Real hashes take a few hundred milliseconds each by design.
	auth.HashIterations = 1000
}

// newSite gives a test a fresh install behind the real API router.
func newSite(t *testing.T) http.Handler {
	t.Helper()
	t.Setenv("IDEAL_DATA_DIR", t.TempDir())
	if err := config.Load(); err != nil {
		t.Fatal(err)
	}
	if err := database.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	auth.Logins = auth.NewLoginLimiter()
	return APIHandler()
}

type call struct {
	method, path, body string
	cookie             *http.Cookie
	headers            map[string]string
}

func do(api http.Handler, c call) *httptest.ResponseRecorder {
	req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	api.ServeHTTP(rec, req)
	return rec
}

func cookieFrom(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName && c.Value != "" {
			return c
		}
	}
	return nil
}

func sessionInfo(t *testing.T, api http.Handler, cookie *http.Cookie) map[string]any {
	t.Helper()
	rec := do(api, call{method: "GET", path: "/api/session", cookie: cookie})
	var info map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	return info
}

func TestFirstRunSetupThenSignIn(t *testing.T) {
	api := newSite(t)

	if info := sessionInfo(t, api, nil); info["setupRequired"] != true || info["authenticated"] != false {
		t.Fatalf("a new install should ask for setup: %v", info)
	}
	// Nothing signs in while no password exists: not the old default, not an empty one.
	for _, guess := range []string{`{"password":"changeme"}`, `{"password":""}`} {
		if rec := do(api, call{method: "POST", path: "/api/login", body: guess}); rec.Code != http.StatusConflict || cookieFrom(rec) != nil {
			t.Fatalf("login with %s before setup: %d", guess, rec.Code)
		}
	}

	if rec := do(api, call{method: "POST", path: "/api/setup", body: `{"password":"short"}`}); rec.Code != http.StatusBadRequest {
		t.Fatalf("a too short password: want 400, got %d %s", rec.Code, rec.Body)
	}
	rec := do(api, call{method: "POST", path: "/api/setup", body: `{"password":"my first password"}`})
	if rec.Code != http.StatusOK {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body)
	}
	cookie := cookieFrom(rec)
	if cookie == nil {
		t.Fatal("setup should sign the person in")
	}
	if info := sessionInfo(t, api, cookie); info["authenticated"] != true || info["setupRequired"] != false {
		t.Fatalf("after setup: %v", info)
	}

	// Setup is closed for good once a password exists.
	if rec := do(api, call{method: "POST", path: "/api/setup", body: `{"password":"someone else's"}`}); rec.Code != http.StatusConflict {
		t.Fatalf("a second setup: want 409, got %d", rec.Code)
	}

	if rec := do(api, call{method: "POST", path: "/api/login", body: `{"password":"someone else's"}`}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: want 401, got %d", rec.Code)
	}
	if rec := do(api, call{method: "POST", path: "/api/login", body: `{"password":"my first password"}`}); rec.Code != http.StatusOK || cookieFrom(rec) == nil {
		t.Fatalf("right password: %d %s", rec.Code, rec.Body)
	}
}

func TestWrongPasswordsAreSlowedDown(t *testing.T) {
	api := newSite(t)
	if err := auth.SetInitialPassword("the right password"); err != nil {
		t.Fatal(err)
	}
	wrong := call{method: "POST", path: "/api/login", body: `{"password":"guess"}`}
	for i := 0; i < 5; i++ {
		if rec := do(api, wrong); rec.Code != http.StatusUnauthorized {
			t.Fatalf("guess %d: want 401, got %d", i+1, rec.Code)
		}
	}
	rec := do(api, wrong)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("the sixth guess should have to wait: %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	// While waiting, even the right password is not looked at.
	if rec := do(api, call{method: "POST", path: "/api/login", body: `{"password":"the right password"}`}); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("want 429 during the wait, got %d", rec.Code)
	}
}

func TestOversizedSignInBodyIsRefused(t *testing.T) {
	api := newSite(t)
	huge := `{"password":"` + strings.Repeat("x", maxSmallBody) + `"}`
	for _, path := range []string{"/api/login", "/api/setup"} {
		if rec := do(api, call{method: "POST", path: path, body: huge}); rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("%s with a huge body: want 413, got %d", path, rec.Code)
		}
	}
	if auth.PasswordIsSet() {
		t.Fatal("a refused setup must not set a password")
	}
}

func TestChangingThePasswordThroughTheAPI(t *testing.T) {
	api := newSite(t)
	mine := cookieFrom(do(api, call{method: "POST", path: "/api/setup", body: `{"password":"old password"}`}))
	other := cookieFrom(do(api, call{method: "POST", path: "/api/login", body: `{"password":"old password"}`}))
	if mine == nil || other == nil {
		t.Fatal("could not sign in twice")
	}

	change := func(body string, cookie *http.Cookie) int {
		return do(api, call{method: "POST", path: "/api/account/password", body: body, cookie: cookie}).Code
	}
	if code := change(`{"current":"old password","new":"new password"}`, nil); code != http.StatusUnauthorized {
		t.Fatalf("without a session: want 401, got %d", code)
	}
	if code := change(`{"current":"not it","new":"new password"}`, mine); code != http.StatusForbidden {
		t.Fatalf("wrong current password: want 403, got %d", code)
	}
	if code := change(`{"current":"old password","new":"short"}`, mine); code != http.StatusBadRequest {
		t.Fatalf("new password too short: want 400, got %d", code)
	}
	if code := change(`{"current":"old password","new":"new password"}`, mine); code != http.StatusOK {
		t.Fatalf("change: want 200, got %d", code)
	}

	if info := sessionInfo(t, api, mine); info["authenticated"] != true {
		t.Fatal("the browser that changed the password should stay signed in")
	}
	if info := sessionInfo(t, api, other); info["authenticated"] != false {
		t.Fatal("other browsers signed in with the old password should be signed out")
	}
	if rec := do(api, call{method: "POST", path: "/api/login", body: `{"password":"old password"}`}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("the old password should stop working, got %d", rec.Code)
	}
}

func TestRequestsMadeByAnotherSiteAreRefused(t *testing.T) {
	api := newSite(t)
	body := `{"password":"a new password"}`
	post := func(headers map[string]string) int {
		return do(api, call{method: "POST", path: "/api/setup", body: body, headers: headers}).Code
	}
	// httptest requests are addressed to example.com.
	refused := []map[string]string{
		{"Sec-Fetch-Site": "cross-site"},
		{"Sec-Fetch-Site": "same-site"}, // a sibling sub-domain or another port
		{"Sec-Fetch-Site": "cross-site", "Origin": "http://example.com"}, // the browser's own statement decides
		{"Origin": "null"},
	}
	for _, h := range refused {
		if code := post(h); code != http.StatusForbidden {
			t.Errorf("%v: want 403, got %d", h, code)
		}
	}
	if auth.PasswordIsSet() {
		t.Fatal("a refused request must not have set the password")
	}

	// With the site's addresses declared, an origin that is none of them is another site.
	if err := database.SaveSiteURLs([]string{"https://ideal.example.org"}); err != nil {
		t.Fatal(err)
	}
	if code := post(map[string]string{"Origin": "http://evil.example.net"}); code != http.StatusForbidden {
		t.Errorf("a foreign origin with addresses declared: want 403, got %d", code)
	}
	if code := post(map[string]string{"Origin": "http://ideal.example.org"}); code != http.StatusForbidden {
		t.Errorf("the declared host over another scheme is not the declared address: want 403, got %d", code)
	}
	if auth.PasswordIsSet() {
		t.Fatal("a refused request must not have set the password")
	}

	// Reading is never refused on these grounds.
	if rec := do(api, call{method: "GET", path: "/api/session", headers: map[string]string{"Sec-Fetch-Site": "cross-site"}}); rec.Code != http.StatusOK {
		t.Errorf("a cross-site read of the session: want 200, got %d", rec.Code)
	}
}

func TestRequestsFromTheSiteItselfAreAccepted(t *testing.T) {
	accepted := []map[string]string{
		nil, // not a browser: curl, a script
		{"Sec-Fetch-Site": "same-origin"},
		{"Sec-Fetch-Site": "none"},
		{"Origin": "http://example.com"},                                            // matches the Host
		{"Origin": "https://ideal.example.org", "X-Forwarded-Host": "ideal.example.org"}, // behind a proxy that passes the host on
		{"Origin": "https://ideal.example.org"},                                     // behind a proxy that does not, with no addresses declared
	}
	for _, h := range accepted {
		api := newSite(t)
		rec := do(api, call{method: "POST", path: "/api/setup", body: `{"password":"a new password"}`, headers: h})
		if rec.Code != http.StatusOK {
			t.Errorf("%v: want 200, got %d %s", h, rec.Code, rec.Body)
		}
		_ = database.Close()
	}

	// Declared addresses are accepted as origins even when Host is rewritten.
	api := newSite(t)
	if err := database.SaveSiteURLs([]string{"https://ideal.example.org"}); err != nil {
		t.Fatal(err)
	}
	rec := do(api, call{method: "POST", path: "/api/setup", body: `{"password":"a new password"}`,
		headers: map[string]string{"Origin": "https://IDEAL.example.org"}})
	if rec.Code != http.StatusOK {
		t.Errorf("a declared address as origin: want 200, got %d %s", rec.Code, rec.Body)
	}
}
