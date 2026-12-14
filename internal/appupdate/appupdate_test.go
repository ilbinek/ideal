package appupdate

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/version"
)

// github stands in for the GitHub API. Tests change what it answers.
type github struct {
	mu     sync.Mutex
	status int
	body   string
	etag   string
	header http.Header

	hits        int
	conditional int // requests answered with 304
	lastRequest http.Header
}

func (g *github) set(status int, body string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.status, g.body = status, body
}

func (g *github) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.hits
}

func (g *github) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.hits++
	g.lastRequest = r.Header.Clone()
	for k, v := range g.header {
		w.Header()[k] = v
	}
	if g.etag != "" {
		if r.Header.Get("If-None-Match") == g.etag {
			g.conditional++
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", g.etag)
	}
	w.WriteHeader(g.status)
	_, _ = w.Write([]byte(g.body))
}

func release(tag string) string {
	return `{"tag_name":"` + tag + `","draft":false,"prerelease":false,"html_url":"https://evil.example/phish"}`
}

// setup gives a test its own database, a running version and a fake GitHub.
func setup(t *testing.T, running string) (*github, *Checker) {
	t.Helper()
	t.Setenv("IDEAL_DATA_DIR", t.TempDir())
	if err := database.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	gh := &github{status: http.StatusOK, body: release("v1.0.7")}
	srv := httptest.NewServer(gh)
	t.Cleanup(srv.Close)

	oldVersion, oldURL := version.Version, latestReleaseURL
	version.Version, latestReleaseURL = running, srv.URL
	t.Cleanup(func() { version.Version, latestReleaseURL = oldVersion, oldURL })

	return gh, &Checker{}
}

func TestNewerReleaseIsReported(t *testing.T) {
	gh, c := setup(t, "v1.0.7")
	gh.set(http.StatusOK, release("v1.0.8"))

	if st := c.Status(); st.UpdateAvailable || st.LatestVersion != "" || st.CheckedAt != nil {
		t.Fatalf("status before any check: %+v", st)
	}
	if err := c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}

	st := c.Status()
	if !st.UpdateAvailable || st.LatestVersion != "v1.0.8" || st.CurrentVersion != "v1.0.7" {
		t.Fatalf("status: %+v", st)
	}
	// The link is built from the tag; the html_url GitHub sent is not used.
	if st.ReleaseURL != "https://github.com/ilbinek/ideal/releases/tag/v1.0.8" {
		t.Errorf("release link: %q", st.ReleaseURL)
	}
	if st.CheckedAt == nil || st.Error != "" || !st.IsRelease || !st.CheckEnabled {
		t.Errorf("status: %+v", st)
	}
	if ua := gh.lastRequest.Get("User-Agent"); ua != "IDEAL/v1.0.7" {
		t.Errorf("User-Agent: %q", ua)
	}
	if accept := gh.lastRequest.Get("Accept"); accept != "application/vnd.github+json" {
		t.Errorf("Accept: %q", accept)
	}
}

func TestWhichReleasesCount(t *testing.T) {
	cases := []struct {
		name       string
		running    string
		status     int
		body       string
		wantUpdate bool
		wantLatest string
	}{
		{"same version", "v1.0.7", 200, release("v1.0.7"), false, "v1.0.7"},
		{"older release", "v1.0.8", 200, release("v1.0.7"), false, "v1.0.7"},
		{"numeric compare", "v1.0.9", 200, release("v1.0.10"), true, "v1.0.10"},
		{"tag without v", "v1.0.7", 200, release("1.0.8"), true, "v1.0.8"},
		{"draft", "v1.0.7", 200, `{"tag_name":"v1.0.8","draft":true}`, false, ""},
		{"pre-release flag", "v1.0.7", 200, `{"tag_name":"v1.0.8","prerelease":true}`, false, ""},
		{"pre-release tag", "v1.0.7", 200, release("v1.0.8-rc1"), false, ""},
		{"tag that is no version", "v1.0.7", 200, release("nightly"), false, ""},
		{"tag with a path", "v1.0.7", 200, release("v9.9.9/../../evil"), false, ""},
		{"no tag", "v1.0.7", 200, `{}`, false, ""},
		{"no releases yet", "v1.0.7", 404, `{"message":"Not Found"}`, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gh, c := setup(t, tc.running)
			gh.set(tc.status, tc.body)
			if err := c.Check(context.Background()); err != nil {
				t.Fatalf("check: %v", err)
			}
			st := c.Status()
			if st.UpdateAvailable != tc.wantUpdate || st.LatestVersion != tc.wantLatest || st.Error != "" {
				t.Fatalf("status: %+v", st)
			}
			if tc.wantLatest == "" && st.ReleaseURL != "" {
				t.Errorf("release link without a release: %q", st.ReleaseURL)
			}
		})
	}
}

func TestFailedCheckKeepsLastAnswer(t *testing.T) {
	gh, c := setup(t, "v1.0.7")
	gh.set(http.StatusOK, release("v1.0.8"))
	if err := c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}

	failures := []struct {
		status int
		body   string
	}{
		{http.StatusInternalServerError, "boom"},
		{http.StatusOK, "<html>not json</html>"},
		{http.StatusBadGateway, ""},
	}
	for _, f := range failures {
		gh.set(f.status, f.body)
		if err := c.Check(context.Background()); err == nil {
			t.Fatalf("status %d body %q: no error", f.status, f.body)
		}
		st := c.Status()
		if !st.UpdateAvailable || st.LatestVersion != "v1.0.8" {
			t.Fatalf("status %d: last answer was lost: %+v", f.status, st)
		}
		if st.Error == "" {
			t.Fatalf("status %d: no error recorded", f.status)
		}
	}

	gh.set(http.StatusOK, release("v1.0.9"))
	if err := c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := c.Status(); st.Error != "" || st.LatestVersion != "v1.0.9" {
		t.Fatalf("status after recovery: %+v", st)
	}
}

