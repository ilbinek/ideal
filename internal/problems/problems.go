// Package problems is the admin's inbox of things that went wrong: failed
// downloads and installs, servers that would not start or died, an expired Steam
// login, a disk running full. Whatever notices a problem reports it here; this
// package stores it, folds repeats together, tells Discord, and tells the open
// pages that the list changed.
//
// It is the only place that sends problem notices to Discord, so every kind of
// problem is announced the same way and none is announced twice.
package problems

import (
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/notify"
)

// Kinds of problem.
const (
	KindDownloadFailed      = "download_failed"
	KindBranchInstallFailed = "branch_install_failed"
	KindStartFailed         = "start_failed"
	KindCrash               = "crash"
	KindGaveUp              = "gave_up"
	KindSteamLogin          = "steam_login"
	KindLowDisk             = "low_disk"
	// KindNoSpace: a download was not started because it would have filled
	// the disk. Raised once for the queue, not once per mod.
	KindNoSpace = "no_space"
	// KindServerFrozen: a mission runs but the game loop has given no sign of
	// life for a while. KindAgentMissing: the server add-on is switched on but
	// has not reported in after the server started. KindWeakAdminPassword: the
	// server's config still has the admin password every old install shared.
	// All three are states of a server and close by themselves.
	KindServerFrozen      = "server_frozen"
	KindAgentMissing      = "agent_missing"
	KindWeakAdminPassword = "weak_admin_password"
)

// What a problem is about. It decides who may see it.
const (
	SubjectServer = "server"
	SubjectMod    = "mod"
	SubjectBranch = "branch"
	SubjectSteam  = "steam" // the Steam login used for downloads
	SubjectHost   = "host"  // the machine Ideal runs on
	// SubjectDownloads is the download queue as a whole, for a failure that is
	// not about one mod.
	SubjectDownloads = "downloads"
)

const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// BySystem is recorded as the one who resolved a problem that went away by itself.
const BySystem = "system"

// keepResolved is how long a resolved problem stays in the history.
const keepResolved = 30 * 24 * time.Hour

// conditions are the kinds that describe a state rather than an event: they stay
// true until something changes, so they are announced once, not at every check,
// and they close by themselves when the state ends.
var conditions = map[string]bool{
	KindSteamLogin:        true,
	KindLowDisk:           true,
	KindServerFrozen:      true,
	KindAgentMissing:      true,
	KindWeakAdminPassword: true,
}

// IsCondition reports whether a kind describes a lasting state.
func IsCondition(kind string) bool { return conditions[kind] }

var subjectLabels = map[string]string{
	SubjectServer: "Server",
	SubjectMod:    "Mod",
	SubjectBranch: "Branch",
}

// Report is one occurrence of a problem.
type Report struct {
	Kind        string
	Severity    string // empty means SeverityError
	SubjectType string
	SubjectID   int
	SubjectName string
	Title       string
	Detail      string
	// Data is kind-specific extra detail, stored as JSON. May be nil.
	Data any
	// Excerpt is a few lines of log to show with the Discord notice. It is not
	// stored on its own; keep what the inbox should show in Data.
	Excerpt string
	// InboxOnly keeps the problem out of Discord. It is for the few problems
	// that name a weakness an outsider could use: a channel is read by more
	// people than the inbox is.
	InboxOnly bool
}

// Seams for tests.
var (
	send = notify.Send
	now  = time.Now
)

func dedupKey(kind, subjectType string, subjectID int) string {
	return fmt.Sprintf("%s:%s:%d", kind, subjectType, subjectID)
}

