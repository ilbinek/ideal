package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"arma3modmanager/internal/database"
)

const (
	testSite    = "https://ideal.example.com"
	testSteamID = "76561198000000001"
)

// steamStub stands in for Steam's verification endpoint. By default it answers
// "valid" to anything, as Steam does for any answer it issued to any site: every
// rejection in these tests therefore has to come from this server's own checks.
type steamStub struct {
	reply  atomic.Value // string
	status atomic.Int32
	calls  atomic.Int32
	last   atomic.Value // url.Values
}

func newSteamStub(t *testing.T) *steamStub {
	t.Helper()
	s := &steamStub{}
	s.reply.Store("ns:" + openIDNamespace + "\nis_valid:true\n")
	s.status.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.calls.Add(1)
		_ = r.ParseForm()
		s.last.Store(r.PostForm)
		w.WriteHeader(int(s.status.Load()))
		_, _ = w.Write([]byte(s.reply.Load().(string)))
	}))
	t.Cleanup(srv.Close)
	old := steamCheckURL
	steamCheckURL = srv.URL
	t.Cleanup(func() { steamCheckURL = old })
	return s
}

// newAuthDB opens an empty database with one invited Steam user and, when
// sites are given, those site addresses configured.
func newAuthDB(t *testing.T, sites ...string) {
	t.Helper()
	t.Setenv("IDEAL_DATA_DIR", t.TempDir())
	if err := database.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if _, err := database.CreateSteamUser(testSteamID, "tester", ""); err != nil {
		t.Fatal(err)
	}
	if len(sites) > 0 {
		if err := database.SaveSiteURLs(sites); err != nil {
			t.Fatal(err)
		}
	}
}

// startLogin runs the start handler as a browser on the given address would and
// returns the state cookie and the return address sent to Steam.
func startLogin(t *testing.T, site string) (*http.Cookie, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, site+"/api/auth/steam", nil)
	if strings.HasPrefix(site, "https://") {
		req.Header.Set("X-Forwarded-Proto", "https")
	}
	rec := httptest.NewRecorder()
	SteamOpenIDStartHandler(rec, req)
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusFound || !strings.HasPrefix(loc, steamOPEndpoint+"?") {
		t.Fatalf("start: status %d, Location %q", rec.Code, loc)
	}
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatal(err)
	}
	if realm := u.Query().Get("openid.realm"); realm != site+"/" {
		t.Fatalf("realm = %q, want %q", realm, site+"/")
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == NonceCookieName {
			return c, u.Query().Get("openid.return_to")
		}
	}
	t.Fatal("start set no state cookie")
	return nil, ""
}

// steamAnswer builds the query Steam appends to the return address after a
// successful sign-in.
func steamAnswer(returnTo, steamID string) url.Values {
	id := "https://steamcommunity.com/openid/id/" + steamID
	return url.Values{
		"openid.ns":             {openIDNamespace},
		"openid.mode":           {"id_res"},
		"openid.op_endpoint":    {steamOPEndpoint},
		"openid.claimed_id":     {id},
		"openid.identity":       {id},
		"openid.return_to":      {returnTo},
		"openid.response_nonce": {"2025-01-01T00:00:00Zabc"},
		"openid.assoc_handle":   {"1234567890"},
		"openid.signed":         {"signed,op_endpoint,claimed_id,identity,return_to,response_nonce,assoc_handle"},
		"openid.sig":            {"c2lnbmF0dXJl"},
	}
}

// callback delivers Steam's answer to the callback handler, as the browser's
// redirect back from Steam would.
func callback(t *testing.T, returnTo string, answer url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	target := returnTo + "&" + answer.Encode()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	SteamOpenIDCallbackHandler(rec, req)
	return rec
}

func signedIn(rec *httptest.ResponseRecorder) bool {
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookieName && c.Value != "" {
			return true
		}
	}
	return false
}

func TestSteamLoginHappyPath(t *testing.T) {
	newAuthDB(t, testSite)
	stub := newSteamStub(t)
	cookie, returnTo := startLogin(t, testSite)
	if !strings.HasPrefix(returnTo, testSite+steamCallbackPath+"?nonce=") {
		t.Fatalf("return_to = %q", returnTo)
	}
	if !cookie.Secure {
		t.Error("the state cookie for an https site must be Secure")
	}

	rec := callback(t, returnTo, steamAnswer(returnTo, testSteamID), cookie)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" || !signedIn(rec) {
		t.Fatalf("status %d, Location %q, signed in %v", rec.Code, rec.Header().Get("Location"), signedIn(rec))
	}
	if stub.calls.Load() != 1 {
		t.Fatalf("Steam was asked %d times, want 1", stub.calls.Load())
	}
	sent := stub.last.Load().(url.Values)
	if sent.Get("openid.mode") != "check_authentication" || sent.Get("openid.return_to") != returnTo {
		t.Errorf("verification request: %v", sent)
	}
}

