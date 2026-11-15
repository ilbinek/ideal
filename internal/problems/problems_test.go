package problems

import (
	"sync"
	"testing"
	"time"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/notify"
)

// setup gives each test its own database and captures what would go to Discord.
func setup(t *testing.T) *[]notify.Message {
	t.Helper()
	t.Setenv("IDEAL_DATA_DIR", t.TempDir())
	if err := database.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	var mu sync.Mutex
	sent := &[]notify.Message{}
	prevSend, prevNow := send, now
	send = func(m notify.Message) {
		mu.Lock()
		defer mu.Unlock()
		*sent = append(*sent, m)
	}
	clock := time.Unix(1_800_000_000, 0)
	now = func() time.Time { clock = clock.Add(time.Second); return clock }
	t.Cleanup(func() { send, now = prevSend, prevNow })

	lowDisk.mu.Lock()
	lowDisk.known, lowDisk.raised = false, false
	lowDisk.mu.Unlock()
	return sent
}

func open(t *testing.T) []database.Problem {
	t.Helper()
	list, err := database.ListProblems(false, 0)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func crash(detail string) Report {
	return Report{
		Kind: KindCrash, SubjectType: SubjectServer, SubjectID: 7, SubjectName: "Main",
		Title: "Server exited unexpectedly", Detail: detail,
	}
}

func TestRepeatedEventFoldsIntoOneRowButIsAnnouncedEachTime(t *testing.T) {
	sent := setup(t)
	Raise(crash("first"))
	Raise(crash("second"))

	list := open(t)
	if len(list) != 1 {
		t.Fatalf("want one open problem, got %d", len(list))
	}
	p := list[0]
	if p.Count != 2 || p.Detail != "second" || p.FirstAt >= p.LastAt {
		t.Fatalf("repeat should refresh the row: %+v", p)
	}
	if len(*sent) != 2 {
		t.Fatalf("each crash is announced, got %d notices", len(*sent))
	}
	if (*sent)[0].SubjectLabel != "Server" || (*sent)[0].Subject != "Main" {
		t.Fatalf("notice names the server: %+v", (*sent)[0])
	}
}

func TestRepeatedEventShowsUpAgainAfterBeingAcknowledged(t *testing.T) {
	setup(t)
	Raise(crash("first"))
	id := open(t)[0].ID
	if err := Ack(id, "Admin"); err != nil {
		t.Fatal(err)
	}
	if p := open(t)[0]; p.AckedAt == 0 || p.AckedBy != "Admin" {
		t.Fatalf("not acknowledged: %+v", p)
	}
	Raise(crash("again"))
	if p := open(t)[0]; p.AckedAt != 0 {
		t.Fatalf("a new crash must not stay hidden behind an old acknowledgement: %+v", p)
	}
}

func TestConditionIsAnnouncedOnceAndStaysAcknowledged(t *testing.T) {
	sent := setup(t)
	login := Report{Kind: KindSteamLogin, SubjectType: SubjectSteam, Title: "Steam login needed", Detail: "expired"}
	Raise(login)
	if err := Ack(open(t)[0].ID, "Admin"); err != nil {
		t.Fatal(err)
	}
	Raise(login)
	Raise(login)

	list := open(t)
	if len(list) != 1 || list[0].Count != 3 {
		t.Fatalf("want one row counted three times, got %+v", list)
	}
	if list[0].AckedAt == 0 {
		t.Fatal("a lasting condition stays acknowledged while it lasts")
	}
	if len(*sent) != 1 {
		t.Fatalf("a condition is announced when it begins, got %d notices", len(*sent))
	}
}

func TestResolveClosesAndANewOccurrenceStartsAFreshRow(t *testing.T) {
	sent := setup(t)
	login := Report{Kind: KindSteamLogin, SubjectType: SubjectSteam, Title: "Steam login needed"}
	Raise(login)
	Resolve(KindSteamLogin, SubjectSteam, 0)
	if len(open(t)) != 0 {
		t.Fatal("resolved problem is still open")
	}
	Raise(login)
	if len(open(t)) != 1 {
		t.Fatal("the condition came back, so it must be open again")
	}
	all, err := database.ListProblems(true, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].ResolvedAt != 0 || all[1].ResolvedBy != BySystem {
		t.Fatalf("history keeps the closed row, open first: %+v", all)
	}
	if len(*sent) != 2 {
		t.Fatalf("a condition that returns is announced again, got %d", len(*sent))
	}
}

func TestProblemsAboutDifferentSubjectsStaySeparate(t *testing.T) {
	setup(t)
	a, b := crash("a"), crash("b")
	b.SubjectID, b.SubjectName = 8, "Second"
	Raise(a)
	Raise(b)
	if len(open(t)) != 2 {
		t.Fatalf("one row per server, got %d", len(open(t)))
	}
	Forget(SubjectServer, 7)
	list := open(t)
	if len(list) != 1 || list[0].SubjectID != 8 {
		t.Fatalf("deleting a server clears only its problems: %+v", list)
	}
}

func TestDismissClosesByHandAndPruneDropsOldHistory(t *testing.T) {
	setup(t)
	Raise(crash("x"))
	id := open(t)[0].ID
	if err := Dismiss(id, "Admin"); err != nil {
		t.Fatal(err)
	}
	p, err := database.GetProblem(id)
	if err != nil || p.ResolvedAt == 0 || p.ResolvedBy != "Admin" {
		t.Fatalf("dismissed problem: %+v, %v", p, err)
	}

	Prune()
	if _, err := database.GetProblem(id); err != nil {
		t.Fatalf("a freshly resolved problem stays in the history: %v", err)
	}
	real := now
	now = func() time.Time { return real().Add(keepResolved + time.Hour) }
	Prune()
	if _, err := database.GetProblem(id); err != database.ErrProblemNotFound {
		t.Fatalf("old history should be pruned, got %v", err)
	}
}

func TestSubscribersHearAboutChanges(t *testing.T) {
	setup(t)
	ch := Subscribe()
	defer Unsubscribe(ch)
	Raise(crash("x"))
	Raise(crash("y")) // a second change while the first is unread must not block
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("no change signal")
	}
}

