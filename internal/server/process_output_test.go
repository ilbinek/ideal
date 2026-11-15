package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary stand in for a game server: started with
// IDEAL_TEST_CHILD set, it prints as a server would and exits.
func TestMain(m *testing.M) {
	switch os.Getenv("IDEAL_TEST_CHILD") {
	case "chatty":
		// Identical lines on both streams, spread over time, then a set exit code.
		for i := 0; i < 20; i++ {
			fmt.Fprintln(os.Stdout, "Error in expression")
			fmt.Fprintln(os.Stderr, "Error in expression")
			time.Sleep(20 * time.Millisecond)
		}
		fmt.Fprintln(os.Stdout, "last line")
		os.Exit(7)
	}
	os.Exit(m.Run())
}

// A server must keep its log when Ideal lets go of the file: it writes with its
// own handle, not through a pipe that Ideal copies from.
func TestProcessWritesItsLogWithoutIdeal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.log")
	file, err := openSessionLog(path)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("IDEAL_TEST_CHILD", "chatty")
	proc, err := startProcess(os.Args[0], nil, "", file, nil)
	if err != nil {
		file.Close()
		t.Fatal(err)
	}
	// From here on Ideal holds nothing of the log, as after launchServer.
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	if !proc.wait(30 * time.Second) {
		_ = stopProcess(proc.pid)
		t.Fatal("child did not exit")
	}
	if code, ok := proc.exitCode(); !ok || code != 7 {
		t.Fatalf("exit code %d (known: %v), want 7", code, ok)
	}
	if sig := proc.exitSignal(); sig != "" {
		t.Fatalf("a normal exit has no signal, got %q", sig)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	// Every repeated line is there: nothing filters "duplicates" any more.
	if got := strings.Count(text, "Error in expression\n"); got != 40 {
		t.Fatalf("want all 40 repeated lines in the log, got %d", got)
	}
	if !strings.HasSuffix(text, "last line\n") {
		t.Fatalf("output written after Ideal closed the file is missing; log ends with %q", tail(text, 60))
	}
}

// With no log file the process still runs; what it prints is discarded.
func TestProcessWithoutALogFile(t *testing.T) {
	t.Setenv("IDEAL_TEST_CHILD", "chatty")
	proc, err := startProcess(os.Args[0], nil, "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !proc.wait(30 * time.Second) {
		_ = stopProcess(proc.pid)
		t.Fatal("child did not exit")
	}
	if code, ok := proc.exitCode(); !ok || code != 7 {
		t.Fatalf("exit code %d (known: %v), want 7", code, ok)
	}
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}