func TestSteamLoginRejectsAnswersNotMeantForThisSite(t *testing.T) {
	cases := map[string]func(answer url.Values, returnTo string){
		// The attack from the audit: an answer Steam issued for another site.
		"return address of another site": func(a url.Values, _ string) {
			a.Set("openid.return_to", "https://evil.example.net/api/auth/steam/callback?nonce=x")
		},
		"return address with a different nonce": func(a url.Values, returnTo string) {
			a.Set("openid.return_to", returnTo+"x")
		},
		"return address on http instead of https": func(a url.Values, returnTo string) {
			a.Set("openid.return_to", strings.Replace(returnTo, "https://", "http://", 1))
		},
		"no return address": func(a url.Values, _ string) { a.Del("openid.return_to") },
		"claimed id sent twice": func(a url.Values, _ string) {
			a.Add("openid.claimed_id", "https://steamcommunity.com/openid/id/76561198000000002")
		},
		"return address sent twice": func(a url.Values, returnTo string) {
			a.Add("openid.return_to", returnTo)
		},
		"another provider's endpoint": func(a url.Values, _ string) {
			a.Set("openid.op_endpoint", "https://evil.example.net/openid/login")
		},
		"identity differs from claimed id": func(a url.Values, _ string) {
			a.Set("openid.identity", "https://steamcommunity.com/openid/id/76561198000000002")
		},
		"claimed id that is not a Steam profile": func(a url.Values, _ string) {
			a.Set("openid.claimed_id", "https://evil.example.net/openid/id/"+testSteamID)
			a.Set("openid.identity", "https://evil.example.net/openid/id/"+testSteamID)
		},
		"claimed id with trailing text": func(a url.Values, _ string) {
			a.Set("openid.claimed_id", "https://steamcommunity.com/openid/id/"+testSteamID+"/x")
			a.Set("openid.identity", "https://steamcommunity.com/openid/id/"+testSteamID+"/x")
		},
		"return address not covered by the signature": func(a url.Values, _ string) {
			a.Set("openid.signed", "signed,op_endpoint,claimed_id,identity,response_nonce,assoc_handle")
		},
		"claimed id not covered by the signature": func(a url.Values, _ string) {
			a.Set("openid.signed", "signed,op_endpoint,identity,return_to,response_nonce,assoc_handle")
		},
		"no signed list":  func(a url.Values, _ string) { a.Del("openid.signed") },
		"no signature":    func(a url.Values, _ string) { a.Del("openid.sig") },
		"wrong namespace": func(a url.Values, _ string) { a.Set("openid.ns", "http://openid.net/signon/1.0") },
		"wrong mode":      func(a url.Values, _ string) { a.Set("openid.mode", "setup_needed") },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			newAuthDB(t, testSite)
			stub := newSteamStub(t)
			cookie, returnTo := startLogin(t, testSite)
			answer := steamAnswer(returnTo, testSteamID)
			mutate(answer, returnTo)

			rec := callback(t, returnTo, answer, cookie)
			if signedIn(rec) {
				t.Fatal("a session was created")
			}
			if loc := rec.Header().Get("Location"); loc != "/login?error=steam_failed" {
				t.Errorf("Location %q, want the failure page", loc)
			}
			if stub.calls.Load() != 0 {
				t.Errorf("Steam was asked although the answer should have been refused first")
			}
		})
	}
}

func TestSteamLoginNeedsSteamToConfirm(t *testing.T) {
	replies := map[string]struct {
		status int
		body   string
	}{
		"Steam says invalid":        {http.StatusOK, "ns:" + openIDNamespace + "\nis_valid:false\n"},
		"no verdict":                {http.StatusOK, "ns:" + openIDNamespace + "\n"},
		"verdict inside other text": {http.StatusOK, "error:not is_valid:true\n"},
		"valid then invalid":        {http.StatusOK, "is_valid:true\nis_valid:false\n"},
		"error status":              {http.StatusInternalServerError, "is_valid:true\n"},
		"redirect":                  {http.StatusFound, "is_valid:true\n"},
	}
	for name, reply := range replies {
		t.Run(name, func(t *testing.T) {
			newAuthDB(t, testSite)
			stub := newSteamStub(t)
			stub.reply.Store(reply.body)
			stub.status.Store(int32(reply.status))
			cookie, returnTo := startLogin(t, testSite)
			rec := callback(t, returnTo, steamAnswer(returnTo, testSteamID), cookie)
			if signedIn(rec) {
				t.Fatal("a session was created")
			}
		})
	}
}