func TestLowDiskRaisesOnceAndClearsWithAMargin(t *testing.T) {
	sent := setup(t)
	if err := database.SaveMonitorSettings(database.MonitorSettings{LowDiskWarnGB: 10}); err != nil {
		t.Fatal(err)
	}
	free := uint64(50 * gib)
	prev := freeSpace
	freeSpace = func(string) (uint64, uint64, error) { return free, 500 * gib, nil }
	t.Cleanup(func() { freeSpace = prev })

	checkDisk()
	if len(open(t)) != 0 {
		t.Fatal("plenty of space, no problem expected")
	}

	free = 4 * gib
	checkDisk()
	checkDisk()
	list := open(t)
	if len(list) != 1 || list[0].Kind != KindLowDisk || list[0].Severity != SeverityWarning || list[0].Count != 1 {
		t.Fatalf("want one low-disk warning raised once: %+v", list)
	}
	if len(*sent) != 1 || !(*sent)[0].Warning {
		t.Fatalf("want one warning notice: %+v", *sent)
	}

	free = 10*gib + gib/2 // above the threshold, inside the margin
	checkDisk()
	if len(open(t)) != 1 {
		t.Fatal("just above the threshold must not clear it yet")
	}

	free = 12 * gib
	checkDisk()
	if len(open(t)) != 0 {
		t.Fatal("comfortably above the threshold should clear it")
	}
}

func TestLowDiskCheckCanBeTurnedOff(t *testing.T) {
	setup(t)
	prev := freeSpace
	freeSpace = func(string) (uint64, uint64, error) { return 1 * gib, 500 * gib, nil }
	t.Cleanup(func() { freeSpace = prev })

	checkDisk() // default threshold is 10 GB
	if len(open(t)) != 1 {
		t.Fatal("expected the default threshold to raise it")
	}
	if err := database.SaveMonitorSettings(database.MonitorSettings{LowDiskWarnGB: 0}); err != nil {
		t.Fatal(err)
	}
	RecheckDisk()
	if len(open(t)) != 0 {
		t.Fatal("turning the check off closes the problem")
	}
}

// A problem that is for the inbox only is stored like any other but not
// announced, and a check that repeats does not count it again.
func TestInboxOnlyAndRaiseOnce(t *testing.T) {
	sent := setup(t)
	r := Report{Kind: KindWeakAdminPassword, Severity: SeverityWarning, SubjectType: SubjectServer, SubjectID: 3, SubjectName: "Main", Title: "Default password", InboxOnly: true}
	RaiseOnce(r)
	RaiseOnce(r)
	if list := open(t); len(list) != 1 || list[0].Count != 1 {
		t.Fatalf("open: %+v", list)
	}
	if len(*sent) != 0 {
		t.Errorf("announced although it is for the inbox only: %+v", *sent)
	}
	Resolve(KindWeakAdminPassword, SubjectServer, 3)
	if list := open(t); len(list) != 0 {
		t.Fatalf("not resolved: %+v", list)
	}
	RaiseOnce(r)
	if list := open(t); len(list) != 1 {
		t.Errorf("not raised again after it was resolved: %+v", list)
	}
}
