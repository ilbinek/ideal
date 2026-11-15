package applog

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func texts(lines []Line) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l.Text
	}
	return out
}

func TestLinesAreNumberedAndReadFromACursor(t *testing.T) {
	l := New()
	w := l.Tee(&bytes.Buffer{})
	fmt.Fprint(w, "one\ntwo\r\nthr")
	fmt.Fprint(w, "ee\n") // a line may arrive in pieces

	lines, latest := l.Lines(0, 0)
	if got := texts(lines); strings.Join(got, "|") != "one|two|three" || latest != 3 {
		t.Fatalf("got %q, latest %d", got, latest)
	}
	if lines[0].Seq != 1 || lines[2].Seq != 3 {
		t.Fatalf("sequence numbers: %+v", lines)
	}

	fmt.Fprint(w, "four\nfive\n")
	lines, latest = l.Lines(3, 0)
	if got := texts(lines); strings.Join(got, "|") != "four|five" || latest != 5 {
		t.Fatalf("after 3: got %q, latest %d", got, latest)
	}
	if lines, _ := l.Lines(5, 0); len(lines) != 0 {
		t.Fatalf("nothing new expected, got %q", texts(lines))
	}

	// A first read with a limit gets the newest lines; a follow-up read gets the
	// next ones in order.
	if got := texts(first(l.Lines(0, 2))); strings.Join(got, "|") != "four|five" {
		t.Fatalf("first read with a limit: %q", got)
	}
	if got := texts(first(l.Lines(1, 2))); strings.Join(got, "|") != "two|three" {
		t.Fatalf("follow-up read with a limit: %q", got)
	}
}

func first(lines []Line, _ int64) []Line { return lines }

func TestOnlyTheMostRecentLinesAreKeptInMemory(t *testing.T) {
	l := New()
	w := l.Tee(&bytes.Buffer{})
	for i := 1; i <= ringLines+10; i++ {
		fmt.Fprintf(w, "line %d\n", i)
	}
	lines, latest := l.Lines(0, 0)
	if len(lines) != ringLines || latest != int64(ringLines+10) {
		t.Fatalf("kept %d lines, latest %d", len(lines), latest)
	}
	if lines[0].Text != "line 11" || lines[len(lines)-1].Text != fmt.Sprintf("line %d", ringLines+10) {
		t.Fatalf("kept %q .. %q", lines[0].Text, lines[len(lines)-1].Text)
	}
	// A reader that fell behind what memory holds gets what is still there.
	if lines, _ := l.Lines(3, 5); len(lines) != 5 || lines[0].Seq != 11 {
		t.Fatalf("reader that fell behind: %+v", lines)
	}
}

func TestOutputStillReachesTheConsole(t *testing.T) {
	l := New()
	var console bytes.Buffer
	fmt.Fprint(l.Tee(&console), "[SERVER] started\n")
	if console.String() != "[SERVER] started\n" {
		t.Fatalf("console got %q", console.String())
	}
}

// openIn gives a test a log that writes into dir and lets go of its file at the
// end, so the folder can be removed.
func openIn(t *testing.T, dir string) *Log {
	t.Helper()
	l := New()
	if err := l.OpenFile(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	return l
}

func TestSecretsAreRemovedEverywhere(t *testing.T) {
	dir := t.TempDir()
	l := openIn(t, dir)
	l.SetSecrets("hunter2-steam", "0123456789ABCDEF0123456789ABCDEF", "abc", "")
	var console bytes.Buffer
	w := l.Tee(&console)

	leaks := []string{
		"hunter2-steam",                    // a registered value, wherever it turns up
		"0123456789ABCDEF0123456789ABCDEF", // the registered API key
		"FEDCBA9876543210FEDCBA9876543210", // an API key nobody registered
		"tokEn-xyz_123",                    // a webhook token
		"s3cretJoin",                       // a join password on a command line
		"steamPass99",                      // steamcmd +login user password
		"topsecretvalue",                   // "password": "..."
	}
	fmt.Fprint(w, `[DEPOT] running steamcmd +login alice steamPass99 +quit`+"\n")
	fmt.Fprint(w, `Get "https://api.steampowered.com/x/?key=FEDCBA9876543210FEDCBA9876543210&id=1": timeout`+"\n")
	fmt.Fprint(w, `Get "https://api.steampowered.com/x/?id=1&key=0123456789ABCDEF0123456789ABCDEF": timeout`+"\n")
	fmt.Fprint(w, `Post "https://discord.com/api/v10/webhooks/1234567890/tokEn-xyz_123": EOF`+"\n")
	fmt.Fprint(w, `[HC] launching -client -password=s3cretJoin -name=hc1`+"\n")
	fmt.Fprint(w, `settings saved {"username":"alice","password":"topsecretvalue"}`+"\n")
	fmt.Fprint(w, `login failed for alice with hunter2-steam`+"\n")
	fmt.Fprint(w, `[SERVER] abc is short enough to be an ordinary word`+"\n")

	file, err := os.ReadFile(filepath.Join(dir, fileName))
	if err != nil {
		t.Fatal(err)
	}
	memory := strings.Join(texts(first(l.Lines(0, 0))), "\n")
	for name, text := range map[string]string{"console": console.String(), "file": string(file), "memory": memory} {
		for _, leak := range leaks {
			if strings.Contains(text, leak) {
				t.Errorf("%s still contains %q", name, leak)
			}
		}
		// What is not secret stays readable.
		for _, keep := range []string{"alice", "webhooks/1234567890/", "-name=hc1", "timeout", "abc is short"} {
			if !strings.Contains(text, keep) {
				t.Errorf("%s lost %q", name, keep)
			}
		}
	}
}

func TestLogFileRotates(t *testing.T) {
	dir := t.TempDir()
	l := openIn(t, dir)
	l.maxSize = 200
	w := l.Tee(&bytes.Buffer{})
	line := strings.Repeat("x", 49) + "\n" // 50 bytes
	for range 4 * (keepFiles + 3) {
		fmt.Fprint(w, line)
	}

	files := l.Files()
	if len(files) != keepFiles+1 {
		t.Fatalf("want the current file and %d old ones, got %d: %v", keepFiles, len(files), files)
	}
	if filepath.Base(files[len(files)-1]) != fileName || filepath.Base(files[0]) != rotatedName(keepFiles) {
		t.Fatalf("oldest first, current last: %v", files)
	}
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > 200 {
			t.Errorf("%s grew to %d bytes past the limit", filepath.Base(f), info.Size())
		}
		if !strings.HasSuffix(f, ".log") {
			t.Errorf("%s must end in .log so one ignore pattern covers it", filepath.Base(f))
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != keepFiles+1 {
		t.Fatalf("older files should be deleted, folder has %d entries", len(entries))
	}
}

func TestAnExistingLogFileIsAppendedTo(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, fileName), []byte("from the last run\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l := openIn(t, dir)
	fmt.Fprint(l.Tee(&bytes.Buffer{}), "from this run\n")
	got, _ := os.ReadFile(filepath.Join(dir, fileName))
	if string(got) != "from the last run\nfrom this run\n" {
		t.Fatalf("got %q", got)
	}
}
