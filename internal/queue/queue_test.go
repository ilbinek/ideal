package queue

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/depot"
	"arma3modmanager/internal/diskinfo"
	"arma3modmanager/internal/steam"
)

// fakeDownloads stands in for the downloaders and the content store. What a
// mod's tries return is scripted per Workshop id.
type fakeDownloads struct {
	mu sync.Mutex
	// results are the outcomes of a mod's tries in order; the last repeats.
	// A mod without an entry succeeds.
	results map[string][]error
	// hold makes a mod's tries wait until the channel is closed (or the
	// download is cancelled).
	hold map[string]chan struct{}
	// stall, while set, makes every try fail with this queue-wide error.
	stall error
	// delay is how long a try takes when nothing holds it.
	delay time.Duration

	tries      map[string]int
	started    []string
	aborted    []string
	finalized  []string
	running    int
	maxRunning int
}

func (f *fakeDownloads) fetch(ctx context.Context, _ *database.Config, it Item, report func(depot.ProgressUpdate)) error {
	f.mu.Lock()
	f.tries[it.WorkshopID]++
	try := f.tries[it.WorkshopID]
	f.started = append(f.started, it.WorkshopID)
	f.running++
	f.maxRunning = max(f.maxRunning, f.running)
	hold := f.hold[it.WorkshopID]
	stall := f.stall
	results := f.results[it.WorkshopID]
	delay := f.delay
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.running--
		f.mu.Unlock()
	}()

	report(depot.ProgressUpdate{Stage: "downloading", Message: "Downloading", Percentage: 50})
	if stall != nil {
		return stall
	}
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	} else if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if len(results) == 0 {
		return nil
	}
	return results[min(try, len(results))-1]
}

func (f *fakeDownloads) count(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tries[id]
}

func (f *fakeDownloads) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

// openDB gives the test an empty database with the given Workshop ids as mods.
func openDB(t *testing.T, workshopIDs ...string) map[string]database.Mod {
	t.Helper()
	t.Setenv("IDEAL_DATA_DIR", t.TempDir())
	if err := database.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	refs := make([]database.ModRef, len(workshopIDs))
	for i, id := range workshopIDs {
		refs[i] = database.ModRef{WorkshopID: id, Name: "Mod " + id}
	}
	if _, err := database.AddModsBulk(nil, refs); err != nil {
		t.Fatal(err)
	}
	mods, err := database.GetModsByWorkshopIDs(workshopIDs)
	if err != nil {
		t.Fatal(err)
	}
	return mods
}

// newQueue is a queue over fake downloads that starts up to limit mods at once.
func newQueue(t *testing.T, limit int) (*Manager, *fakeDownloads) {
	t.Helper()
	f := &fakeDownloads{results: map[string][]error{}, hold: map[string]chan struct{}{}, tries: map[string]int{}}
	m := New()
	m.retryAfter = []time.Duration{15 * time.Millisecond, 15 * time.Millisecond}
	m.stallAfter = []time.Duration{time.Hour}
	m.doneLinger = time.Hour
	m.env = backend{
		config: func() (*database.Config, error) {
			return &database.Config{Downloader: depot.DownloaderGoSteam, MaxConcurrentDownloads: limit}, nil
		},
		prepare: func(int, string) (int, error) { return 1, nil },
		fetch:   f.fetch,
		finalize: func(_ int, workshopID string, _ int) error {
			f.set(func() { f.finalized = append(f.finalized, workshopID) })
			return nil
		},
		abort: func(_ int, workshopID string, _ int) {
			f.set(func() { f.aborted = append(f.aborted, workshopID) })
		},
		downloaded: func(int) {},
	}
	t.Cleanup(m.Close)
	return m, f
}

func pick(mods map[string]database.Mod, ids ...string) []database.Mod {
	out := make([]database.Mod, len(ids))
	for i, id := range ids {
		out[i] = mods[id]
	}
	return out
}

