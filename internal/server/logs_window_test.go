package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeLog(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "server.rpt")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLogWindowsAreCutOnLineBoundaries(t *testing.T) {
	path := writeLog(t, "l1\nl2\nl3\n")
	cases := []struct {
		name          string
		offset, limit int64
		tail          bool
		want          string
		wantOffset    int64
		wantNext      int64
	}{
		{"whole file", 0, 0, false, "l1\nl2\nl3\n", 0, 9},
		{"stops after the last complete line", 0, 4, false, "l1\n", 0, 3},
		{"starts on a boundary", 3, 100, false, "l2\nl3\n", 3, 9},
		{"starts mid-line, skips to the next line", 4, 100, false, "l3\n", 6, 9},
		{"tail", 0, 4, true, "l3\n", 6, 9},
		{"tail larger than the file", 0, 100, true, "l1\nl2\nl3\n", 0, 9},
		{"at the end", 9, 100, false, "", 9, 9},
		{"past the end", 50, 100, false, "", 9, 9},
		{"negative offset", -5, 3, false, "l1\n", 0, 3},
	}
	for _, c := range cases {
		w, err := readLogFile(path, c.offset, c.limit, c.tail)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if w.Content != c.want || w.Offset != c.wantOffset || w.NextOffset != c.wantNext || w.TotalSize != 9 {
			t.Errorf("%s: got %q [%d..%d of %d], want %q [%d..%d]",
				c.name, w.Content, w.Offset, w.NextOffset, w.TotalSize, c.want, c.wantOffset, c.wantNext)
		}
	}
}

// Reading a file window after window must give back exactly the file: no line
// lost, split or repeated where two windows meet.
func TestConsecutiveLogWindowsJoinUp(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&b, "line %d %s\r\n", i, strings.Repeat("x", i%37))
	}
	b.WriteString("last line without a newline")
	want := b.String()
	path := writeLog(t, want)

	for _, limit := range []int64{64, 100, 1000, 1 << 20} {
		var got strings.Builder
		offset := int64(0)
		for i := 0; ; i++ {
			if i > 10000 {
				t.Fatalf("limit %d: no progress", limit)
			}
			w, err := readLogFile(path, offset, limit, false)
			if err != nil {
				t.Fatal(err)
			}
			if w.Offset != offset {
				t.Fatalf("limit %d: window at %d started at %d", limit, offset, w.Offset)
			}
			got.WriteString(w.Content)
			if w.NextOffset >= w.TotalSize {
				break
			}
			if w.NextOffset <= offset {
				t.Fatalf("limit %d: window at %d did not advance", limit, offset)
			}
			offset = w.NextOffset
		}
		if got.String() != want {
			t.Fatalf("limit %d: windows do not add up to the file", limit)
		}
	}

	// Going backwards from the end, as "load earlier" does.
	var pieces []string
	end := int64(len(want))
	w, err := readLogFile(path, 0, 500, true)
	if err != nil {
		t.Fatal(err)
	}
	pieces = append(pieces, w.Content)
	start := w.Offset
	for start > 0 {
		from := start - 500
		if from < 0 {
			from = 0
		}
		w, err := readLogFile(path, from, start-from, false)
		if err != nil {
			t.Fatal(err)
		}
		if w.NextOffset != start {
			t.Fatalf("earlier window [%d..%d] should end where the next begins (%d)", w.Offset, w.NextOffset, start)
		}
		pieces = append([]string{w.Content}, pieces...)
		if w.Offset >= start {
			t.Fatalf("no progress going backwards at %d", start)
		}
		start = w.Offset
	}
	if strings.Join(pieces, "") != want || end == 0 {
		t.Fatal("windows read backwards do not add up to the file")
	}
}

