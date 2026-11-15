package agentext

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"arma3modmanager/internal/agentproto"
)

func TestParseValue(t *testing.T) {
	cases := map[string]any{
		`12`:                     12.0,
		`-3.5`:                   -3.5,
		`1.23457e+006`:           1234570.0,
		`true`:                   true,
		`FALSE`:                  false,
		`"plain"`:                "plain",
		`"say ""hi"" to her"`:    `say "hi" to her`,
		`'single ''quoted'''`:    "single 'quoted'",
		`""`:                     "",
		`[]`:                     []any{},
		` [ 1 , "a" , [true] ] `: []any{1.0, "a", []any{true}},
		`[any,<null>,objNull]`:   []any{nil, nil, nil},
		`["76561198000000001","Öl, [x] ""y""",42.5]`: []any{"76561198000000001", `Öl, [x] "y"`, 42.5},
	}
	for in, want := range cases {
		got, err := ParseValue(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("ParseValue(%s) = %#v, %v; want %#v", in, got, err, want)
		}
	}
	for _, bad := range []string{``, `[1,2`, `"open`, `[1,,2]`, `1 2`, `[1] x`, `hello`, `[1]]`, strings.Repeat("[", 100) + strings.Repeat("]", 100)} {
		if got, err := ParseValue(bad); err == nil {
			t.Errorf("ParseValue(%q) accepted as %#v", clip(bad), got)
		}
	}
	if _, err := ParseArray(`"not an array"`); err == nil {
		t.Error("ParseArray took a string")
	}
}

func TestFormatValue(t *testing.T) {
	cases := []struct {
		in   any
		want string
	}{
		{[]any{uint64(7), "say", []any{"hello \"all\"", 3.0, true, nil}}, `[7,"say",["hello ""all""",3,true,""]]`},
		{[]any{}, `[]`},
		{0.25, `0.25`},
		{1234567890123.0, `1234567890123`},
		// What looks like code is only ever a string.
		{`"]; diag_log "pwned"; ["`, `"""]; diag_log ""pwned""; ["""`},
	}
	for _, c := range cases {
		got, err := FormatValue(c.in)
		if err != nil || got != c.want {
			t.Errorf("FormatValue(%#v) = %s, %v; want %s", c.in, got, err, c.want)
		}
		// What is written reads back as the same value.
		if back, err := ParseValue(got); err != nil {
			t.Errorf("FormatValue(%#v) wrote %s, which does not parse: %v", c.in, got, err)
		} else if s, ok := c.in.(string); ok && back != s {
			t.Errorf("round trip of %q gave %q", s, back)
		}
	}
	for _, bad := range []any{map[string]any{"a": 1}, "nul\x00byte", string([]byte{0xff, 0xfe}), struct{}{}} {
		if got, err := FormatValue(bad); err == nil {
			t.Errorf("FormatValue(%#v) wrote %s", bad, got)
		}
	}
}

// listener plays Ideal's side of the protocol.
type listener struct {
	t  *testing.T
	mu sync.Mutex
	// sessions counts Hellos; the current session is "s<n>".
	sessions int
	hellos   []agentproto.Hello
	batches  []agentproto.UpBatch
	// queue are commands not yet acknowledged.
	queue []agentproto.Command
	// refuseUps makes that many PathUp requests fail first.
	refuseUps int
	auth      []string
	srv       *httptest.Server
}

func newListener(t *testing.T) *listener {
	l := &listener{t: t}
	l.srv = httptest.NewServer(http.HandlerFunc(l.serve))
	t.Cleanup(l.srv.Close)
	return l
}

func (l *listener) current() string { return fmt.Sprintf("s%d", l.sessions) }

