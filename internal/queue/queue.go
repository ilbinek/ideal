// Package queue is the server-side download queue for mods.
//
// Every mod in it is its own task with its own context: it can be cancelled
// without the others, fails without the others, and is tried again on its own
// schedule. A scheduler starts as many tasks as the downloader allows. What is
// waiting, and what failed, is kept in the database, so a restart of Ideal
// neither forgets queued mods nor the reason a download failed.
//
// Two kinds of failure are told apart. A failure of one mod (it does not
// exist, a file would not download) concerns that mod: it is retried a few
// times with growing pauses and then shown as failed until someone retries or
// dismisses it. A failure that every mod would meet (no Steam login, Steam
// unreachable, the download tool missing) pauses the whole queue with one
// message instead of failing the mods one after the other.
package queue

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/depot"
	"arma3modmanager/internal/diskinfo"
	"arma3modmanager/internal/problems"
	"arma3modmanager/internal/steam"
)

// Item status values.
const (
	StatusQueued      = "queued"
	StatusDownloading = "downloading"
	// StatusRetrying: a try failed and the next one is scheduled.
	StatusRetrying = "retrying"
	StatusDone     = "done"
	// StatusError: failed for good. Stays until retried or dismissed.
	StatusError = "error"
)

// Item is a single mod in the queue.
type Item struct {
	ID         int     `json:"id"`
	WorkshopID string  `json:"workshopId"`
	Name       string  `json:"name"`
	Status     string  `json:"status"`
	Percentage float64 `json:"percentage"`
	Message    string  `json:"message"`
	FileName   string  `json:"fileName"`
	// Attempts counts the tries that failed so far.
	Attempts int `json:"attempts"`
	// NextAttemptAt is when a retrying item is tried again.
	NextAttemptAt *time.Time `json:"nextAttemptAt,omitempty"`

	// generation is set while downloading into a soft-versioned folder.
	generation int
	// cancel stops the item's download; set while it runs.
	cancel context.CancelFunc
	// cancelled is set when someone asked for this item to be stopped.
	cancelled bool
}

func (it *Item) pending() bool {
	return it.Status == StatusQueued || it.Status == StatusDownloading || it.Status == StatusRetrying
}

// Snapshot is the full, serializable state of the queue at a point in time.
type Snapshot struct {
	// Processing is true while anything is queued, downloading or due a retry.
	Processing bool `json:"processing"`
	Active     int  `json:"active"` // a mod ID currently downloading, 0 if none
	Total      int  `json:"total"`
	// Done counts the items that have ended, well or badly.
	Done int `json:"done"`
	// Failed counts the items that failed for good.
	Failed int `json:"failed"`
	// Paused says why nothing is being started; empty while the queue runs.
	Paused string `json:"paused"`
	Items  []Item `json:"items"`
}

// stallError is a failure that is not about the mod being downloaded: every
// other mod would fail the same way. It pauses the queue.
type stallError struct {
	reason string
	cause  error
}

func (e *stallError) Error() string { return e.reason }
func (e *stallError) Unwrap() error { return e.cause }

// Stall wraps a reason every download would fail for. A backend returns it
// instead of an ordinary error to have the queue pause rather than fail mods.
func Stall(reason string, cause error) error {
	return &stallError{reason: reason, cause: cause}
}

// backend is what the queue needs from the rest of Ideal. Tests replace parts.
type backend struct {
	// config returns the saved downloader settings; nil when none are saved.
	config func() (*database.Config, error)
	// prepare sets up the folder a mod is downloaded into and returns its
	// generation number.
	prepare func(modID int, workshopID string) (int, error)
	// fetch downloads the mod into the prepared folder. It returns when the
	// download has ended and must stop promptly when ctx is cancelled.
	fetch func(ctx context.Context, cfg *database.Config, it Item, report func(depot.ProgressUpdate)) error
	// finalize makes the downloaded generation the mod's current one.
	finalize func(modID int, workshopID string, generation int) error
	// abort throws a prepared generation away.
	abort func(modID int, workshopID string, generation int)
	// downloaded runs after a mod has been finalized.
	downloaded func(modID int)
}

