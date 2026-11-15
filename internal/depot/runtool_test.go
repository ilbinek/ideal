package depot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestMain lets the test binary play the external tool: started with
// DEPOT_TEST_TOOL set it behaves as that tool and exits.
func TestMain(m *testing.M) {
	switch os.Getenv("DEPOT_TEST_TOOL") {
	case "":
		os.Exit(m.Run())
	case "talk":
		// More on stderr than a pipe holds, before stdout is finished: a
		// reader that takes the streams one after the other never gets here.
		for i := 0; i < 3000; i++ {
			fmt.Fprintln(os.Stderr, "warning", i, strings.Repeat("x", 60))
		}
		fmt.Println("out 1")
		fmt.Println("out 2")
		os.Exit(0)
	case "fail":
		fmt.Println("Connecting to Steam3...")
		fmt.Fprintln(os.Stderr, "Error: InvalidPassword")
		os.Exit(3)
	case "hang":
		fmt.Println("started")
		time.Sleep(time.Minute)
		os.Exit(0)
	case "longline":
		fmt.Println(strings.Repeat("y", 3<<20))
		fmt.Println("after")
		os.Exit(0)
	}
	os.Exit(2)
}

func asTool(t *testing.T, mode string) string {
	t.Helper()
	t.Setenv("DEPOT_TEST_TOOL", mode)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestRunToolReadsBothStreamsToTheEnd(t *testing.T) {
	exe := asTool(t, "talk")
	var mu sync.Mutex
	var inCallback, overlapped bool
	var lines []string
	err := runTool(context.Background(), exe, nil, func(line string) {
		mu.Lock()
		if inCallback {
			overlapped = true
		}
		inCallback = true
		mu.Unlock()
		lines = append(lines, line)
		mu.Lock()
		inCallback = false
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	if overlapped {
		t.Error("onLine was called by two readers at once")
	}
	out, warn := 0, 0
	for _, l := range lines {
		switch {
		case strings.HasPrefix(l, "out "):
			out++
		case strings.HasPrefix(l, "warning "):
			warn++
		}
	}
	if out != 2 || warn != 3000 {
		t.Errorf("got %d stdout and %d stderr lines", out, warn)
	}
}

func TestRunToolReportsFailureWithTheToolsLastWords(t *testing.T) {
	exe := asTool(t, "fail")
	var last lastLine
	var seen []string
	err := runTool(context.Background(), exe, nil, func(line string) {
		seen = append(seen, line)
		last.note(strings.TrimSpace(line))
	})
	if err == nil || errors.Is(err, ErrTool) {
		t.Fatalf("a tool that exits with 3: %v", err)
	}
	sort.Strings(seen)
	if strings.Join(seen, "|") != "Connecting to Steam3...|Error: InvalidPassword" {
		t.Errorf("lines: %q", seen)
	}
	if last.suffix() == "" {
		t.Error("no last line kept for the error message")
	}
}

func TestRunToolCancelKillsTheTool(t *testing.T) {
	exe := asTool(t, "hang")
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{}, 1)
	done := make(chan error, 1)
	begin := time.Now()
	go func() {
		done <- runTool(ctx, exe, nil, func(line string) {
			if line == "started" {
				started <- struct{}{}
			}
		})
	}()
	select {
	case <-started:
	case <-time.After(20 * time.Second):
		t.Fatal("the tool did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("error after cancel: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("runTool did not return after cancel")
	}
	if took := time.Since(begin); took > 30*time.Second {
		t.Errorf("took %s", took)
	}
}

func TestRunToolMissingToolIsATooLProblem(t *testing.T) {
	err := runTool(context.Background(), "no-such-download-tool-here", nil, func(string) {})
	if !errors.Is(err, ErrTool) {
		t.Fatalf("starting a tool that does not exist: %v", err)
	}
}

func TestRunToolSurvivesAnEndlessLine(t *testing.T) {
	exe := asTool(t, "longline")
	done := make(chan error, 1)
	go func() { done <- runTool(context.Background(), exe, nil, func(string) {}) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("a line longer than the buffer stalled the tool")
	}
}

func TestDepotLineProgress(t *testing.T) {
	u, ok := depotLineProgress(" 42.50% mods\\@123\\addons\\file.pbo")
	if !ok || u.Percentage != 42.5 || u.FileName != "file.pbo" && u.FileName != "mods\\@123\\addons\\file.pbo" {
		t.Errorf("percent line: %+v %v", u, ok)
	}
	if u, ok := depotLineProgress("Connecting to Steam3..."); !ok || u.Stage != "connecting" {
		t.Errorf("connect line: %+v", u)
	}
	if _, ok := depotLineProgress("something else entirely"); ok {
		t.Error("an unrelated line was taken for progress")
	}
}

func TestSteamCmdLine(t *testing.T) {
	_, path, _ := steamCmdLine(`Success. Downloaded item 450814997 to "/home/steam/Steam/steamapps/workshop/content/107410/450814997" (1234 bytes)`)
	if path != "/home/steam/Steam/steamapps/workshop/content/107410/450814997" {
		t.Errorf("path: %q", path)
	}
	if _, _, fail := steamCmdLine("ERROR! Download item 450814997 failed (Failure)."); fail == "" {
		t.Error("a failed download line was not recognised")
	}
	if u, _, _ := steamCmdLine("Logging in user 'x' to Steam Public..."); u.Stage != "logging_in" {
		t.Errorf("login line: %+v", u)
	}
}
