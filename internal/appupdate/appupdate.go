// Package appupdate checks whether a newer Ideal release has been published on
// GitHub. It is about Ideal itself; mod and Arma branch updates are the job of
// package updatecheck.
package appupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/version"
)

// releasePageBase plus a tag is the page a user is sent to. The link is built
// here from the checked tag; no URL out of GitHub's answer reaches the UI.
const releasePageBase = "https://github.com/ilbinek/ideal/releases/tag/"

// maxBody caps how much of GitHub's answer is read.
const maxBody = 1 << 20

// manualCooldown is how soon after a check a manual "check now" asks again.
const manualCooldown = 30 * time.Second

// Variables so tests can point the check at a local server and shorten waits.
var (
	// latestReleaseURL answers with the newest published release that is
	// neither a draft nor a pre-release.
	latestReleaseURL = "https://api.github.com/repos/ilbinek/ideal/releases/latest"
	// startupDelay keeps the first check out of the startup rush.
	startupDelay  = 30 * time.Second
	checkInterval = 6 * time.Hour
	httpClient    = &http.Client{Timeout: 15 * time.Second}
)

// ErrNotRelease is returned by Check for a build without a release version,
// which has nothing to compare against.
var ErrNotRelease = errors.New("not a release build")

// Status is what the UI is told about Ideal's own version.
type Status struct {
	CurrentVersion string `json:"currentVersion"`
	// IsRelease is false for builds that were not made from a release tag.
	// Those never check and never report an update.
	IsRelease    bool `json:"isRelease"`
	CheckEnabled bool `json:"checkEnabled"`
	// LatestVersion is empty until a check has found a release.
	LatestVersion   string     `json:"latestVersion"`
	UpdateAvailable bool       `json:"updateAvailable"`
	ReleaseURL      string     `json:"releaseUrl"`
	CheckedAt       *time.Time `json:"checkedAt"`
	// Error is why the last check failed, empty when it worked.
	Error string `json:"error"`
}

// Checker looks up the latest release and remembers the answer in memory.
type Checker struct {
	// schedMu guards the background loop.
	schedMu sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}

	// checkMu lets one check run at a time.
	checkMu sync.Mutex

	// mu guards the remembered result.
	mu          sync.Mutex
	latestTag   string
	etag        string
	checkedAt   time.Time
	lastAttempt time.Time
	lastErr     string
}

// Default is the process-wide release checker.
var Default = &Checker{}

// CheckEnabled reports the stored setting. The check is on by default, so a
// setting that cannot be read counts as on.
func CheckEnabled() bool {
	enabled, err := database.GetAppUpdateCheckEnabled()
	if err != nil {
		return true
	}
	return enabled
}

// Start begins the background checks (idempotent).
func (c *Checker) Start() {
	c.Reload()
}

// Reload re-reads the setting and restarts or stops the background checks.
func (c *Checker) Reload() {
	enabled := CheckEnabled()

	c.schedMu.Lock()
	defer c.schedMu.Unlock()
	c.stopLocked()

	if !version.IsRelease() {
		log.Printf("[APPUPDATE] version %q is not a release build; not checking for new releases", version.Version)
		return
	}
	if !enabled {
		log.Printf("[APPUPDATE] release check is switched off in Settings")
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	c.cancel, c.done = cancel, done
	delay, interval := startupDelay, checkInterval
	log.Printf("[APPUPDATE] running %s; checking for new releases every %s", version.Version, interval)

	go func() {
		defer close(done)
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return
		}
		_ = c.Check(ctx)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				_ = c.Check(ctx)
			case <-ctx.Done():
				return
			}
		}
	}()
}

// Stop ends the background checks and waits for a running one to finish.
func (c *Checker) Stop() {
	c.schedMu.Lock()
	defer c.schedMu.Unlock()
	c.stopLocked()
}

func (c *Checker) stopLocked() {
	if c.cancel == nil {
		return
	}
	// Cancelling aborts a request in flight, so this wait is short.
	c.cancel()
	<-c.done
	c.cancel, c.done = nil, nil
}

