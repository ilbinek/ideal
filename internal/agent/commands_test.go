package agent

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"arma3modmanager/internal/agentext"
	"arma3modmanager/internal/server"
)

// asked is one command as the game received it.
type asked struct {
	name string
	args []any
}

// game plays the add-on's scripts for a test: it fetches what Ideal asks for
// and answers each command as answer says. The request for the whole picture
// that Ideal makes on connecting is answered without being recorded.
type game struct {
	mu     sync.Mutex
	got    []asked
	answer func(asked) (ok bool, value string)
}

func (w *world) play(core *agentext.Core) *game {
	g := &game{answer: func(asked) (bool, string) { return true, "" }}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	w.t.Cleanup(func() { close(stop); wg.Wait() })
	go func() {
		defer wg.Done()
		partial := ""
		for {
			select {
			case <-stop:
				return
			default:
			}
			out := core.Handle("poll", nil, 10240)
			if out == "" {
				time.Sleep(2 * time.Millisecond)
				continue
			}
			// A long command comes in parts; the first character of each
			// says whether more follows.
			partial += out[1:]
			if out[0] != '0' {
				continue
			}
			cmd, err := agentext.ParseArray(partial)
			partial = ""
			if err != nil || len(cmd) != 3 {
				continue
			}
			id, _ := cmd[0].(float64)
			a := asked{}
			a.name, _ = cmd[1].(string)
			a.args, _ = cmd[2].([]any)
			ok, value := true, ""
			if a.name != "resync" {
				g.mu.Lock()
				g.got = append(g.got, a)
				ok, value = g.answer(a)
				g.mu.Unlock()
			}
			core.Handle("up", []string{`"result"`, fmt.Sprintf(`[%d,%t,"%s"]`, int(id), ok, value)}, 10240)
		}
	}()
	return g
}

// take returns what the game was asked since the last take.
func (g *game) take() []asked {
	g.mu.Lock()
	defer g.mu.Unlock()
	got := g.got
	g.got = nil
	return got
}

// commands returns, of what the game was asked, the server commands' texts.
func commands(got []asked) []string {
	var out []string
	for _, a := range got {
		if a.name == "servercmd" && len(a.args) == 2 {
			text, _ := a.args[1].(string)
			out = append(out, text)
		}
	}
	return out
}

func (w *world) playing(core *agentext.Core) {
	w.t.Helper()
	say(w.t, core, "mission", `["op.Altis","Altis"]`)
	say(w.t, core, "tick", `[50,40,1,0,10,5]`)
	eventually(w.t, "the mission", func() bool { return w.status().State == server.AgentPlaying })
}