func TestRPTFinderSearchesTheFolderOnlyNowAndThen(t *testing.T) {
	t.Setenv("IDEAL_DATA_DIR", t.TempDir())
	const slug = "main"
	profile := filepath.Join(InstanceDir(slug), "profiles", "Server")
	if err := os.MkdirAll(profile, 0755); err != nil {
		t.Fatal(err)
	}
	clock := time.Unix(1_800_000_000, 0)
	finder := NewRPTFinder(slug)
	finder.now = func() time.Time { return clock }

	if got := finder.Find(""); got != "" {
		t.Fatalf("no RPT yet, got %q", got)
	}

	first := filepath.Join(profile, "arma3server_first.rpt")
	if err := os.WriteFile(first, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	// Still inside the interval: the folder is not searched again.
	clock = clock.Add(rptSearchInterval / 2)
	if got := finder.Find(""); got != "" {
		t.Fatalf("searched again too soon, got %q", got)
	}
	// A path the caller knows is checked directly, whatever the interval.
	if got := finder.Find(first); got != first {
		t.Fatalf("a known path is returned at once, got %q", got)
	}
	clock = clock.Add(rptSearchInterval)
	if got := finder.Find(""); got != first {
		t.Fatalf("after the interval the RPT is found, got %q", got)
	}
	// A known path that is gone falls back to what a search finds.
	if got := finder.Find(filepath.Join(profile, "deleted.rpt")); got != first {
		t.Fatalf("got %q", got)
	}
}

func TestLogWindowOfOneVeryLongLine(t *testing.T) {
	want := strings.Repeat("abcdefgh", 100)
	path := writeLog(t, want)
	var got strings.Builder
	offset := int64(0)
	for {
		w, err := readLogFile(path, offset, 64, false)
		if err != nil {
			t.Fatal(err)
		}
		got.WriteString(w.Content)
		if w.NextOffset >= w.TotalSize {
			break
		}
		offset = w.NextOffset
	}
	if got.String() != want {
		t.Fatal("a line longer than the window must still be readable piece by piece")
	}
}

func TestLogWindowLimitIsCapped(t *testing.T) {
	path := writeLog(t, "short\n")
	// A huge limit must not allocate a huge buffer; it just reads the file.
	w, err := readLogFile(path, 0, 1<<40, false)
	if err != nil || w.Content != "short\n" {
		t.Fatalf("got %+v, %v", w, err)
	}
}

func TestSearchLogFile(t *testing.T) {
	path := writeLog(t, strings.Join([]string{
		"12:00:01 Mission loaded",
		"12:00:02 Error in expression <_x = >",
		"12:00:03 all quiet",
		"12:00:04 ERROR in expression <_y = >",
		"12:00:05 Warning Message: No entry 'bin\\config.bin'",
		strings.Repeat("z", searchLineBuffer+50) + " error far out in a long line",
		"12:00:07 last error",
	}, "\r\n"))
	ctx := context.Background()

	res, err := searchLogFile(ctx, path, "error in", false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 2 || len(res.Matches) != 2 || res.Lines != 7 || res.Truncated {
		t.Fatalf("plain search ignores case: %+v", res)
	}
	if res.Matches[0].Line != 2 || res.Matches[0].Text != "12:00:02 Error in expression <_x = >" {
		t.Fatalf("first match: %+v", res.Matches[0])
	}
	// The offset points at the start of the matching line.
	w, err := readLogFile(path, res.Matches[1].Offset, 40, false)
	if err != nil || !strings.HasPrefix(w.Content, "12:00:04 ERROR") {
		t.Fatalf("match offset leads to %q, %v", w.Content, err)
	}

	res, err = searchLogFile(ctx, path, `^12:00:0[25]`, true, 0)
	if err != nil || res.Total != 2 {
		t.Fatalf("regular expression search: %+v, %v", res, err)
	}

	res, err = searchLogFile(ctx, path, "error", false, 2)
	if err != nil {
		t.Fatal(err)
	}
	// The over-long line is matched on its beginning only, so its far-out "error" is not seen.
	if res.Total != 3 || len(res.Matches) != 2 || !res.Truncated {
		t.Fatalf("capped search: total %d, returned %d, truncated %v", res.Total, len(res.Matches), res.Truncated)
	}

	for _, bad := range []string{"", "   ", strings.Repeat("q", MaxLogSearchQuery+1)} {
		if _, err := searchLogFile(ctx, path, bad, false, 0); err == nil {
			t.Fatalf("search term %q should be refused", bad)
		}
	}
	if _, err := searchLogFile(ctx, path, "(unclosed", true, 0); err == nil || !strings.Contains(err.Error(), "regular expression") {
		t.Fatalf("a broken regular expression should be refused: %v", err)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := searchLogFile(cancelled, path, "error", false, 0); err == nil {
		t.Fatal("a search whose caller went away should stop")
	}
}