// state describes the queue as "workshopId=status" in list order.
func state(snap Snapshot) string {
	parts := make([]string, len(snap.Items))
	for i, it := range snap.Items {
		parts[i] = it.WorkshopID + "=" + it.Status
	}
	return strings.Join(parts, " ")
}

// waitFor waits until the queue looks as wanted.
func waitFor(t *testing.T, m *Manager, want string) Snapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		snap := m.Snapshot()
		if state(snap) == want {
			return snap
		}
		if time.Now().After(deadline) {
			t.Fatalf("queue is %q, want %q", state(snap), want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func stored(t *testing.T) string {
	t.Helper()
	rows, err := database.ListQueuedDownloads()
	if err != nil {
		t.Fatal(err)
	}
	parts := make([]string, len(rows))
	for i, r := range rows {
		parts[i] = r.WorkshopID + "=" + r.Status
	}
	return strings.Join(parts, " ")
}

func openProblems(t *testing.T) string {
	t.Helper()
	list, err := database.ListProblems(false, 0)
	if err != nil {
		t.Fatal(err)
	}
	parts := make([]string, len(list))
	for i, p := range list {
		parts[i] = fmt.Sprintf("%s/%s/%s", p.Kind, p.SubjectType, p.SubjectName)
	}
	sort.Strings(parts)
	return strings.Join(parts, " ")
}

// waitForProblems waits until the open problems are as wanted and returns
// what they are. The queue writes to the inbox after it has released its
// lock, so the inbox can lag behind a snapshot.
func waitForProblems(t *testing.T, want string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := openProblems(t)
		if got == want || time.Now().After(deadline) {
			return got
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// One mod Steam does not know used to fail every mod queued with it.
func TestOneBadModDoesNotFailTheOthers(t *testing.T) {
	mods := openDB(t, "11", "22", "33")
	m, f := newQueue(t, 4)
	f.results["22"] = []error{depot.Permanent(errors.New("workshop: item 22 lookup failed: FileNotFound"))}

	if n := m.Enqueue(pick(mods, "11", "22", "33")); n != 3 {
		t.Fatalf("enqueued %d", n)
	}
	snap := waitFor(t, m, "11=done 22=error 33=done")
	if snap.Processing || snap.Failed != 1 || snap.Done != 3 {
		t.Errorf("snapshot: %+v", snap)
	}
	if bad := snap.Items[1]; !strings.Contains(bad.Message, "FileNotFound") || bad.Attempts != 1 {
		t.Errorf("failed item: %+v", bad)
	}
	// A failure that is final is not tried again.
	time.Sleep(60 * time.Millisecond)
	if n := f.count("22"); n != 1 {
		t.Errorf("the bad mod was tried %d times", n)
	}
	if got := waitForProblems(t, "download_failed/mod/Mod 22"); got != "download_failed/mod/Mod 22" {
		t.Errorf("problems: %q", got)
	}
	// Only the failure is kept for the next start.
	if got := stored(t); got != "22=error" {
		t.Errorf("stored queue: %q", got)
	}
}

func TestPassingFailuresAreRetriedAndThenGiveUp(t *testing.T) {
	mods := openDB(t, "11", "22")
	m, f := newQueue(t, 4)
	flaky := errors.New("connection reset")
	f.results["11"] = []error{flaky, flaky, nil}
	f.results["22"] = []error{flaky}

	m.Enqueue(pick(mods, "11", "22"))
	snap := waitFor(t, m, "11=done 22=error")
	if f.count("11") != 3 {
		t.Errorf("11 took %d tries, want 3", f.count("11"))
	}
	// Two pauses are configured, so the third failure in a row is the last.
	if f.count("22") != 3 || snap.Items[1].Attempts != 3 {
		t.Errorf("22: %d tries, %d counted", f.count("22"), snap.Items[1].Attempts)
	}
	// Every failed try throws its half-written folder away.
	f.set(func() {
		if len(f.aborted) != 5 {
			t.Errorf("aborted %v", f.aborted)
		}
	})
	// The inbox hears about the mod once, when it has failed for good.
	if got := waitForProblems(t, "download_failed/mod/Mod 22"); got != "download_failed/mod/Mod 22" {
		t.Errorf("problems: %q", got)
	}
}

func TestRetryingItemShowsWhenItIsTriedAgain(t *testing.T) {
	mods := openDB(t, "11")
	m, f := newQueue(t, 1)
	m.retryAfter = []time.Duration{time.Hour}
	f.results["11"] = []error{errors.New("timeout"), nil}

	m.Enqueue(pick(mods, "11"))
	snap := waitFor(t, m, "11=retrying")
	it := snap.Items[0]
	if it.NextAttemptAt == nil || time.Until(*it.NextAttemptAt) < 50*time.Minute || it.Attempts != 1 || !snap.Processing {
		t.Fatalf("retrying item: %+v, processing %v", it, snap.Processing)
	}
	if got := stored(t); got != "11=retrying" {
		t.Errorf("stored queue: %q", got)
	}
	// "Retry" on a waiting mod skips the wait.
	if !m.Retry(mods["11"].ID) {
		t.Fatal("Retry found nothing to retry")
	}
	waitFor(t, m, "11=done")
	if got := stored(t); got != "" {
		t.Errorf("stored queue after success: %q", got)
	}
}

func TestCancel(t *testing.T) {
	mods := openDB(t, "11", "22", "33", "44")
	m, f := newQueue(t, 2)
	for _, id := range []string{"11", "22", "33", "44"} {
		f.hold[id] = make(chan struct{})
	}
	m.Enqueue(pick(mods, "11", "22", "33", "44"))
	waitFor(t, m, "11=downloading 22=downloading 33=queued 44=queued")

	// A waiting mod just leaves.
	if !m.Cancel(mods["44"].ID) {
		t.Fatal("cancel of a queued mod")
	}
	waitFor(t, m, "11=downloading 22=downloading 33=queued")

	// A running one is stopped, its folder thrown away, and the next one starts.
	if !m.Cancel(mods["11"].ID) {
		t.Fatal("cancel of a running mod")
	}
	waitFor(t, m, "22=downloading 33=downloading")
	f.set(func() {
		if len(f.aborted) != 1 || f.aborted[0] != "11" {
			t.Errorf("aborted %v", f.aborted)
		}
	})
	if m.Cancel(mods["11"].ID) {
		t.Error("cancelling a mod that is gone should report nothing to do")
	}
	if got := stored(t); got != "22=queued 33=queued" {
		t.Errorf("stored queue: %q", got)
	}

	if n := m.CancelAll(); n != 2 {
		t.Errorf("CancelAll cancelled %d", n)
	}
	snap := waitFor(t, m, "")
	if snap.Processing {
		t.Error("an empty queue still says it is processing")
	}
	if got := stored(t); got != "" {
		t.Errorf("stored queue: %q", got)
	}
	// Cancelling is the admin's doing, not a failure.
	if got := waitForProblems(t, ""); got != "" {
		t.Errorf("problems: %q", got)
	}
	f.set(func() {
		if len(f.finalized) != 0 {
			t.Errorf("finalized %v", f.finalized)
		}
	})
}

func TestNoMoreThanTheLimitRunAtOnce(t *testing.T) {
	ids := []string{"11", "22", "33", "44", "55", "66", "77"}
	mods := openDB(t, ids...)
	m, f := newQueue(t, 3)
	f.delay = 20 * time.Millisecond

	m.Enqueue(pick(mods, ids...))
	waitFor(t, m, "11=done 22=done 33=done 44=done 55=done 66=done 77=done")
	f.set(func() {
		if f.maxRunning != 3 {
			t.Errorf("up to %d downloads ran at once, want 3", f.maxRunning)
		}
	})
}

// No Steam login is not the fault of any mod: the queue waits, with one
// message, instead of failing every mod in it.
func TestStallPausesTheQueue(t *testing.T) {
	mods := openDB(t, "11", "22", "33")
	m, f := newQueue(t, 2)
	f.stall = Stall("not logged in to Steam", fmt.Errorf("resume: %w", steam.ErrLoginRequired))

	m.Enqueue(pick(mods, "11", "22", "33"))
	deadline := time.Now().Add(5 * time.Second)
	for m.Snapshot().Paused == "" || m.Snapshot().Active != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("queue did not pause: %+v", m.Snapshot())
		}
		time.Sleep(2 * time.Millisecond)
	}
	snap := waitFor(t, m, "11=queued 22=queued 33=queued")
	if snap.Paused != "not logged in to Steam" || !snap.Processing || snap.Failed != 0 {
		t.Errorf("paused snapshot: %+v", snap)
	}
	for _, it := range snap.Items {
		if it.Attempts != 0 {
			t.Errorf("%s was charged a failed attempt", it.WorkshopID)
		}
	}
	if got := waitForProblems(t, "steam_login/steam/"); got != "steam_login/steam/" {
		t.Errorf("problems: %q", got)
	}
	tried := f.count("11") + f.count("22") + f.count("33")
	time.Sleep(50 * time.Millisecond)
	if again := f.count("11") + f.count("22") + f.count("33"); again != tried {
		t.Errorf("a paused queue kept trying: %d -> %d", tried, again)
	}
	if got := stored(t); got != "11=queued 22=queued 33=queued" {
		t.Errorf("stored queue: %q", got)
	}

	// Someone logs in.
	f.set(func() { f.stall = nil })
	m.Resume()
	snap = waitFor(t, m, "11=done 22=done 33=done")
	if snap.Paused != "" {
		t.Errorf("still paused: %q", snap.Paused)
	}
}

func TestStalledQueueTriesAgainByItself(t *testing.T) {
	mods := openDB(t, "11")
	m, f := newQueue(t, 1)
	m.stallAfter = []time.Duration{20 * time.Millisecond}
	f.stall = Stall("Steam's content servers could not be reached", errors.New("dial tcp: timeout"))

	m.Enqueue(pick(mods, "11"))
	deadline := time.Now().Add(5 * time.Second)
	for f.count("11") < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("only %d tries", f.count("11"))
		}
		time.Sleep(2 * time.Millisecond)
	}
	// However often it stalls in a row, the inbox is told once.
	if got := waitForProblems(t, "download_failed/downloads/"); got != "download_failed/downloads/" {
		t.Errorf("problems: %q", got)
	}
	f.set(func() { f.stall = nil })
	waitFor(t, m, "11=done")
	// The first download that goes through ends the trouble.
	if got := waitForProblems(t, ""); got != "" {
		t.Errorf("problems after recovery: %q", got)
	}
}