func TestSteamLoginAnswerWorksOnlyOnce(t *testing.T) {
	newAuthDB(t, testSite)
	newSteamStub(t)
	cookie, returnTo := startLogin(t, testSite)
	answer := steamAnswer(returnTo, testSteamID)
	if rec := callback(t, returnTo, answer, cookie); !signedIn(rec) {
		t.Fatal("first use failed")
	}
	if rec := callback(t, returnTo, answer, cookie); signedIn(rec) {
		t.Fatal("the same answer signed in a second time")
	}
}

func TestSteamLoginFailureUsesUpTheState(t *testing.T) {
	newAuthDB(t, testSite)
	newSteamStub(t)
	cookie, returnTo := startLogin(t, testSite)

	cancelled := url.Values{"openid.mode": {"cancel"}, "openid.ns": {openIDNamespace}}
	rec := callback(t, returnTo, cancelled, cookie)
	if loc := rec.Header().Get("Location"); loc != "/login?error=steam_cancelled" {
		t.Fatalf("cancel: Location %q", loc)
	}
	if rec := callback(t, returnTo, steamAnswer(returnTo, testSteamID), cookie); signedIn(rec) {
		t.Fatal("a cancelled sign-in could still be completed")
	}
}

func TestSteamLoginNeedsMatchingStateCookie(t *testing.T) {
	newAuthDB(t, testSite)
	newSteamStub(t)
	cookie, returnTo := startLogin(t, testSite)
	answer := steamAnswer(returnTo, testSteamID)

	if rec := callback(t, returnTo, answer, nil); rec.Code != http.StatusBadRequest || signedIn(rec) {
		t.Errorf("no cookie: status %d, signed in %v", rec.Code, signedIn(rec))
	}
	other := &http.Cookie{Name: NonceCookieName, Value: "someone-elses-state"}
	if rec := callback(t, returnTo, answer, other); rec.Code != http.StatusBadRequest || signedIn(rec) {
		t.Errorf("wrong cookie: status %d, signed in %v", rec.Code, signedIn(rec))
	}
	// Neither attempt used up the real browser's sign-in.
	if rec := callback(t, returnTo, answer, cookie); !signedIn(rec) {
		t.Error("the genuine browser could no longer finish signing in")
	}
}

func TestSteamLoginUnknownUserIsNotSignedIn(t *testing.T) {
	newAuthDB(t, testSite)
	newSteamStub(t)
	cookie, returnTo := startLogin(t, testSite)
	rec := callback(t, returnTo, steamAnswer(returnTo, "76561198000000099"), cookie)
	if signedIn(rec) || rec.Header().Get("Location") != "/login?error=steam_unauthorized" {
		t.Fatalf("signed in %v, Location %q", signedIn(rec), rec.Header().Get("Location"))
	}
}

func TestSteamLoginIsOffUntilASiteAddressIsSet(t *testing.T) {
	newAuthDB(t)
	if SteamLoginEnabled() {
		t.Fatal("Steam sign-in reported as enabled with no site address")
	}
	req := httptest.NewRequest(http.MethodGet, testSite+"/api/auth/steam", nil)
	rec := httptest.NewRecorder()
	SteamOpenIDStartHandler(rec, req)
	if loc := rec.Header().Get("Location"); loc != "/login?error=steam_not_configured" {
		t.Fatalf("Location %q", loc)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Error("a state cookie was set although sign-in is off")
	}
}

// The start handler must never build the realm from the request's own headers:
// a forged Host or X-Forwarded-Host would otherwise start a sign-in "for" a site
// of the caller's choosing.
func TestSteamLoginStartIgnoresForgedHost(t *testing.T) {
	newAuthDB(t, testSite)
	for name, set := range map[string]func(r *http.Request){
		"forged Host":             func(r *http.Request) { r.Host = "evil.example.net" },
		"forged X-Forwarded-Host": func(r *http.Request) { r.Header.Set("X-Forwarded-Host", "evil.example.net") },
		// The site is configured as https; the same host over plain http is another address.
		"plain http": func(r *http.Request) { r.TLS = nil; r.Header.Del("X-Forwarded-Proto") },
	} {
		req := httptest.NewRequest(http.MethodGet, testSite+"/api/auth/steam", nil)
		req.Header.Set("X-Forwarded-Proto", "https")
		set(req)
		rec := httptest.NewRecorder()
		SteamOpenIDStartHandler(rec, req)
		if loc := rec.Header().Get("Location"); loc != "/login?error=steam_wrong_address" {
			t.Errorf("%s: Location %q, want the wrong-address page", name, loc)
		}
	}
}

