package agent

import (
	"testing"
	"time"

	"arma3modmanager/internal/database"
)

// stays returns a server's player log, oldest first.
func (w *world) stays() []database.PlayerSession {
	w.t.Helper()
	list, err := database.ListPlayerSessions(w.server, 200, 0, "")
	if err != nil {
		w.t.Fatal(err)
	}
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
	return list
}

func (w *world) stay(uid string) database.PlayerSession {
	w.t.Helper()
	var found database.PlayerSession
	for _, s := range w.stays() {
		if s.UID == uid {
			found = s // the newest of that player
		}
	}
	return found
}

const (
	ann = "76561198000000001"
	bob = "76561198000000002"
	cat = "76561198000000003"
)

func TestPlayerLogFollowsWhoComesAndGoes(t *testing.T) {
	w := newWorld(t)
	core := w.launch()
	g := w.play(core)
	w.playing(core)

	say(t, core, "event", `["connected","`+ann+`","Ann",3]`)
	say(t, core, "event", `["connected","HC12","HC1",4]`)
	say(t, core, "event", `["connected","","__SERVER__",2]`)
	eventually(t, "Ann's stay", func() bool { return w.stay(ann).ID != 0 })
	if got := w.stays(); len(got) != 1 {
		t.Fatalf("headless clients or the server were logged: %+v", got)
	}
	first := w.stay(ann)
	if first.Name != "Ann" || first.Mission != "op.Altis" || first.LeftAt != 0 || first.Reason != "" {
		t.Errorf("an open stay: %+v", first)
	}

	// Reported again while connected (the game does that on a mission
	// change): still one stay.
	say(t, core, "event", `["connected","`+ann+`","Ann",3]`)
	w.advance(10 * time.Minute)
	say(t, core, "event", `["disconnected","`+ann+`","Ann",3]`)
	eventually(t, "Ann leaving", func() bool { return w.stay(ann).LeftAt != 0 })
	left := w.stay(ann)
	if len(w.stays()) != 1 || left.Reason != database.LeftByThemselves || left.LeftAt-left.JoinedAt != 600 {
		t.Errorf("a closed stay: %+v (all: %+v)", left, w.stays())
	}

	// A kick is logged as that, not as leaving.
	say(t, core, "event", `["connected","`+bob+`","Bob",5]`)
	say(t, core, "event", `["connected","`+cat+`","Cat",6]`)
	eventually(t, "Bob and Cat", func() bool { return w.stay(cat).ID != 0 })
	g.mu.Lock()
	g.answer = func(a asked) (bool, string) {
		// The game reports the player gone before it answers the command.
		if a.name == "servercmd" && a.args[1] == "#kick "+bob {
			core.Handle("up", []string{`"event"`, `["disconnected","` + bob + `","Bob",5]`}, 10240)
		}
		return true, ""
	}
	g.mu.Unlock()
	if _, err := w.hub.Kick(w.server, bob); err != nil {
		t.Fatal(err)
	}
	eventually(t, "Bob's kick in the log", func() bool { return w.stay(bob).LeftAt != 0 })
	if got := w.stay(bob).Reason; got != database.LeftKicked {
		t.Errorf("a kicked player left by %q", got)
	}

	// A ban whose "gone" report never comes is settled by the next full list.
	g.mu.Lock()
	g.answer = func(asked) (bool, string) { return true, "" }
	g.mu.Unlock()
	if _, err := w.hub.Ban(w.server, cat); err != nil {
		t.Fatal(err)
	}
	say(t, core, "players", `[7,true,[]]`)
	eventually(t, "Cat's ban in the log", func() bool { return w.stay(cat).LeftAt != 0 })
	if got := w.stay(cat).Reason; got != database.LeftBanned {
		t.Errorf("a banned player left by %q", got)
	}

	// A kick the game did not act on does not explain a leave much later.
	say(t, core, "event", `["connected","`+ann+`","Ann",3]`)
	eventually(t, "Ann again", func() bool { return w.stay(ann).LeftAt == 0 && len(w.stays()) == 4 })
	if _, err := w.hub.Kick(w.server, ann); err != nil {
		t.Fatal(err)
	}
	w.advance(5 * time.Minute)
	say(t, core, "event", `["disconnected","`+ann+`","Ann",3]`)
	eventually(t, "Ann leaving again", func() bool { return w.stay(ann).LeftAt != 0 })
	if got := w.stay(ann).Reason; got != database.LeftByThemselves {
		t.Errorf("a player who left five minutes after a kick that did nothing left by %q", got)
	}
}