// Raise records an occurrence of a problem and announces it. It never fails the
// caller: a problem that cannot be stored is logged.
//
// An event (a crash, a failed download) is announced every time it happens. A
// condition (Steam login expired, disk nearly full) is announced when it begins.
func Raise(r Report) {
	if r.Severity == "" {
		r.Severity = SeverityError
	}
	data := ""
	if r.Data != nil {
		if raw, err := json.Marshal(r.Data); err == nil {
			data = string(raw)
		}
	}
	condition := IsCondition(r.Kind)
	_, created, err := database.RecordProblem(database.Problem{
		Kind:        r.Kind,
		Severity:    r.Severity,
		SubjectType: r.SubjectType,
		SubjectID:   r.SubjectID,
		SubjectName: r.SubjectName,
		DedupKey:    dedupKey(r.Kind, r.SubjectType, r.SubjectID),
		Title:       r.Title,
		Detail:      r.Detail,
		Data:        data,
		LastAt:      now().Unix(),
	}, !condition)
	if err != nil {
		log.Printf("[PROBLEMS] could not record %q (%s): %v", r.Title, r.SubjectName, err)
	}
	if (created || !condition) && !r.InboxOnly {
		send(notify.Message{
			Title:        r.Title,
			SubjectLabel: subjectLabels[r.SubjectType],
			Subject:      r.SubjectName,
			Detail:       r.Detail,
			Excerpt:      r.Excerpt,
			Warning:      r.Severity == SeverityWarning,
		})
	}
	if err == nil {
		changed()
	}
}

// RaiseOnce is Raise for a check that runs again and again while a state
// lasts: it does nothing when the problem is open already. Raise itself would
// count every such check as another occurrence.
func RaiseOnce(r Report) {
	if open, err := database.HasOpenProblem(dedupKey(r.Kind, r.SubjectType, r.SubjectID)); err == nil && open {
		return
	}
	Raise(r)
}

// Resolve closes the open problem of this kind about this subject, if any: the
// thing that was wrong has been seen to work again.
func Resolve(kind, subjectType string, subjectID int) {
	ok, err := database.ResolveProblemsByKey(dedupKey(kind, subjectType, subjectID), BySystem, now().Unix())
	if err != nil {
		log.Printf("[PROBLEMS] could not resolve %s for %s %d: %v", kind, subjectType, subjectID, err)
		return
	}
	if ok {
		changed()
	}
}

// Forget closes every open problem about a subject that no longer exists.
func Forget(subjectType string, subjectID int) {
	ok, err := database.ResolveProblemsBySubject(subjectType, subjectID, BySystem, now().Unix())
	if err != nil {
		log.Printf("[PROBLEMS] could not clear problems of %s %d: %v", subjectType, subjectID, err)
		return
	}
	if ok {
		changed()
	}
}

// Ack marks a problem as seen by a person.
func Ack(id int64, by string) error {
	if err := database.AckProblem(id, by, now().Unix()); err != nil {
		return err
	}
	changed()
	return nil
}

// Dismiss closes a problem by hand.
func Dismiss(id int64, by string) error {
	if err := database.DismissProblem(id, by, now().Unix()); err != nil {
		return err
	}
	changed()
	return nil
}

// Prune drops resolved problems that are older than the history window.
func Prune() {
	n, err := database.PruneProblems(now().Add(-keepResolved).Unix())
	if err != nil {
		log.Printf("[PROBLEMS] pruning history: %v", err)
		return
	}
	if n > 0 {
		changed()
	}
}

// --- change notifications ---

var (
	subMu sync.Mutex
	subs  = map[chan struct{}]struct{}{}
)

// Subscribe returns a channel that receives a value whenever the inbox changes.
// A subscriber that is behind gets one pending signal, not a backlog.
func Subscribe() chan struct{} {
	ch := make(chan struct{}, 1)
	subMu.Lock()
	subs[ch] = struct{}{}
	subMu.Unlock()
	return ch
}

// Unsubscribe removes and closes a subscriber channel.
func Unsubscribe(ch chan struct{}) {
	subMu.Lock()
	if _, ok := subs[ch]; ok {
		delete(subs, ch)
		close(ch)
	}
	subMu.Unlock()
}

func changed() {
	subMu.Lock()
	defer subMu.Unlock()
	for ch := range subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