// Steam is unavailable first and turns the saved login down later: someone has
// to hear about the second, which does not pass by itself.
func TestLoginNeededLaterInTheRowIsAnnounced(t *testing.T) {
	mods := openDB(t, "11")
	m, f := newQueue(t, 1)
	m.stallAfter = []time.Duration{20 * time.Millisecond}
	f.stall = Stall("Steam could not be reached", errors.New("EOF"))

	m.Enqueue(pick(mods, "11"))
	if got := waitForProblems(t, "download_failed/downloads/"); got != "download_failed/downloads/" {
		t.Fatalf("problems: %q", got)
	}
	f.set(func() { f.stall = Stall("steam session expired", steam.ErrLoginRequired) })
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(openProblems(t), "steam_login/steam/") {
		if time.Now().After(deadline) {
			t.Fatalf("the login was not announced, problems: %q", openProblems(t))
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestRetryAndDismissFailed(t *testing.T) {
	mods := openDB(t, "11", "22", "33")
	m, f := newQueue(t, 4)
	gone := depot.Permanent(errors.New("no such item"))
	f.results["11"] = []error{gone, nil}
	f.results["22"] = []error{gone}
	f.results["33"] = []error{gone, nil}

	m.Enqueue(pick(mods, "11", "22", "33"))
	waitFor(t, m, "11=error 22=error 33=error")

	if !m.Retry(mods["11"].ID) {
		t.Fatal("Retry of a failed mod")
	}
	waitFor(t, m, "11=done 22=error 33=error")
	if got := waitForProblems(t, "download_failed/mod/Mod 22 download_failed/mod/Mod 33"); got != "download_failed/mod/Mod 22 download_failed/mod/Mod 33" {
		t.Errorf("problems after one retry: %q", got)
	}

	if !m.Dismiss(mods["22"].ID) {
		t.Fatal("Dismiss of a failed mod")
	}
	if got := stored(t); got != "33=error" {
		t.Errorf("stored queue: %q", got)
	}
	if n := m.RetryFailed(); n != 1 {
		t.Errorf("RetryFailed retried %d", n)
	}
	waitFor(t, m, "11=done 33=done")

	// Queueing a failed mod again takes it up from scratch, at the end.
	f.set(func() { f.results["22"] = nil })
	m.Enqueue(pick(mods, "22"))
	waitFor(t, m, "22=done")
	if n := m.DismissFailed(); n != 0 {
		t.Errorf("DismissFailed removed %d", n)
	}
}

func TestEnqueueSkipsWhatIsAlreadyWaiting(t *testing.T) {
	mods := openDB(t, "11", "22")
	m, f := newQueue(t, 1)
	f.hold["11"] = make(chan struct{})
	f.hold["22"] = make(chan struct{})

	if n := m.Enqueue(pick(mods, "11", "22")); n != 2 {
		t.Fatalf("enqueued %d", n)
	}
	waitFor(t, m, "11=downloading 22=queued")
	if n := m.Enqueue(pick(mods, "11", "22")); n != 0 {
		t.Errorf("a second enqueue added %d", n)
	}
	if !m.IsPending(mods["22"].ID) || m.IsPending(9999) {
		t.Error("IsPending")
	}
	close(f.hold["11"])
	close(f.hold["22"])
	waitFor(t, m, "11=done 22=done")
	if m.IsPending(mods["11"].ID) {
		t.Error("a finished mod is still pending")
	}
}

func TestFinishedItemsLeaveTheListAfterAWhile(t *testing.T) {
	mods := openDB(t, "11", "22")
	m, f := newQueue(t, 2)
	m.doneLinger = 30 * time.Millisecond
	f.results["22"] = []error{depot.Permanent(errors.New("gone"))}

	m.Enqueue(pick(mods, "11", "22"))
	waitFor(t, m, "11=done 22=error")
	// The one that finished is tidied away; the failure stays to be seen.
	snap := waitFor(t, m, "22=error")
	if snap.Processing || snap.Failed != 1 {
		t.Errorf("snapshot: %+v", snap)
	}
}

// What was waiting when Ideal stopped is downloaded after the next start, and
// what had failed is still shown with its reason.
func TestQueueSurvivesARestart(t *testing.T) {
	mods := openDB(t, "11", "22", "33", "44")
	m, f := newQueue(t, 1)
	f.results["11"] = []error{depot.Permanent(errors.New("no such item"))}
	f.hold["22"] = make(chan struct{})

	m.Enqueue(pick(mods, "11", "22", "33", "44"))
	waitFor(t, m, "11=error 22=downloading 33=queued 44=queued")
	m.Cancel(mods["44"].ID)
	waitFor(t, m, "11=error 22=downloading 33=queued")

	// Ideal stops in the middle of a download.
	m.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.mu.Lock()
		running := f.running
		f.mu.Unlock()
		if running == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the running download did not stop")
		}
		time.Sleep(2 * time.Millisecond)
	}
	if got := stored(t); got != "11=error 22=queued 33=queued" {
		t.Fatalf("stored queue: %q", got)
	}

	// The next start.
	m2, f2 := newQueue(t, 2)
	f2.hold["22"] = make(chan struct{})
	f2.hold["33"] = make(chan struct{})
	m2.Restore()
	snap := waitFor(t, m2, "11=error 22=downloading 33=downloading")
	if !strings.Contains(snap.Items[0].Message, "no such item") || snap.Items[0].Attempts != 1 {
		t.Errorf("restored failure: %+v", snap.Items[0])
	}
	close(f2.hold["22"])
	close(f2.hold["33"])
	waitFor(t, m2, "11=error 22=done 33=done")
	if f2.count("11") != 0 {
		t.Error("a mod that had failed for good was tried again by the restart")
	}
	if got := stored(t); got != "11=error" {
		t.Errorf("stored queue: %q", got)
	}
}

// Deleting a mod takes its queue entry along, so a restart does not bring back
// a download for something that is gone.
func TestDeletedModLeavesTheStoredQueue(t *testing.T) {
	mods := openDB(t, "11", "22")
	m, f := newQueue(t, 1)
	f.results["11"] = []error{depot.Permanent(errors.New("gone"))}
	f.results["22"] = []error{depot.Permanent(errors.New("gone"))}
	m.Enqueue(pick(mods, "11", "22"))
	waitFor(t, m, "11=error 22=error")

	if err := database.DeleteMod(mods["11"].ID); err != nil {
		t.Fatal(err)
	}
	if got := stored(t); got != "22=error" {
		t.Errorf("stored queue: %q", got)
	}
}

// A mod that does not fit on the disk is not retried, and a queue full of them
// tells the inbox once.
func TestNoSpaceIsFinalAndAnnouncedOnce(t *testing.T) {
	mods := openDB(t, "11", "22", "33")
	m, f := newQueue(t, 1)
	full := &diskinfo.NoSpaceError{Need: 5 << 30, Free: 3 << 30, Reserve: 2 << 30}
	f.results["11"] = []error{full}
	f.results["22"] = []error{fmt.Errorf("gosteam: %w", full)}

	m.Enqueue(pick(mods, "11", "22", "33"))
	snap := waitFor(t, m, "11=error 22=error 33=done")
	if f.count("11") != 1 || f.count("22") != 1 {
		t.Errorf("mods that do not fit were tried %d and %d times", f.count("11"), f.count("22"))
	}
	if msg := snap.Items[0].Message; !strings.Contains(msg, "5.0 GB needed") || !strings.Contains(msg, "3.0 GB free") {
		t.Errorf("message: %q", msg)
	}
	// 33 fitted and went through, which closes the notice again; before that
	// there was exactly one, for the queue and not per mod.
	if got := waitForProblems(t, ""); got != "" {
		t.Errorf("problems after a download went through: %q", got)
	}
	all, err := database.ListProblems(true, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Kind != "no_space" || all[0].SubjectType != "downloads" || all[0].Count != 1 {
		t.Errorf("problems raised: %+v", all)
	}

	// Still full: retrying fails again, and is announced again only because a
	// download has gone through in between.
	if n := m.RetryFailed(); n != 2 {
		t.Fatalf("RetryFailed: %d", n)
	}
	waitFor(t, m, "11=error 22=error 33=done")
	if got := waitForProblems(t, "no_space/downloads/"); got != "no_space/downloads/" {
		t.Errorf("problems after the retry: %q", got)
	}
	// Room has been made.
	f.set(func() { f.results["11"], f.results["22"] = nil, nil })
	m.RetryFailed()
	waitFor(t, m, "11=done 22=done 33=done")
	if got := waitForProblems(t, ""); got != "" {
		t.Errorf("problems at the end: %q", got)
	}
}