func TestPlayerLogIsRepairedFromTheFullList(t *testing.T) {
	w := newWorld(t)
	core := w.launch()
	w.play(core)
	w.playing(core)

	// Ann's stay is open from before; Ideal never heard her leave, nor Bob
	// join. The full list says how things are.
	if err := database.OpenPlayerSession(w.server, ann, "Ann", "old.Altis", w.clock.Add(-time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	say(t, core, "players", `[3,false,[["`+bob+`","Bob",5,false,0]]]`)
	say(t, core, "players", `[3,true,[["HC12","HC1",4,true,0]]]`)
	eventually(t, "the log to follow the list", func() bool { return w.stay(ann).LeftAt != 0 && w.stay(bob).ID != 0 })
	if got := w.stay(ann).Reason; got != database.LeftUnseen {
		t.Errorf("a stay that ended unseen is logged as %q", got)
	}
	if got := w.stays(); len(got) != 2 {
		t.Errorf("the log after the list: %+v", got)
	}

	// The same list again changes nothing.
	say(t, core, "players", `[4,true,[["`+bob+`","Bob",5,false,0]]]`)
	say(t, core, "tick", `[50,40,1,0,10,6]`)
	time.Sleep(50 * time.Millisecond)
	if got := w.stays(); len(got) != 2 || w.stay(bob).LeftAt != 0 {
		t.Errorf("the log after the same list again: %+v", got)
	}

	// The server stops: nobody is on it any more.
	w.hub.check() // sees it running
	w.mu.Lock()
	delete(w.running, w.server)
	w.mu.Unlock()
	w.advance(3 * time.Minute)
	w.hub.check()
	if got := w.stay(bob); got.LeftAt == 0 || got.Reason != database.LeftServerDown {
		t.Errorf("after the server stopped: %+v", got)
	}
}

func TestPlayerLogAtStartAndItsKeepTime(t *testing.T) {
	w := newWorld(t)
	old := w.clock.Add(-100 * 24 * time.Hour)
	recent := w.clock.Add(-10 * 24 * time.Hour)
	for _, s := range []struct {
		uid  string
		join time.Time
	}{{ann, old}, {bob, recent}} {
		if err := database.OpenPlayerSession(w.server, s.uid, "x", "", s.join.Unix()); err != nil {
			t.Fatal(err)
		}
		if err := database.ClosePlayerSession(w.server, s.uid, s.join.Add(time.Hour).Unix(), database.LeftByThemselves); err != nil {
			t.Fatal(err)
		}
	}
	// Cat was on the server when Ideal went down; the server is not running now.
	if err := database.OpenPlayerSession(w.server, cat, "Cat", "", old.Unix()); err != nil {
		t.Fatal(err)
	}

	w.hub.closeStaleStays()
	if got := w.stay(cat); got.LeftAt != w.clock.Unix() || got.Reason != database.LeftUnseen {
		t.Errorf("a stay left open on a stopped server: %+v", got)
	}

	// Kept for 90 days unless set otherwise: the stay of 100 days ago goes.
	w.hub.check()
	if got := w.stays(); len(got) != 2 || w.stay(ann).ID != 0 {
		t.Errorf("after pruning at 90 days: %+v", got)
	}
	if err := database.SetAgentPlayerLogDays(5); err != nil {
		t.Fatal(err)
	}
	w.hub.check() // within the hour: not yet
	if got := w.stays(); len(got) != 2 {
		t.Errorf("pruned again within the hour: %+v", got)
	}
	w.advance(61 * time.Minute)
	w.hub.check()
	if got := w.stays(); len(got) != 1 || got[0].UID != cat {
		t.Errorf("after pruning at 5 days: %+v", got)
	}
}