func (l *listener) serve(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	l.auth = append(l.auth, r.Header.Get("Authorization"))
	l.mu.Unlock()
	refuse := func(status int, code string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(agentproto.ErrorReply{Error: code, Code: code})
	}
	switch r.URL.Path {
	case agentproto.PathHello:
		var h agentproto.Hello
		_ = json.NewDecoder(r.Body).Decode(&h)
		l.mu.Lock()
		l.sessions++
		l.hellos = append(l.hellos, h)
		reply := agentproto.HelloReply{Proto: agentproto.Version, Session: l.current(), PollSeconds: 1}
		l.mu.Unlock()
		_ = json.NewEncoder(w).Encode(reply)
	case agentproto.PathUp:
		var b agentproto.UpBatch
		_ = json.NewDecoder(r.Body).Decode(&b)
		l.mu.Lock()
		defer l.mu.Unlock()
		if b.Session != l.current() {
			refuse(http.StatusConflict, agentproto.ErrUnknownSession)
			return
		}
		if l.refuseUps > 0 {
			l.refuseUps--
			refuse(http.StatusServiceUnavailable, "busy")
			return
		}
		l.batches = append(l.batches, b)
		w.WriteHeader(http.StatusNoContent)
	case agentproto.PathDown:
		var p agentproto.DownPoll
		_ = json.NewDecoder(r.Body).Decode(&p)
		deadline := time.Now().Add(300 * time.Millisecond)
		for {
			l.mu.Lock()
			if p.Session != l.current() {
				l.mu.Unlock()
				refuse(http.StatusConflict, agentproto.ErrUnknownSession)
				return
			}
			kept := l.queue[:0]
			for _, c := range l.queue {
				if c.ID > p.Ack {
					kept = append(kept, c)
				}
			}
			l.queue = kept
			pending := append([]agentproto.Command(nil), l.queue...)
			l.mu.Unlock()
			if len(pending) > 0 || time.Now().After(deadline) {
				_ = json.NewEncoder(w).Encode(agentproto.DownReply{Commands: pending})
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (l *listener) messages() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, b := range l.batches {
		for _, m := range b.Messages {
			data, _ := json.Marshal(m.Data)
			out = append(out, m.Kind+string(data))
		}
	}
	return out
}

func (l *listener) command(c agentproto.Command) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.queue = append(l.queue, c)
}

func newCore(t *testing.T, l *listener) *Core {
	c := New(Config{
		URL: l.srv.URL, Token: "tok-123", Server: 7,
		FlushEvery: 10 * time.Millisecond, RetryMin: 10 * time.Millisecond, RetryMax: 40 * time.Millisecond,
	})
	t.Cleanup(c.Close)
	return c
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

const gameBuffer = 10240

func TestReportsReachIdeal(t *testing.T) {
	l := newListener(t)
	c := newCore(t, l)

	if got := c.Handle("version", nil, gameBuffer); got != fmt.Sprintf("%s/%d", Version, agentproto.Version) {
		t.Errorf("version: %q", got)
	}
	if out := c.Handle("up", []string{`"tick"`, `[49.5,12,"Altis"]`}, gameBuffer); out != "" {
		t.Fatalf("up: %q", out)
	}
	if out := c.Handle("up", []string{`"event"`, `["connected","76561198000000001","Öl ""x"""]`}, gameBuffer); out != "" {
		t.Fatalf("up: %q", out)
	}
	eventually(t, "both messages", func() bool { return len(l.messages()) == 2 })
	want := []string{`tick[49.5,12,"Altis"]`, `event["connected","76561198000000001","Öl \"x\""]`}
	if got := l.messages(); !reflect.DeepEqual(got, want) {
		t.Errorf("messages: %q", got)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.hellos) != 1 || l.hellos[0].Server != 7 || l.hellos[0].Proto != agentproto.Version || l.hellos[0].PID == 0 {
		t.Errorf("hello: %+v", l.hellos)
	}
	for _, a := range l.auth {
		if a != "Bearer tok-123" {
			t.Fatalf("a request went out with Authorization %q", a)
		}
	}
	if l.batches[0].Seq != 1 || l.batches[0].Session != "s1" {
		t.Errorf("first batch: %+v", l.batches[0])
	}
}

func TestBadCallsAreRefusedWithoutHarm(t *testing.T) {
	l := newListener(t)
	c := newCore(t, l)
	bad := [][]string{
		{},
		{`"tick"`},
		{`tick`, `[]`},
		{`""`, `[]`},
		{`"tick"`, `not an array`},
		{`"tick"`, `[1,2`},
		{`"` + strings.Repeat("k", 40) + `"`, `[]`},
	}
	for _, args := range bad {
		if out := c.Handle("up", args, gameBuffer); !strings.HasPrefix(out, "E:") {
			t.Errorf("up %q answered %q", args, out)
		}
	}
	if out := c.Handle("launch-missiles", nil, gameBuffer); !strings.HasPrefix(out, "E:") {
		t.Errorf("unknown function answered %q", out)
	}
	// An answer never overruns the game's buffer, however small.
	for _, size := range []int{0, 1, 2, 5} {
		if out := c.Handle("launch-missiles", nil, size); len(out) > max(size-1, 0) {
			t.Errorf("buffer of %d got %d bytes", size, len(out))
		}
	}
	if len(l.messages()) != 0 {
		t.Errorf("refused calls reached Ideal: %q", l.messages())
	}
}

func TestCommandsReachTheGameInParts(t *testing.T) {
	l := newListener(t)
	c := newCore(t, l)
	long := strings.Repeat("ž", 9000) // two bytes each: 18 kB
	l.command(agentproto.Command{ID: 1, Name: "say", Args: []any{"hello \"all\""}})
	l.command(agentproto.Command{ID: 2, Name: "sqf", Args: []any{long}})

	var first string
	eventually(t, "the first command", func() bool {
		first = c.Handle("poll", nil, gameBuffer)
		return first != ""
	})
	if first != `0[1,"say",["hello ""all"""]]` {
		t.Fatalf("first command: %q", first)
	}

	// The second is longer than the game's buffer and comes in parts.
	var text strings.Builder
	parts := 0
	eventually(t, "the second command", func() bool {
		out := c.Handle("poll", nil, gameBuffer)
		if out == "" {
			return false
		}
		if len(out) > gameBuffer-1 || len(out) > maxChunk+1 {
			t.Fatalf("a part of %d bytes", len(out))
		}
		parts++
		text.WriteString(out[1:])
		return out[0] == '0'
	})
	if parts < 3 {
		t.Errorf("18 kB came in %d part(s)", parts)
	}
	got, err := ParseArray(text.String())
	if err != nil {
		t.Fatalf("the reassembled command does not parse: %v", err)
	}
	if got[0] != 2.0 || got[1] != "sqf" || got[2].([]any)[0] != long {
		t.Errorf("the reassembled command differs")
	}
	// Both were acknowledged, so neither is sent again.
	eventually(t, "the acknowledgement", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.queue) == 0
	})
	time.Sleep(50 * time.Millisecond)
	if out := c.Handle("poll", nil, gameBuffer); out != "" {
		t.Errorf("a command came twice: %q", clip(out))
	}
}

func TestFailedBatchIsSentAgainInOrder(t *testing.T) {
	l := newListener(t)
	l.refuseUps = 3
	c := newCore(t, l)
	for i := 1; i <= 5; i++ {
		c.Handle("up", []string{`"n"`, fmt.Sprintf("[%d]", i)}, gameBuffer)
	}
	eventually(t, "all five", func() bool { return len(l.messages()) == 5 })
	if got := strings.Join(l.messages(), " "); got != "n[1] n[2] n[3] n[4] n[5]" {
		t.Errorf("order after retries: %s", got)
	}
}

// Ideal was restarted: it no longer knows the session. The extension says
// Hello again and carries on, without losing what it had queued.
func TestNewSessionAfterIdealRestarts(t *testing.T) {
	l := newListener(t)
	c := newCore(t, l)
	c.Handle("up", []string{`"n"`, `[1]`}, gameBuffer)
	eventually(t, "the first message", func() bool { return len(l.messages()) == 1 })

	l.mu.Lock()
	l.sessions = 10 // every session so far is forgotten
	l.mu.Unlock()
	c.Handle("up", []string{`"n"`, `[2]`}, gameBuffer)
	eventually(t, "the second message", func() bool { return len(l.messages()) == 2 })

	l.mu.Lock()
	last := l.batches[len(l.batches)-1]
	hellos := len(l.hellos)
	l.mu.Unlock()
	if last.Session == "s1" || last.Seq != 1 || hellos < 2 {
		t.Errorf("after the restart: session %s, seq %d, %d hello(s)", last.Session, last.Seq, hellos)
	}
	// Commands of the new session are taken although their ids start again.
	l.command(agentproto.Command{ID: 1, Name: "say", Args: []any{"again"}})
	eventually(t, "a command of the new session", func() bool { return c.Handle("poll", nil, gameBuffer) != "" })
}

func TestQueueIsBoundedWhileIdealIsAway(t *testing.T) {
	c := New(Config{
		URL: "http://127.0.0.1:1", Token: "t", QueueLimit: 50,
		FlushEvery: time.Hour, RetryMin: time.Hour, RetryMax: time.Hour,
	})
	t.Cleanup(c.Close)
	status := func() (queued, dropped float64, lastErr string) {
		t.Helper()
		st, err := ParseArray(c.Handle("status", nil, gameBuffer))
		if err != nil {
			t.Fatal(err)
		}
		if st[0] != false {
			t.Fatalf("connected to nothing: %v", st)
		}
		lastErr, _ = st[3].(string)
		return st[1].(float64), st[2].(float64), lastErr
	}
	report := func(n int) {
		for i := 0; i < n; i++ {
			c.Handle("up", []string{`"n"`, fmt.Sprintf("[%d]", i)}, gameBuffer)
		}
	}

	// The sender takes one batch out of the queue, and the count of what was
	// dropped so far with it, then fails to reach Ideal and waits to retry.
	// When that happens among these reports is a matter of timing.
	report(500)
	eventually(t, "the sender to give up for now", func() bool {
		_, _, lastErr := status()
		return lastErr != ""
	})
	queued, dropped, _ := status()
	if queued > 50 {
		t.Fatalf("%v reports queued with a limit of 50", queued)
	}

	// From here on nothing takes from the queue, and the numbers are exact:
	// it fills to its limit and every report beyond that costs an old one.
	report(500)
	after, droppedAfter, _ := status()
	if after != 50 || droppedAfter-dropped != 500-(50-queued) {
		t.Errorf("after 500 more: %v queued (was %v), %v dropped (was %v)", after, queued, droppedAfter, dropped)
	}
}

// Copied onto a server that Ideal did not start, the add-on must do nothing.
func TestInertWithoutIdeal(t *testing.T) {
	c := New(Config{})
	t.Cleanup(c.Close)
	if out := c.Handle("up", []string{`"tick"`, `[1]`}, gameBuffer); out != "" {
		t.Errorf("up: %q", out)
	}
	if out := c.Handle("poll", nil, gameBuffer); out != "" {
		t.Errorf("poll: %q", out)
	}
	status, _ := ParseArray(c.Handle("status", nil, gameBuffer))
	if len(status) != 4 || status[0] != false || !strings.Contains(status[3].(string), "not started by Ideal") {
		t.Errorf("status: %v", status)
	}
}
