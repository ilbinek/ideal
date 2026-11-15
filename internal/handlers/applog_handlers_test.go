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

	_, start := read("")
	log.Print("[TEST] first")
	log.Print("[TEST] second")

	lines, latest := read("?after=" + itoa(start))
	if len(lines) != 2 || latest != start+2 {
		t.Fatalf("want the two new lines, got %d (latest %d, was %d)", len(lines), latest, start)
	}
	if !strings.HasSuffix(lines[0].Text, "[TEST] first") || !strings.HasSuffix(lines[1].Text, "[TEST] second") {
		t.Fatalf("lines: %+v", lines)
	}
	if again, _ := read("?after=" + itoa(latest)); len(again) != 0 {
		t.Fatalf("nothing new expected, got %+v", again)
	}
	if one, _ := read("?limit=1"); len(one) != 1 || !strings.HasSuffix(one[0].Text, "[TEST] second") {
		t.Fatalf("a first read with a limit gets the newest line: %+v", one)
	}
}