package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"arma3modmanager/internal/database"
)

// An unexpected exit is reported with how the process ended and the end of its
// log, both to whoever watches for exits and in the server's history.
func TestUnexpectedExitCarriesASummary(t *testing.T) {
	f := newLifecycleFixture(t)
	logPath := filepath.Join(t.TempDir(), "arma3server.rpt")
	if err := os.WriteFile(logPath, []byte("Mission loaded\r\nError in expression <_x = >\r\n"), 0644); err != nil {
		t.Fatal(err)
	}

	var seen atomic.Pointer[ExitEvent]
	f.m.SetExitObserver(func(ev ExitEvent) {
		seen.Store(&ev)
		f.exits.Add(1)
	})
	f.m.launcher = func(ctx context.Context, id int) (*launchedServer, error) {
		started, err := f.launchOK(ctx, id)
		if err != nil {
			return nil, err
		}
		started.proc.status.Store(&exitStatus{code: 3})
		started.rptPath = logPath
		return started, nil
	}

	if err := f.m.Start(f.id, "alice"); err != nil {
		t.Fatal(err)
	}
	f.exitProcess()
	waitFor(t, "exit event", func() bool { return f.exits.Load() > 0 })

	ev := seen.Load()
	if ev == nil || ev.Summary == nil {
		t.Fatalf("exit event without a summary: %+v", ev)
	}
	s := ev.Summary
	if s.ExitCode == nil || *s.ExitCode != 3 || s.Reason != "exit code 3" {
		t.Fatalf("exit status: %+v", s)
	}
	if s.LogFile != "arma3server.rpt" || len(s.LogTail) != 2 || s.LogTail[1] != "Error in expression <_x = >" {
		t.Fatalf("log tail: %q %q", s.LogFile, s.LogTail)
	}

	events, err := database.ListServerEvents(f.id, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	var exited *database.ServerEvent
	for i := range events {
		if events[i].Kind == database.EventExited {
			exited = &events[i]
		}
	}
	if exited == nil {
		t.Fatalf("no exited entry in %v", f.eventKinds(t))
	}
	if exited.Detail != "exit code 3" {
		t.Fatalf("history line: %q", exited.Detail)
	}
	var stored ExitSummary
	if err := json.Unmarshal([]byte(exited.Data), &stored); err != nil {
		t.Fatalf("history entry should carry the summary as JSON: %v (%q)", err, exited.Data)
	}
	if stored.Reason != s.Reason || len(stored.LogTail) != 2 {
		t.Fatalf("stored summary: %+v", stored)
	}
}

// One failed read of the server's row must not end the watching of a running
// server: its later exit would go unnoticed, and it would show as running forever.
func TestWatcherSurvivesFailedServerLookups(t *testing.T) {
	f := newLifecycleFixture(t)
	var failing atomic.Bool
	var ok, failed atomic.Int32
	f.m.serverLookup = func(id int) (*database.Server, error) {
		if failing.Load() {
			failed.Add(1)
			return nil, errors.New("database is locked")
		}
		ok.Add(1)
		return database.GetServer(id)
	}

	if err := f.m.Start(f.id, "alice"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a first good poll", func() bool { return ok.Load() > 0 })

	failing.Store(true)
	waitFor(t, "several failed polls", func() bool { return failed.Load() >= 3 })
	if !f.tracked() {
		t.Fatal("the watcher let go of a running server after a failed read")
	}

	// It dies while the database is still unreadable; the last known row is enough.
	f.exitProcess()
	waitFor(t, "exit event", func() bool { return f.exits.Load() > 0 })
	failing.Store(false)
	waitFor(t, "status stopped", func() bool { return f.status(t) == database.ServerStatusStopped })
	if f.tracked() {
		t.Fatal("instance still tracked after its exit")
	}
}
