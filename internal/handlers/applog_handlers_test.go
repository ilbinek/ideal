package handlers

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"testing"

	"arma3modmanager/internal/applog"
)

func TestAppLogReturnsWhatIsNewSinceTheCursor(t *testing.T) {
	// Route the standard logger through the capture for the length of the test.
	previous := log.Writer()
	log.SetOutput(applog.Default.Tee(new(strings.Builder)))
	t.Cleanup(func() { log.SetOutput(previous) })

	read := func(query string) (lines []applog.Line, latest int64) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, "/api/app-log"+query, nil)
		if err != nil {
			t.Fatal(err)
		}
		rec := callWith(t, fullAdmin(), GetAppLogHandler, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		var body struct {
			Lines  []applog.Line `json:"lines"`
			Latest int64         `json:"latest"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Lines, body.Latest
	}

	// Other tests of this package leave work running that may log a line of
	// its own at any moment. Those lines are let through; the test's own are
	// told apart by their tag.
	own := func(lines []applog.Line) []applog.Line {
		var mine []applog.Line
		for _, l := range lines {
			if strings.Contains(l.Text, "[TEST] ") {
				mine = append(mine, l)
			}
		}
		return mine
	}

	_, start := read("")
	log.Print("[TEST] first")
	log.Print("[TEST] second")

	lines, latest := read("?after=" + itoa(start))
	if len(lines) < 2 || latest != start+int64(len(lines)) {
		t.Fatalf("want the new lines, got %d (latest %d, was %d)", len(lines), latest, start)
	}
	for i, l := range lines {
		if l.Seq != start+int64(i)+1 {
			t.Fatalf("the lines after %d are not numbered in order: %+v", start, lines)
		}
	}
	mine := own(lines)
	if len(mine) != 2 || !strings.HasSuffix(mine[0].Text, "[TEST] first") || !strings.HasSuffix(mine[1].Text, "[TEST] second") {
		t.Fatalf("lines: %+v", lines)
	}
	if again, _ := read("?after=" + itoa(latest)); len(own(again)) != 0 {
		t.Fatalf("nothing new of this test's expected, got %+v", again)
	}
	one, newest := read("?limit=1")
	if len(one) != 1 || one[0].Seq != newest || newest < latest {
		t.Fatalf("a first read with a limit gets the newest line: %+v (latest %d)", one, newest)
	}
}
