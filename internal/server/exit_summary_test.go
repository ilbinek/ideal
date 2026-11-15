package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDescribeExit(t *testing.T) {
	cases := []struct {
		name    string
		goos    string
		code    int
		hasCode bool
		signal  string
		want    string
	}{
		{"signal with a known meaning", "linux", -1, true, "SIGSEGV", "killed by SIGSEGV (invalid memory access)"},
		{"signal without one", "linux", -1, true, "SIGUSR1", "killed by SIGUSR1"},
		{"out of memory killer", "linux", -1, true, "SIGKILL", "killed by SIGKILL (killed outright, often by the system running out of memory)"},
		{"clean exit", "linux", 0, true, "", "exit code 0: it shut down by itself"},
		{"plain code", "linux", 3, true, "", "exit code 3"},
		{"container reporting a signal", "linux", 139, true, "", "exit code 139: killed by SIGSEGV (invalid memory access)"},
		{"128 plus an unknown signal", "linux", 200, true, "", "exit code 200"},
		{"windows access violation", "windows", int(uint32(0xC0000005)), true, "", "exit code 0xC0000005 (access violation)"},
		{"windows unknown status", "windows", int(uint32(0xC0001234)), true, "", "exit code 0xC0001234"},
		{"windows ended from outside", "windows", int(uint32(0xFFFFFFFF)), true, "", "exit code 0xFFFFFFFF (ended from outside by another program)"},
		{"windows plain code", "windows", 1, true, "", "exit code 1"},
		{"windows 139 is not a signal", "windows", 139, true, "", "exit code 139"},
		{"adopted process", "linux", 0, false, "", "how it ended is not known: Ideal could not read its exit code"},
	}
	for _, c := range cases {
		if got := describeExit(c.goos, c.code, c.hasCode, c.signal); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestLastLinesKeepsTheEndAndCleansUp(t *testing.T) {
	var b strings.Builder
	b.WriteString("\xEF\xBB\xBF")
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&b, "line %d\r\n", i)
		if i%10 == 0 {
			b.WriteString("   \r\n") // blank lines are dropped
		}
	}
	b.WriteString(strings.Repeat("x", 1000) + "\n")

	lines := lastLines(b.String(), 5, 50)
	if len(lines) != 5 {
		t.Fatalf("want 5 lines, got %d: %q", len(lines), lines)
	}
	if lines[0] != "line 57" || lines[3] != "line 60" {
		t.Fatalf("wrong lines kept: %q", lines)
	}
	if n := len([]rune(lines[4])); n != 50 || !strings.HasSuffix(lines[4], "…") {
		t.Fatalf("long line should be cut to 50 with a mark, got %d: %q", n, lines[4])
	}

	if got := lastLines("\xEF\xBB\xBFfirst\n", 5, 50); len(got) != 1 || got[0] != "first" {
		t.Fatalf("byte order mark should be dropped: %q", got)
	}
}

func TestExitLogTailUsesTheFirstLogWithContent(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.rpt")
	session := filepath.Join(dir, "session.log")
	if err := os.WriteFile(empty, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(session, []byte("starting\nError in expression\n"), 0644); err != nil {
		t.Fatal(err)
	}

	file, lines := exitLogTail("", filepath.Join(dir, "missing.rpt"), empty, session)
	if file != "session.log" || len(lines) != 2 || lines[1] != "Error in expression" {
		t.Fatalf("got %q %q", file, lines)
	}

	if file, lines := exitLogTail(empty); file != "" || lines != nil {
		t.Fatalf("nothing to show: got %q %q", file, lines)
	}
}

func TestFindCrashDumpsOnlyListsThisRunsDumps(t *testing.T) {
	dir := t.TempDir()
	started := time.Now().Add(-time.Hour)
	write := func(name string, mod time.Time) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	write("arma3server_x64_2026-11-15.mdmp", time.Now())
	write("arma3server_x64_2026-11-15.bidmp", time.Now())
	write("core.12345", time.Now())
	write("old_crash.mdmp", started.Add(-24*time.Hour)) // from an earlier run
	write("arma3server.rpt", time.Now())                // not a dump
	if err := os.Mkdir(filepath.Join(dir, "core"), 0755); err != nil {
		t.Fatal(err)
	}

	got := findCrashDumps(started, dir, "", dir, filepath.Join(dir, "nowhere"))
	want := []string{"arma3server_x64_2026-11-15.bidmp", "arma3server_x64_2026-11-15.mdmp", "core.12345"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSummaryDetailAndExcerpt(t *testing.T) {
	var none *ExitSummary
	if none.Detail() != "" || none.Excerpt(100) != "" {
		t.Fatal("a missing summary has nothing to say")
	}

	s := &ExitSummary{Reason: "exit code 1", Dumps: []string{"a.mdmp"}, LogTail: []string{"one", "two", "three"}}
	if got := s.Detail(); got != "exit code 1, 1 crash dump written" {
		t.Fatalf("got %q", got)
	}
	s.Dumps = append(s.Dumps, "b.bidmp")
	if got := s.Detail(); got != "exit code 1, 2 crash dumps written" {
		t.Fatalf("got %q", got)
	}

	// The end of the log is what matters, so a tight budget drops the start.
	if got := s.Excerpt(10); got != "two\nthree" {
		t.Fatalf("got %q", got)
	}
	if got := s.Excerpt(1000); got != "one\ntwo\nthree" {
		t.Fatalf("got %q", got)
	}
}

func TestSummarizeExitOfAProcessIdealDidNotStart(t *testing.T) {
	dir := t.TempDir()
	rpt := filepath.Join(dir, "server.rpt")
	if err := os.WriteFile(rpt, []byte("mission loaded\nshutting down\n"), 0644); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	close(done)
	started := time.Now().Add(-90 * time.Second)

	s := summarizeExit(&managedProc{pid: 1, done: done}, started, time.Now(), []string{rpt}, []string{dir})
	if s.ExitCode != nil || s.Signal != "" {
		t.Fatalf("an adopted process has no exit status: %+v", s)
	}
	if !strings.Contains(s.Reason, "not known") {
		t.Fatalf("reason should say so: %q", s.Reason)
	}
	if s.UptimeSec < 89 || s.UptimeSec > 92 {
		t.Fatalf("uptime %d", s.UptimeSec)
	}
	if s.LogFile != "server.rpt" || len(s.LogTail) != 2 {
		t.Fatalf("log tail: %q %q", s.LogFile, s.LogTail)
	}
}