// Check asks GitHub once and remembers the answer. A failed check keeps the
// previous answer and records why it failed.
func (c *Checker) Check(ctx context.Context) error {
	if !version.IsRelease() {
		return ErrNotRelease
	}
	c.checkMu.Lock()
	defer c.checkMu.Unlock()

	c.mu.Lock()
	etag := c.etag
	c.lastAttempt = time.Now()
	c.mu.Unlock()

	res, err := fetchLatest(ctx, etag)
	if ctx.Err() != nil {
		// Stopped or abandoned, which says nothing about GitHub.
		return ctx.Err()
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.lastErr = truncate(err.Error(), 200)
		log.Printf("[APPUPDATE] check failed: %v", err)
		return err
	}
	c.lastErr = ""
	c.checkedAt = time.Now()
	if res.notModified {
		return nil
	}
	previous := c.latestTag
	c.latestTag, c.etag = res.tag, res.etag
	if res.tag != previous && res.tag != "" {
		if latest, ok := version.Parse(res.tag); ok {
			if current, ok := version.Parse(version.Version); ok && version.Compare(latest, current) > 0 {
				log.Printf("[APPUPDATE] Ideal %s is available (running %s): %s", latest, version.Version, releasePageBase+res.tag)
			}
		}
	}
	return nil
}

// CheckNow is the manual check. Asked again within manualCooldown of the last
// check it returns the remembered answer instead of asking GitHub again.
func (c *Checker) CheckNow(ctx context.Context) Status {
	c.mu.Lock()
	recent := !c.lastAttempt.IsZero() && time.Since(c.lastAttempt) < manualCooldown
	c.mu.Unlock()
	if !recent {
		_ = c.Check(ctx)
	}
	return c.Status()
}

// Status returns what is currently known.
func (c *Checker) Status() Status {
	st := Status{
		CurrentVersion: version.Version,
		IsRelease:      version.IsRelease(),
		CheckEnabled:   CheckEnabled(),
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	st.Error = c.lastErr
	if !c.checkedAt.IsZero() {
		t := c.checkedAt.UTC()
		st.CheckedAt = &t
	}
	current, isRelease := version.Parse(version.Version)
	latest, known := version.Parse(c.latestTag)
	if isRelease && known {
		st.LatestVersion = latest.String()
		st.ReleaseURL = releasePageBase + c.latestTag
		st.UpdateAvailable = version.Compare(latest, current) > 0
	}
	return st
}

type fetchResult struct {
	// notModified means GitHub confirmed the remembered answer still holds.
	notModified bool
	// tag is the release tag, or empty when there is no usable release.
	tag  string
	etag string
}

func fetchLatest(ctx context.Context, etag string) (fetchResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestReleaseURL, nil)
	if err != nil {
		return fetchResult{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	// GitHub rejects requests without a User-Agent.
	req.Header.Set("User-Agent", "IDEAL/"+version.Version)
	if etag != "" {
		// An unchanged answer comes back as 304 and does not count against
		// GitHub's hourly limit for anonymous requests.
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return fetchResult{}, fmt.Errorf("could not reach GitHub: %w", err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusNotModified:
		return fetchResult{notModified: true}, nil
	case resp.StatusCode == http.StatusNotFound:
		// The repository has no published release yet.
		return fetchResult{}, nil
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		if resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.StatusCode == http.StatusTooManyRequests {
			return fetchResult{}, errors.New("GitHub's request limit for this address is used up; the check is tried again later")
		}
		return fetchResult{}, fmt.Errorf("GitHub answered %s", resp.Status)
	case resp.StatusCode != http.StatusOK:
		return fetchResult{}, fmt.Errorf("GitHub answered %s", resp.Status)
	}

	var release struct {
		TagName    string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&release); err != nil {
		return fetchResult{}, fmt.Errorf("could not read GitHub's answer: %w", err)
	}

	res := fetchResult{etag: resp.Header.Get("ETag")}
	// Only a published full release on a vX.Y.Z tag counts. The tag is also
	// put into a link, and Parse leaves nothing but digits, dots and a "v".
	if _, ok := version.Parse(release.TagName); ok && !release.Draft && !release.Prerelease {
		res.tag = release.TagName
	}
	return res, nil
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}