// Manager owns the queue and broadcasts snapshots to subscribers.
type Manager struct {
	mu      sync.Mutex
	items   []*Item
	running int
	// paused is why nothing is started; pausedUntil is when that is tried
	// again without anyone asking (zero: not before someone acts).
	paused      string
	pausedUntil time.Time
	// stalls counts pauses in a row; a successful download ends the row.
	stalls int
	// clearAt is when finished items are dropped from the list.
	clearAt time.Time
	// noSpaceTold is set once the inbox has been told that the disk is too
	// full, until a download goes through again.
	noSpaceTold bool

	env backend
	// retryAfter are the pauses before a failed mod's 2nd, 3rd… try. A mod
	// that fails once more than there are entries has failed for good.
	retryAfter []time.Duration
	// stallAfter are the pauses before a stalled queue tries again by itself;
	// the last one repeats.
	stallAfter []time.Duration
	// doneLinger is how long finished items stay listed once the queue is idle.
	doneLinger time.Duration

	wake     chan struct{}
	loopOnce sync.Once
	// workers counts the scheduler and the downloads it started, so Close can
	// wait for them.
	workers sync.WaitGroup
	ctx     context.Context
	stop    context.CancelFunc

	lastProgress time.Time

	subMu sync.Mutex
	subs  map[chan Snapshot]struct{}
}

// Default is the process-wide queue.
var Default = New()

// New returns a queue wired to Ideal's downloaders and content store.
func New() *Manager {
	ctx, stop := context.WithCancel(context.Background())
	m := &Manager{
		retryAfter: []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute},
		stallAfter: []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute},
		doneLinger: 5 * time.Second,
		wake:       make(chan struct{}, 1),
		ctx:        ctx,
		stop:       stop,
		subs:       make(map[chan Snapshot]struct{}),
	}
	m.env = defaultBackend()
	return m
}

// Close stops the scheduler and every running download, and returns once they
// have finished: nothing of the queue writes to the database afterwards. The
// queue cannot be used afterwards. What was queued stays stored and comes back
// with Restore.
func (m *Manager) Close() {
	m.stop()
	m.workers.Wait()
}