func TestSteamLoginSupportsSeveralSiteAddresses(t *testing.T) {
	const lan = "http://192.168.1.10:8080"
	newAuthDB(t, testSite, lan)
	newSteamStub(t)

	cookie, returnTo := startLogin(t, lan)
	if !strings.HasPrefix(returnTo, lan+steamCallbackPath) {
		t.Fatalf("return_to = %q", returnTo)
	}
	if cookie.Secure {
		t.Error("the state cookie for an http site must not be Secure, or the browser drops it")
	}
	// An answer for one configured address is not accepted for a sign-in started on another.
	otherCookie, otherReturnTo := startLogin(t, testSite)
	if rec := callback(t, otherReturnTo, steamAnswer(returnTo, testSteamID), otherCookie); signedIn(rec) {
		t.Fatal("an answer for the LAN address completed a sign-in started on the public one")
	}
	if rec := callback(t, returnTo, steamAnswer(returnTo, testSteamID), cookie); !signedIn(rec) {
		t.Fatal("sign-in on the LAN address failed")
	}
}

func TestNormalizeSiteURL(t *testing.T) {
	good := map[string]string{
		"https://Ideal.Example.com":      "https://ideal.example.com",
		"https://ideal.example.com/":     "https://ideal.example.com",
		"  https://ideal.example.com  ":  "https://ideal.example.com",
		"https://ideal.example.com:443":  "https://ideal.example.com",
		"http://ideal.example.com:80":    "http://ideal.example.com",
		"HTTP://192.168.1.10:8080":       "http://192.168.1.10:8080",
		"https://ideal.example.com:8443": "https://ideal.example.com:8443",
		"http://localhost:8080":          "http://localhost:8080",
		"http://[::1]:8080":              "http://[::1]:8080",
	}
	for in, want := range good {
		if got, err := NormalizeSiteURL(in); err != nil || got != want {
			t.Errorf("NormalizeSiteURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{
		"", "ideal.example.com", "ftp://ideal.example.com", "https://", "https://user:pw@ideal.example.com",
		"https://ideal.example.com/app", "https://ideal.example.com?x=1", "https://ideal.example.com/#frag",
		"https://ideal.example.com:abc", "javascript:alert(1)", "//ideal.example.com",
	} {
		if got, err := NormalizeSiteURL(bad); err == nil {
			t.Errorf("NormalizeSiteURL(%q) = %q, want an error", bad, got)
		}
	}

	if _, err := NormalizeSiteURLs([]string{"https://a.example", "https://b.example", "https://c.example",
		"https://d.example", "https://e.example", "https://f.example"}); err == nil {
		t.Error("more addresses than the cap were accepted")
	}
	got, err := NormalizeSiteURLs([]string{"https://a.example/", "", "https://A.example", " "})
	if err != nil || len(got) != 1 || got[0] != "https://a.example" {
		t.Errorf("NormalizeSiteURLs dedupe = %v, %v", got, err)
	}
}

func TestPendingLoginsAreBounded(t *testing.T) {
	pendingLogins.Lock()
	saved := pendingLogins.m
	pendingLogins.m = make(map[string]pendingLogin)
	pendingLogins.Unlock()
	t.Cleanup(func() {
		pendingLogins.Lock()
		pendingLogins.m = saved
		pendingLogins.Unlock()
	})

	for i := 0; i < maxPendingLogins+50; i++ {
		n, err := generateNonce()
		if err != nil {
			t.Fatal(err)
		}
		rememberLogin(n, testSite)
	}
	pendingLogins.Lock()
	size := len(pendingLogins.m)
	pendingLogins.Unlock()
	if size > maxPendingLogins {
		t.Fatalf("%d pending sign-ins kept, cap is %d", size, maxPendingLogins)
	}
	// The newest one is still usable.
	rememberLogin("newest", testSite)
	if origin, ok := takeLogin("newest"); !ok || origin != testSite {
		t.Fatalf("takeLogin(newest) = %q, %v", origin, ok)
	}
	if _, ok := takeLogin("newest"); ok {
		t.Fatal("a sign-in could be taken twice")
	}
}