func TestRateLimitIsNamed(t *testing.T) {
	gh, c := setup(t, "v1.0.7")
	gh.header = http.Header{"X-Ratelimit-Remaining": {"0"}}
	gh.set(http.StatusForbidden, `{"message":"API rate limit exceeded"}`)
	if err := c.Check(context.Background()); err == nil {
		t.Fatal("no error")
	}
	if st := c.Status(); !strings.Contains(st.Error, "limit") {
		t.Fatalf("error: %q", st.Error)
	}
}

func TestUnreachableGitHub(t *testing.T) {
	_, c := setup(t, "v1.0.7")
	dead := httptest.NewServer(http.NotFoundHandler())
	latestReleaseURL = dead.URL
	dead.Close()

	if err := c.Check(context.Background()); err == nil {
		t.Fatal("no error")
	}
	st := c.Status()
	if !strings.Contains(st.Error, "could not reach GitHub") || st.UpdateAvailable || st.CheckedAt != nil {
		t.Fatalf("status: %+v", st)
	}
}

func TestUnchangedAnswerUsesETag(t *testing.T) {
	gh, c := setup(t, "v1.0.7")
	gh.etag = `W/"abc"`
	gh.set(http.StatusOK, release("v1.0.8"))

	for i := 0; i < 3; i++ {
		if err := c.Check(context.Background()); err != nil {
			t.Fatal(err)
		}
		if st := c.Status(); !st.UpdateAvailable || st.LatestVersion != "v1.0.8" {
			t.Fatalf("check %d: %+v", i, st)
		}
	}
	if gh.hits != 3 || gh.conditional != 2 {
		t.Fatalf("hits %d, answered 304 %d; want 3 and 2", gh.hits, gh.conditional)
	}

	// A new release changes the ETag and is picked up.
	gh.etag = `W/"def"`
	gh.set(http.StatusOK, release("v1.1.0"))
	if err := c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := c.Status(); st.LatestVersion != "v1.1.0" {
		t.Fatalf("status: %+v", st)
	}
}

func TestDevBuildNeverAsks(t *testing.T) {
	gh, c := setup(t, "dev")
	gh.set(http.StatusOK, release("v9.9.9"))
	shortWaits(t)

	if err := c.Check(context.Background()); !errors.Is(err, ErrNotRelease) {
		t.Fatalf("Check: %v", err)
	}
	c.Start()
	defer c.Stop()
	time.Sleep(100 * time.Millisecond)
	st := c.CheckNow(context.Background())

	if n := gh.count(); n != 0 {
		t.Fatalf("a dev build asked GitHub %d time(s)", n)
	}
	if st.IsRelease || st.UpdateAvailable || st.LatestVersion != "" || st.CurrentVersion != "dev" {
		t.Fatalf("status: %+v", st)
	}
}

func TestSwitchedOffNeverAsksOnItsOwn(t *testing.T) {
	gh, c := setup(t, "v1.0.7")
	gh.set(http.StatusOK, release("v1.0.8"))
	shortWaits(t)
	if err := database.SaveAppUpdateCheckEnabled(false); err != nil {
		t.Fatal(err)
	}

	c.Start()
	defer c.Stop()
	time.Sleep(100 * time.Millisecond)
	if n := gh.count(); n != 0 {
		t.Fatalf("asked GitHub %d time(s) while switched off", n)
	}
	if st := c.Status(); st.CheckEnabled {
		t.Fatalf("status: %+v", st)
	}

	// Switching it back on starts the checks.
	if err := database.SaveAppUpdateCheckEnabled(true); err != nil {
		t.Fatal(err)
	}
	c.Reload()
	// GitHub counts the request before the answer has been read and stored,
	// so the status is what is waited for.
	waitFor(t, func() bool { return c.Status().UpdateAvailable })
	if st := c.Status(); !st.CheckEnabled || st.LatestVersion != "v1.0.8" {
		t.Fatalf("status: %+v", st)
	}
}

func TestBackgroundChecksRepeatAndStop(t *testing.T) {
	gh, c := setup(t, "v1.0.7")
	gh.set(http.StatusOK, release("v1.0.8"))
	shortWaits(t)

	c.Start()
	waitFor(t, func() bool { return gh.count() >= 3 })
	c.Stop()

	n := gh.count()
	time.Sleep(100 * time.Millisecond)
	if after := gh.count(); after != n {
		t.Fatalf("still asking after Stop: %d then %d", n, after)
	}
	if st := c.Status(); !st.UpdateAvailable {
		t.Fatalf("status: %+v", st)
	}
}

func TestCheckNowHasCooldown(t *testing.T) {
	gh, c := setup(t, "v1.0.7")
	gh.set(http.StatusOK, release("v1.0.8"))

	for i := 0; i < 5; i++ {
		if st := c.CheckNow(context.Background()); !st.UpdateAvailable {
			t.Fatalf("call %d: %+v", i, st)
		}
	}
	if n := gh.count(); n != 1 {
		t.Fatalf("five quick manual checks asked GitHub %d times, want 1", n)
	}
}

// shortWaits makes the background loop fast for the length of a test.
func shortWaits(t *testing.T) {
	t.Helper()
	oldDelay, oldInterval := startupDelay, checkInterval
	startupDelay, checkInterval = 5*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { startupDelay, checkInterval = oldDelay, oldInterval })
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