func (m *Manager) kick() {
	if m.ctx.Err() != nil {
		return // closed
	}
	m.loopOnce.Do(func() {
		m.workers.Add(1)
		go func() {
			defer m.workers.Done()
			m.loop()
		}()
	})
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// --- adding, cancelling, retrying -----------------------------------------

// Enqueue adds the given mods to the queue (skipping ones already waiting or
// downloading) and returns the number added. A mod whose last download failed
// is taken up again from scratch.
func (m *Manager) Enqueue(mods []database.Mod) int {
	m.mu.Lock()
	// A new batch starts with a clean list: what finished well is dropped.
	m.dropFinishedLocked(false)

	added := 0
	for _, mod := range mods {
		if it := m.findLocked(mod.ID); it != nil {
			if it.pending() {
				continue
			}
			m.removeLocked(it)
		}
		it := &Item{ID: mod.ID, WorkshopID: mod.WorkshopID, Name: mod.Name, Status: StatusQueued}
		m.items = append(m.items, it)
		if err := database.RequeueDownload(it.ID, StatusQueued); err != nil {
			log.Printf("[QUEUE] could not store queued mod %s: %v", it.Name, err)
		}
		added++
	}
	if added > 0 {
		m.resumeLocked()
	}
	m.mu.Unlock()

	if added > 0 {
		m.broadcast()
		m.kick()
	}
	return added
}

// IsPending reports whether a mod is waiting in the queue or being downloaded.
func (m *Manager) IsPending(modID int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	it := m.findLocked(modID)
	return it != nil && it.pending()
}

// Cancel takes a mod out of the queue, stopping its download if it runs.
// It reports whether there was something to cancel.
func (m *Manager) Cancel(modID int) bool {
	m.mu.Lock()
	it := m.findLocked(modID)
	ok := it != nil && it.pending()
	if ok {
		m.cancelLocked(it)
	}
	m.mu.Unlock()
	if ok {
		m.broadcast()
		m.kick()
	}
	return ok
}

// CancelAll takes everything out of the queue that has not ended, stopping
// the downloads that run. It returns how many mods that were.
func (m *Manager) CancelAll() int {
	m.mu.Lock()
	n := 0
	for _, it := range append([]*Item(nil), m.items...) {
		if it.pending() {
			m.cancelLocked(it)
			n++
		}
	}
	m.mu.Unlock()
	if n > 0 {
		m.broadcast()
		m.kick()
	}
	return n
}

// cancelLocked removes a waiting item at once. A running one is told to stop
// and leaves the list when its download has actually ended.
func (m *Manager) cancelLocked(it *Item) {
	if it.Status == StatusDownloading {
		if !it.cancelled {
			it.cancelled = true
			it.Message = "Cancelling…"
			if it.cancel != nil {
				it.cancel()
			}
		}
		return
	}
	m.removeLocked(it)
	m.forgetLocked(it.ID)
}

// Retry queues a failed mod again, or tries a mod that waits for its next
// attempt at once. It reports whether there was such a mod.
func (m *Manager) Retry(modID int) bool {
	m.mu.Lock()
	it := m.findLocked(modID)
	ok := it != nil && m.retryLocked(it)
	if ok {
		m.resumeLocked()
	}
	m.mu.Unlock()
	if ok {
		m.broadcast()
		m.kick()
	}
	return ok
}

// RetryFailed queues every failed mod again and returns how many there were.
func (m *Manager) RetryFailed() int {
	m.mu.Lock()
	n := 0
	for _, it := range m.items {
		if it.Status == StatusError && m.retryLocked(it) {
			n++
		}
	}
	if n > 0 {
		m.resumeLocked()
	}
	m.mu.Unlock()
	if n > 0 {
		m.broadcast()
		m.kick()
	}
	return n
}

func (m *Manager) retryLocked(it *Item) bool {
	switch it.Status {
	case StatusError:
		it.Attempts = 0
	case StatusRetrying:
		// Keep the count: this only skips the wait.
	default:
		return false
	}
	it.Status = StatusQueued
	it.Message = "Waiting"
	it.Percentage = 0
	it.NextAttemptAt = nil
	m.storeLocked(it)
	return true
}

// Dismiss removes a mod that has ended (failed or finished) from the list.
func (m *Manager) Dismiss(modID int) bool {
	m.mu.Lock()
	it := m.findLocked(modID)
	ok := it != nil && !it.pending()
	if ok {
		m.removeLocked(it)
		m.forgetLocked(it.ID)
	}
	m.mu.Unlock()
	if ok {
		m.broadcast()
	}
	return ok
}

// DismissFailed removes every failed mod from the list and returns how many.
func (m *Manager) DismissFailed() int {
	m.mu.Lock()
	n := 0
	for _, it := range append([]*Item(nil), m.items...) {
		if it.Status == StatusError {
			m.removeLocked(it)
			m.forgetLocked(it.ID)
			n++
		}
	}
	m.mu.Unlock()
	if n > 0 {
		m.broadcast()
	}
	return n
}

// Resume lifts a pause and tries again at once. The Steam login calls it when
// a session has been established.
func (m *Manager) Resume() {
	m.mu.Lock()
	was := m.paused != ""
	m.resumeLocked()
	m.mu.Unlock()
	if was {
		m.broadcast()
	}
	m.kick()
}

// Restore reads the stored queue after a start of Ideal: what was waiting or
// cut off mid-download is queued again, what had failed is shown as failed.
func (m *Manager) Restore() {
	stored, err := database.ListQueuedDownloads()
	if err != nil {
		log.Printf("[QUEUE] could not read the stored queue: %v", err)
		return
	}
	if len(stored) == 0 {
		return
	}
	m.mu.Lock()
	waiting, failed := 0, 0
	for _, s := range stored {
		if m.findLocked(s.ModID) != nil {
			continue
		}
		it := &Item{ID: s.ModID, WorkshopID: s.WorkshopID, Name: s.Name, Attempts: s.Attempts}
		switch {
		case s.Status == StatusError:
			it.Status, it.Message = StatusError, s.LastError
			failed++
		case s.Status == StatusRetrying && s.NextAttemptAt.After(time.Now()):
			next := s.NextAttemptAt
			it.Status, it.Message, it.NextAttemptAt = StatusRetrying, s.LastError, &next
			waiting++
		default:
			it.Status, it.Message = StatusQueued, "Waiting"
			waiting++
		}
		m.items = append(m.items, it)
	}
	m.mu.Unlock()
	log.Printf("[QUEUE] restored the download queue: %d waiting, %d failed", waiting, failed)
	m.broadcast()
	m.kick()
}

// --- the scheduler --------------------------------------------------------

func (m *Manager) loop() {
	for {
		wait := m.dispatch()
		var timer *time.Timer
		var due <-chan time.Time
		if wait > 0 {
			timer = time.NewTimer(wait)
			due = timer.C
		}
		select {
		case <-m.ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case <-m.wake:
		case <-due:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

// dispatch starts what can be started now and returns how long to wait for
// the next thing that happens by the clock (0: nothing is scheduled).
func (m *Manager) dispatch() time.Duration {
	cfg, cfgErr := m.env.config()
	now := time.Now()
	changed := false

	m.mu.Lock()
	var announce func()
	var next time.Time
	soonest := func(t time.Time) {
		if next.IsZero() || t.Before(next) {
			next = t
		}
	}

	if m.paused != "" && !m.pausedUntil.IsZero() {
		if now.Before(m.pausedUntil) {
			soonest(m.pausedUntil)
		} else {
			m.paused, m.pausedUntil = "", time.Time{}
			changed = true
		}
	}

	limit := 1
	if cfg != nil && cfg.Downloader == depot.DownloaderGoSteam {
		limit = cfg.MaxConcurrentDownloads
		if limit <= 0 {
			limit = 4
		}
	}

	anyPending := false
	for _, it := range m.items {
		if !it.pending() {
			continue
		}
		anyPending = true
		if it.Status == StatusDownloading {
			continue
		}
		if it.Status == StatusRetrying && it.NextAttemptAt != nil && now.Before(*it.NextAttemptAt) {
			soonest(*it.NextAttemptAt)
			continue
		}
		if m.paused != "" || m.running >= limit {
			continue
		}
		if cfgErr != nil || cfg == nil {
			announce = m.stallLocked(&stallError{reason: "Steam credentials are not configured in Settings", cause: cfgErr}, now)
			soonest(m.pausedUntil)
			changed = true
			continue
		}
		ctx, cancel := context.WithCancel(m.ctx)
		it.Status = StatusDownloading
		it.Message = "Starting..."
		it.Percentage = 0
		it.FileName = ""
		it.NextAttemptAt = nil
		it.cancel = cancel
		it.cancelled = false
		m.running++
		changed = true
		m.workers.Add(1)
		go func() {
			defer m.workers.Done()
			m.run(ctx, it, cfg)
		}()
	}

	if anyPending {
		m.clearAt = time.Time{}
	} else if m.hasStatusLocked(StatusDone) {
		// Let the page show "finished" for a moment, then tidy up.
		if m.clearAt.IsZero() {
			m.clearAt = now.Add(m.doneLinger)
		}
		if now.Before(m.clearAt) {
			soonest(m.clearAt)
		} else {
			m.dropFinishedLocked(true)
			m.clearAt = time.Time{}
			changed = true
		}
	}
	m.mu.Unlock()

	if announce != nil {
		announce()
	}
	if changed {
		m.broadcast()
	}
	if next.IsZero() {
		return 0
	}
	if d := time.Until(next); d > 0 {
		return d
	}
	return time.Millisecond
}

// run downloads one mod and records how it ended.
func (m *Manager) run(ctx context.Context, it *Item, cfg *database.Config) {
	err := m.download(ctx, it, cfg)
	m.finish(it, err)
}

func (m *Manager) download(ctx context.Context, it *Item, cfg *database.Config) error {
	gen, err := m.env.prepare(it.ID, it.WorkshopID)
	if err != nil {
		return fmt.Errorf("could not prepare the mod's folder: %w", err)
	}
	m.mu.Lock()
	it.generation = gen
	view := *it
	m.mu.Unlock()

	if err := m.env.fetch(ctx, cfg, view, func(u depot.ProgressUpdate) { m.progress(it, u) }); err != nil {
		m.env.abort(it.ID, it.WorkshopID, gen)
		return err
	}
	if err := m.env.finalize(it.ID, it.WorkshopID, gen); err != nil {
		m.env.abort(it.ID, it.WorkshopID, gen)
		return fmt.Errorf("could not put the download in place: %w", err)
	}
	m.env.downloaded(it.ID)
	return nil
}

// progress takes over what a running download reports. Snapshots go out at
// most a few times a second: several mods report ten times a second each, and
// every snapshot carries the whole list.
func (m *Manager) progress(it *Item, u depot.ProgressUpdate) {
	m.mu.Lock()
	if it.Status != StatusDownloading || it.cancelled {
		m.mu.Unlock()
		return
	}
	if u.Message != "" {
		it.Message = u.Message
	}
	if u.Percentage > 0 {
		it.Percentage = u.Percentage
	}
	if u.FileName != "" {
		it.FileName = u.FileName
	}
	now := time.Now()
	send := now.Sub(m.lastProgress) >= 200*time.Millisecond
	if send {
		m.lastProgress = now
	}
	m.mu.Unlock()
	if send {
		m.broadcast()
	}
}

// finish records the outcome of one try.
func (m *Manager) finish(it *Item, err error) {
	now := time.Now()
	var stall *stallError
	// What goes to the problems inbox is sent once the lock is released: it
	// writes to the database, and every snapshot waits for this lock.
	var announce func()

	m.mu.Lock()
	m.running--
	if it.cancel != nil {
		it.cancel()
		it.cancel = nil
	}
	it.FileName = ""

	switch {
	case err == nil:
		it.Status, it.Percentage, it.Message = StatusDone, 100, "Download complete"
		it.Attempts, it.NextAttemptAt = 0, nil
		m.forgetLocked(it.ID)
		// A download that went through shows that whatever held the queue
		// up is over.
		m.stalls = 0
		m.resumeLocked()
		m.noSpaceTold = false
		modID := it.ID
		announce = func() {
			problems.Resolve(problems.KindDownloadFailed, problems.SubjectMod, modID)
			problems.Resolve(problems.KindDownloadFailed, problems.SubjectDownloads, 0)
			problems.Resolve(problems.KindNoSpace, problems.SubjectDownloads, 0)
		}

	case it.cancelled:
		log.Printf("[QUEUE] download of %s cancelled", it.Name)
		m.removeLocked(it)
		m.forgetLocked(it.ID)

	case m.ctx.Err() != nil:
		// Ideal is stopping. The mod stays stored as queued and is taken up
		// again by Restore.
		it.Status, it.Message = StatusQueued, "Waiting"

	case errors.As(err, &stall):
		if m.paused == "" {
			log.Printf("[QUEUE] downloads paused: %v", err)
		}
		it.Status, it.Percentage = StatusQueued, 0
		it.Message = "Waiting: " + stall.reason
		announce = m.stallLocked(stall, now)

	case errors.Is(err, diskinfo.ErrNoSpace):
		// Trying again changes nothing until someone has made room, and every
		// mod that does not fit would say the same. The mod is shown as
		// failed with the numbers; the inbox is told once.
		it.Attempts++
		it.Status, it.NextAttemptAt = StatusError, nil
		it.Message = "Not downloaded: " + err.Error()
		log.Printf("[QUEUE] %s (%s) not downloaded: %v", it.Name, it.WorkshopID, err)
		m.storeLocked(it)
		if !m.noSpaceTold {
			m.noSpaceTold = true
			report := problems.Report{
				Kind:        problems.KindNoSpace,
				Severity:    problems.SeverityWarning,
				SubjectType: problems.SubjectDownloads,
				Title:       "Downloads stopped: the disk is too full",
				Detail: fmt.Sprintf("%s was not downloaded: %s. Other mods that do not fit are listed in the download queue and not reported one by one. Free some space, or lower the space to keep free under Settings, then retry them.",
					it.Name, err.Error()),
			}
			announce = func() { problems.Raise(report) }
		}

	default:
		it.Attempts++
		final := errors.Is(err, depot.ErrPermanent) || it.Attempts > len(m.retryAfter)
		msg := "Download failed: " + err.Error()
		if final {
			log.Printf("[QUEUE] download of %s (%s) failed for good after %d attempt(s): %v", it.Name, it.WorkshopID, it.Attempts, err)
			it.Status, it.Message, it.NextAttemptAt = StatusError, msg, nil
			m.storeLocked(it)
			report := problems.Report{
				Kind:        problems.KindDownloadFailed,
				SubjectType: problems.SubjectMod,
				SubjectID:   it.ID,
				SubjectName: it.Name,
				Title:       "Mod download failed",
				Detail:      msg,
			}
			announce = func() { problems.Raise(report) }
		} else {
			next := now.Add(m.retryAfter[it.Attempts-1])
			log.Printf("[QUEUE] download of %s (%s) failed, attempt %d, next try at %s: %v",
				it.Name, it.WorkshopID, it.Attempts, next.Format("15:04:05"), err)
			it.Status, it.Message, it.NextAttemptAt = StatusRetrying, msg, &next
			m.storeLocked(it)
		}
	}
	m.mu.Unlock()

	if announce != nil {
		announce()
	}
	m.broadcast()
	m.kick()
}

// stallLocked pauses the queue for a reason every download shares. The queue
// then tries again by itself after a growing wait, and at once when someone
// logs in to Steam, queues or retries. The first pause of a row is announced,
// and any that needs a Steam login: the function returned does that, and is to
// be called without the lock.
func (m *Manager) stallLocked(stall *stallError, now time.Time) (announce func()) {
	if m.paused != "" {
		return nil
	}
	m.paused = stall.reason
	wait := m.stallAfter[min(m.stalls, len(m.stallAfter)-1)]
	m.pausedUntil = now.Add(wait)
	m.stalls++
	// Steam being unavailable passes by itself; a login that is needed does not,
	// so it is also announced when it only turns up later in the row. The inbox
	// tells it once for as long as it lasts.
	loginNeeded := errors.Is(stall.cause, steam.ErrLoginRequired)
	if m.stalls > 1 && !loginNeeded {
		return nil
	}

	waiting := 0
	for _, it := range m.items {
		if it.pending() {
			waiting++
		}
	}
	report := problems.Report{
		Kind:        problems.KindDownloadFailed,
		SubjectType: problems.SubjectDownloads,
		Title:       "Mod downloads are paused",
		Detail:      fmt.Sprintf("%s. %d mod download(s) are waiting.", stall.reason, waiting),
	}
	if loginNeeded {
		report.Kind, report.SubjectType, report.Title = problems.KindSteamLogin, problems.SubjectSteam, "Steam login needed"
	}
	return func() { problems.Raise(report) }
}

func (m *Manager) resumeLocked() {
	m.paused, m.pausedUntil = "", time.Time{}
}

// --- the list ---------------------------------------------------------------

func (m *Manager) findLocked(modID int) *Item {
	for _, it := range m.items {
		if it.ID == modID {
			return it
		}
	}
	return nil
}

func (m *Manager) removeLocked(target *Item) {
	for i, it := range m.items {
		if it == target {
			m.items = append(m.items[:i], m.items[i+1:]...)
			return
		}
	}
}

func (m *Manager) hasStatusLocked(status string) bool {
	for _, it := range m.items {
		if it.Status == status {
			return true
		}
	}
	return false
}

// dropFinishedLocked removes the items that finished well. With force false it
// does so only while nothing is in progress.
func (m *Manager) dropFinishedLocked(force bool) {
	if !force {
		for _, it := range m.items {
			if it.pending() {
				return
			}
		}
	}
	kept := m.items[:0]
	for _, it := range m.items {
		if it.Status != StatusDone {
			kept = append(kept, it)
		}
	}
	for i := len(kept); i < len(m.items); i++ {
		m.items[i] = nil
	}
	m.items = kept
}

func (m *Manager) storeLocked(it *Item) {
	q := database.QueuedDownload{ModID: it.ID, Status: it.Status, Attempts: it.Attempts}
	if it.Status == StatusError || it.Status == StatusRetrying {
		q.LastError = it.Message
	}
	if it.NextAttemptAt != nil {
		q.NextAttemptAt = *it.NextAttemptAt
	}
	if err := database.SaveQueuedDownload(q); err != nil {
		log.Printf("[QUEUE] could not store the state of %s: %v", it.Name, err)
	}
}

func (m *Manager) forgetLocked(modID int) {
	if err := database.DeleteQueuedDownload(modID); err != nil {
		log.Printf("[QUEUE] could not remove mod %d from the stored queue: %v", modID, err)
	}
}

// --- snapshots ------------------------------------------------------------

// Snapshot returns the current queue state.
func (m *Manager) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	snap := Snapshot{Items: make([]Item, 0, len(m.items)), Total: len(m.items), Paused: m.paused}
	for _, it := range m.items {
		view := *it
		view.cancel = nil
		snap.Items = append(snap.Items, view)
		switch {
		case it.pending():
			snap.Processing = true
			if it.Status == StatusDownloading && snap.Active == 0 {
				snap.Active = it.ID
			}
		case it.Status == StatusError:
			snap.Failed++
			snap.Done++
		default:
			snap.Done++
		}
	}
	if !snap.Processing {
		// A pause only means something while there is work it holds up.
		snap.Paused = ""
	}
	return snap
}

// Subscribe registers a new subscriber and immediately delivers the current
// snapshot. The returned channel is closed by Unsubscribe.
func (m *Manager) Subscribe() chan Snapshot {
	ch := make(chan Snapshot, 4)
	m.subMu.Lock()
	m.subs[ch] = struct{}{}
	m.subMu.Unlock()
	ch <- m.Snapshot()
	return ch
}

// Unsubscribe removes and closes a subscriber channel.
func (m *Manager) Unsubscribe(ch chan Snapshot) {
	m.subMu.Lock()
	if _, ok := m.subs[ch]; ok {
		delete(m.subs, ch)
		close(ch)
	}
	m.subMu.Unlock()
}

func (m *Manager) broadcast() {
	snap := m.Snapshot()
	m.subMu.Lock()
	defer m.subMu.Unlock()
	for ch := range m.subs {
		// Snapshots are full-state, so if a subscriber is behind we drop the
		// stale value and deliver the latest.
		select {
		case ch <- snap:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- snap:
			default:
			}
		}
	}
}