func TestMessagesAndServerCommandsReachTheGame(t *testing.T) {
	w := newWorld(t)
	core := w.launch()
	g := w.play(core)
	say(t, core, "boot", `[220]`)
	eventually(t, "the hello", func() bool { return w.status().State == server.AgentConnected })

	// Between missions nothing fetches commands. Callers are told so, and
	// that something else may be able to do the job.
	err := w.hub.Say(w.server, "hello")
	if !errors.Is(err, ErrNoMission) || !Unreachable(err) {
		t.Errorf("Say between missions: %v", err)
	}
	if tried, err := w.hub.Tell(w.server, "hello"); tried || err == nil {
		t.Errorf("Tell between missions: tried=%v err=%v", tried, err)
	}
	if err := w.hub.Lock(w.server); !errors.Is(err, ErrNoMission) {
		t.Errorf("Lock between missions: %v", err)
	}
	if w.hub.Shutdown(w.server) {
		t.Error("Shutdown between missions claims the game took it")
	}

	w.playing(core)
	password := server.ServerCommandPassword("main")
	if len(password) != 24 {
		t.Fatalf("the launch did not fill the command password: %q", password)
	}

	// A message becomes one line.
	if tried, err := w.hub.Tell(w.server, "  Restart in\r\n5 minutes\t!  "); !tried || err != nil {
		t.Fatalf("Tell: tried=%v err=%v", tried, err)
	}
	got := g.take()
	if len(got) != 1 || got[0].name != "say" || got[0].args[0] != "Restart in 5 minutes !" {
		t.Fatalf("the game was asked %+v", got)
	}
	if err := w.hub.Say(w.server, " \n "); err == nil {
		t.Error("an empty message was sent")
	}

	// Kick and ban are for players who are there, and for Steam ids only.
	const uid = "76561198000000001"
	if _, err := w.hub.Kick(w.server, uid); !errors.Is(err, ErrNotOnServer) {
		t.Errorf("kick of someone who is not connected: %v", err)
	}
	say(t, core, "event", `["connected","`+uid+`","Ann",3]`)
	say(t, core, "event", `["connected","HC12","HC1",4]`)
	eventually(t, "the players", func() bool { return len(w.hub.Players(w.server)) == 2 })
	for _, bad := range []string{"HC12", `1" ; #shutdown`, ""} {
		if _, err := w.hub.Kick(w.server, bad); err == nil || errors.Is(err, ErrNotOnServer) {
			t.Errorf("kick of %q: %v", bad, err)
		}
	}
	if got := g.take(); len(got) != 0 {
		t.Fatalf("refused kicks reached the game: %+v", got)
	}

	p, err := w.hub.Kick(w.server, uid)
	if err != nil || p.Name != "Ann" {
		t.Fatalf("Kick: %+v, %v", p, err)
	}
	got = g.take()
	if len(got) != 1 || got[0].args[0] != password {
		t.Fatalf("the kick did not carry the command password: %+v", got)
	}
	if c := commands(got); len(c) != 1 || c[0] != "#kick "+uid {
		t.Errorf("kick sent %q", c)
	}

	if _, err := w.hub.Ban(w.server, uid); err != nil {
		t.Fatal(err)
	}
	if c := commands(g.take()); len(c) != 2 || c[0] != `#exec ban "`+uid+`"` || c[1] != "#kick "+uid {
		t.Errorf("ban sent %q", c)
	}

	if err := w.hub.Lock(w.server); err != nil {
		t.Fatal(err)
	}
	if err := w.hub.Unlock(w.server); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{MissionRestart, MissionReassign, MissionSelect} {
		if err := w.hub.Mission(w.server, action, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.hub.Mission(w.server, MissionChange, "co10_escape.Altis"); err != nil {
		t.Fatal(err)
	}
	want := "#lock #unlock #restart #reassign #missions #mission co10_escape.Altis"
	if c := strings.Join(commands(g.take()), " "); c != want {
		t.Errorf("sent %q, want %q", c, want)
	}

	// A mission name that the command would take apart never leaves Ideal.
	for _, bad := range []string{"two words.Altis", `x" #shutdown`, "", "a;b"} {
		if err := w.hub.Mission(w.server, MissionChange, bad); err == nil {
			t.Errorf("mission %q was accepted", bad)
		}
	}
	if err := w.hub.Mission(w.server, "format-c", ""); err == nil {
		t.Error("an unknown mission action was accepted")
	}
	if err := w.hub.ServerCommand(w.server, "lock\n#shutdown"); err == nil {
		t.Error("a command with a line break was accepted")
	}
	if got := g.take(); len(got) != 0 {
		t.Fatalf("refused commands reached the game: %+v", got)
	}

	// The game says no: the password it started with is not this one.
	g.mu.Lock()
	g.answer = func(asked) (bool, string) { return false, "refused" }
	g.mu.Unlock()
	if err := w.hub.Lock(w.server); !errors.Is(err, ErrRefused) {
		t.Errorf("a refused command: %v", err)
	}
	if w.hub.Shutdown(w.server) {
		t.Error("a refused shutdown counts as taken")
	}
	g.mu.Lock()
	g.answer = func(asked) (bool, string) { return true, "" }
	g.mu.Unlock()
	if !w.hub.Shutdown(w.server) {
		t.Error("Shutdown was not taken")
	}
	if c := commands(g.take()); c[len(c)-1] != "#shutdown" {
		t.Errorf("shutdown sent %q", c)
	}
}

func TestCommandPasswordAfterARestartOfIdealComesFromTheConfig(t *testing.T) {
	w := newWorld(t)
	core := w.launch()
	g := w.play(core)
	w.playing(core)

	// What a restart of Ideal leaves: the session comes back, the memory of
	// the launch does not.
	w.hub.mu.Lock()
	w.hub.servers[w.server].cmdPassword = ""
	w.hub.mu.Unlock()
	if err := w.hub.Lock(w.server); err != nil {
		t.Fatal(err)
	}
	if got := g.take(); len(got) != 1 || got[0].args[0] != server.ServerCommandPassword("main") {
		t.Fatalf("the command did not carry the config's password: %+v", got)
	}

	// And a config that has none says what to do about it.
	w.hub.cmdPassword = func(int) string { return "" }
	if err := w.hub.Lock(w.server); !errors.Is(err, ErrNoCommandPassword) {
		t.Errorf("without a command password: %v", err)
	}
	if got := g.take(); len(got) != 0 {
		t.Fatalf("a command without a password reached the game: %+v", got)
	}
}

func TestConsoleCodeRunsOnTheServer(t *testing.T) {
	w := newWorld(t)
	core := w.launch()
	g := w.play(core)
	say(t, core, "boot", "[220]")
	eventually(t, "the hello", func() bool { return w.status().State == server.AgentConnected })

	if err := w.hub.CanCommand(w.server); !errors.Is(err, ErrNoMission) {
		t.Errorf("CanCommand between missions: %v", err)
	}
	if err := w.hub.CanCommand(w.server + 7); !errors.Is(err, ErrNotConnected) {
		t.Errorf("CanCommand for a server without an add-on: %v", err)
	}
	if _, err := w.hub.RunSQF(w.server, "1 + 1"); !errors.Is(err, ErrNoMission) {
		t.Errorf("RunSQF between missions: %v", err)
	}
	w.playing(core)
	if err := w.hub.CanCommand(w.server); err != nil {
		t.Fatal(err)
	}

	// What is not code never leaves Ideal.
	var input *InputError
	for name, bad := range map[string]string{
		"empty":    " \n\t ",
		"too long": strings.Repeat("a", MaxSQFCode+1),
		"a NUL":    "hint 'x'\x00",
		"not text": "hint \xff",
	} {
		if _, err := w.hub.RunSQF(w.server, bad); !errors.As(err, &input) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := g.take(); len(got) != 0 {
		t.Fatalf("refused code reached the game: %d command(s)", len(got))
	}

	// Code goes over as it was typed, quotes and line breaks included, with
	// the line ends of one system; the answer comes back in its three parts.
	g.mu.Lock()
	g.answer = func(asked) (bool, string) { return true, `ANSWER` }
	g.mu.Unlock()
	code := "private _n = count allPlayers;\r\nformat [\"%1 \"\"players\"\"\", _n]"
	if _, err := w.hub.RunSQF(w.server, code); err != nil {
		t.Fatal(err)
	}
	got := g.take()
	want := "private _n = count allPlayers;\nformat [\"%1 \"\"players\"\"\", _n]"
	if len(got) != 1 || got[0].name != "sqf" || got[0].args[0] != want {
		t.Fatalf("the game was handed %+v", got)
	}

	// The longest code the console takes arrives whole, in the parts the
	// game's buffer makes of it.
	long := strings.Repeat("x = 1; ", MaxSQFCode/7)
	if _, err := w.hub.RunSQF(w.server, long); err != nil {
		t.Fatal(err)
	}
	if got := g.take(); len(got) != 1 || got[0].args[0] != long {
		t.Fatalf("long code did not arrive whole")
	}
}

func TestConsoleResultShapes(t *testing.T) {
	w := newWorld(t)
	core := w.launch()
	w.playing(core)

	// The game's side, by hand: fetch the command, answer with each shape.
	run := func(answer string) (SQFResult, error) {
		t.Helper()
		type outcome struct {
			res SQFResult
			err error
		}
		done := make(chan outcome, 1)
		go func() {
			res, err := w.hub.RunSQF(w.server, "x")
			done <- outcome{res, err}
		}()
		var id float64
		eventually(t, "the code to reach the game", func() bool {
			out := core.Handle("poll", nil, 10240)
			if out == "" {
				return false
			}
			cmd, err := agentext.ParseArray(out[1:])
			if err != nil || len(cmd) != 3 || cmd[1] != "sqf" {
				return false
			}
			id, _ = cmd[0].(float64)
			return true
		})
		say(t, core, "result", fmt.Sprintf(answer, int(id)))
		o := <-done
		return o.res, o.err
	}

	res, err := run(`[%d,true,["[1,""two"",3]",false,false]]`)
	if err != nil || res.Text != `[1,"two",3]` || res.Cut || res.Nothing {
		t.Errorf("a value: %+v, %v", res, err)
	}
	res, err = run(`[%d,true,["",false,true]]`)
	if err != nil || res.Text != "" || !res.Nothing {
		t.Errorf("no value: %+v, %v", res, err)
	}
	res, err = run(`[%d,true,["aaaa",true,false]]`)
	if err != nil || !res.Cut {
		t.Errorf("a cut value: %+v, %v", res, err)
	}
	// An add-on from before the console existed says so.
	if _, err = run(`[%d,false,"This version of the add-on does not know the command 'sqf'."]`); err == nil || !strings.Contains(err.Error(), "does not know") {
		t.Errorf("an older add-on: %v", err)
	}
}
