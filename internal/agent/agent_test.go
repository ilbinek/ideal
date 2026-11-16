package agent

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"arma3modmanager/internal/agentext"
	"arma3modmanager/internal/agentproto"
	"arma3modmanager/internal/database"
	"arma3modmanager/internal/problems"
	"arma3modmanager/internal/server"
)

// world is a hub with everything around it replaced: a clock that is set by
// hand, servers that run when told to, and a record of what was raised.
type world struct {
	t   *testing.T
	hub *Hub
	srv *httptest.Server
	// server is the id of the one server there is.
	server int

	mu       sync.Mutex
	clock    time.Time
	running  map[int]time.Time
	enabled  map[int]bool
	raised   []string
	resolved []string
	events   []string
	pushes   int
}

func newWorld(t *testing.T) *world {
	t.Helper()
	t.Setenv("IDEAL_DATA_DIR", t.TempDir())
	if err := database.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	branches, _ := database.GetBranches()
	id, err := database.CreateServer("Main", "main", branches[0].ID, nil, 42302, 42303, "Server", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(server.InstanceDir("main"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := server.WriteConfigFile("main", "server.cfg", "hostname = \"Main\";\nserverCommandPassword = \"\";\n"); err != nil {
		t.Fatal(err)
	}

	w := &world{t: t, server: int(id), clock: time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC),
		running: map[int]time.Time{}, enabled: map[int]bool{}}
	w.hub = w.newHub()
	return w
}

// newHub makes a hub over the world's database, as a restart of Ideal would.
func (w *world) newHub() *Hub {
	h := newHub()
	h.now = func() time.Time { w.mu.Lock(); defer w.mu.Unlock(); return w.clock }
	h.running = func(id int) (bool, time.Time) {
		w.mu.Lock()
		defer w.mu.Unlock()
		since, ok := w.running[id]
		return ok, since
	}
	h.broadcast = func() { w.mu.Lock(); w.pushes++; w.mu.Unlock() }
	h.frozenAfter = func() time.Duration { return 5 * time.Minute }
	h.enabled = func() map[int]bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		out := map[int]bool{}
		for k, v := range w.enabled {
			out[k] = v
		}
		return out
	}
	h.raise = func(r problems.Report) { w.mu.Lock(); w.raised = append(w.raised, r.Kind); w.mu.Unlock() }
	h.resolve = func(kind string, id int) { w.mu.Lock(); w.resolved = append(w.resolved, kind); w.mu.Unlock() }
	h.addEvent = func(_ int, kind, _ string) { w.mu.Lock(); w.events = append(w.events, kind); w.mu.Unlock() }
	h.install = func(string) (bool, error) { return true, nil }
	h.available = func() (bool, string) { return true, "" }

	if w.srv != nil {
		w.srv.CloseClientConnections()
		w.srv.Close()
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		w.t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	w.srv = &httptest.Server{Listener: ln, Config: &http.Server{Handler: h.Handler(port)}}
	w.srv.Start()
	w.t.Cleanup(w.srv.Close)
	h.mu.Lock()
	h.url = "http://127.0.0.1:" + strconv.Itoa(port)
	h.mu.Unlock()
	return h
}

func (w *world) advance(d time.Duration) {
	w.mu.Lock()
	w.clock = w.clock.Add(d)
	w.mu.Unlock()
}

func (w *world) start() {
	w.mu.Lock()
	w.running[w.server] = w.clock
	w.mu.Unlock()
}

func (w *world) count(list *[]string, kind string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, k := range *list {
		if k == kind {
			n++
		}
	}
	return n
}

func (w *world) status() server.AgentStatus {
	w.hub.publish()
	view := w.hub.view.Load()
	if view == nil {
		return server.AgentStatus{}
	}
	return (*view)[w.server]
}

// launch prepares a launch the way the server manager does and returns the
// add-on as it would run inside that server: the real extension core, with
// the environment the launch was given.
func (w *world) launch() *agentext.Core {
	w.t.Helper()
	srv, err := database.GetServer(w.server)
	if err != nil {
		w.t.Fatal(err)
	}
	if mod := w.hub.ServerMod(srv); mod != "ideal_agent" {
		w.t.Fatalf("ServerMod = %q", mod)
	}
	env, err := w.hub.Prepare(srv, server.InstanceDir(srv.Slug))
	if err != nil {
		w.t.Fatal(err)
	}
	w.start()
	return w.addon(env)
}

func (w *world) addon(env []string) *agentext.Core {
	cfg := agentext.Config{FlushEvery: 5 * time.Millisecond, RetryMin: 10 * time.Millisecond, RetryMax: 50 * time.Millisecond}
	for _, kv := range env {
		key, value, _ := strings.Cut(kv, "=")
		switch key {
		case agentproto.EnvURL:
			cfg.URL = value
		case agentproto.EnvToken:
			cfg.Token = value
		case agentproto.EnvServer:
			cfg.Server, _ = strconv.Atoi(value)
		}
	}
	core := agentext.New(cfg)
	w.t.Cleanup(core.Close)
	return core
}

func say(t *testing.T, core *agentext.Core, kind, data string) {
	t.Helper()
	if out := core.Handle("up", []string{`"` + kind + `"`, data}, 10240); out != "" {
		t.Fatalf("up %s %s: %s", kind, data, out)
	}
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

func TestWhatTheAddonReportsShowsInTheStatus(t *testing.T) {
	w := newWorld(t)
	core := w.launch()
	if st := w.status(); st.State != server.AgentWaiting {
		t.Fatalf("before the add-on reports in: %+v", st)
	}
	if _, known := w.hub.PlayerCount(w.server); known {
		t.Error("a player count is claimed before the add-on reported in")
	}

	// The server process is up; no mission yet.
	say(t, core, "boot", `[220,152984,"Windows","x64"]`)
	eventually(t, "the hello", func() bool { return w.status().State == server.AgentConnected })

	// A mission starts and two people join, one of them through the lobby.
	say(t, core, "mission", `["co40_op.Altis","Altis"]`)
	say(t, core, "event", `["connected","","__SERVER__",2]`)
	say(t, core, "event", `["connected","76561198000000001","Alice",3]`)
	say(t, core, "event", `["connected","76561198000000002","Bob ""the"" Builder",4]`)
	say(t, core, "event", `["connected","HC12345","headlessclient",5]`)
	say(t, core, "tick", `[48.5,31,2,1,120,35.2]`)
	eventually(t, "the tick", func() bool { return w.status().State == server.AgentPlaying && w.status().Players == 2 })
	st := w.status()
	if st.Mission != "co40_op.Altis" || st.World != "Altis" || st.Headless != 1 || st.Units != 120 || st.FPS != 48.5 || st.FPSMin != 31 || st.LastTick == 0 || st.MissionSince == 0 {
		t.Errorf("status: %+v", st)
	}
	if n, known := w.hub.PlayerCount(w.server); !known || n != 2 {
		t.Errorf("player count: %d, %v", n, known)
	}
	players := w.hub.Players(w.server)
	if len(players) != 3 || players[0].Name != "Alice" || players[1].Name != `Bob "the" Builder` || !players[2].Headless {
		t.Errorf("players: %+v", players)
	}

	// Alice logs in as admin; Bob leaves.
	say(t, core, "event", `["admin","76561198000000001","Alice",true,false]`)
	say(t, core, "event", `["disconnected","76561198000000002","Bob",4]`)
	eventually(t, "Bob leaving", func() bool { return len(w.hub.Players(w.server)) == 2 })
	if p := w.hub.Players(w.server)[0]; p.Name != "Alice" || p.Admin != 2 {
		t.Errorf("Alice: %+v", p)
	}

	// The full list, in two parts, replaces what the events built up.
	say(t, core, "players", `[7,false,[["76561198000000001","Alice",3,false,2],["76561198000000003","Carol",6,false,0]]]`)
	say(t, core, "players", `[7,true,[["HC12345","headlessclient",5,true,0]]]`)
	eventually(t, "the full list", func() bool {
		p := w.hub.Players(w.server)
		return len(p) == 3 && p[1].Name == "Carol"
	})

	// The mission ends: ticks stop, on purpose.
	say(t, core, "event", `["mission_end"]`)
	eventually(t, "the mission's end", func() bool { return w.status().State == server.AgentConnected })
	if st := w.status(); st.Players != 2 || st.Mission != "" {
		t.Errorf("between missions the connected players still count: %+v", st)
	}
	w.advance(time.Hour)
	w.hub.check()
	if n := w.count(&w.raised, problems.KindServerFrozen); n != 0 {
		t.Errorf("a server between missions was called frozen")
	}

	// The server stops: nothing is known or shown any more.
	w.mu.Lock()
	delete(w.running, w.server)
	w.mu.Unlock()
	w.advance(time.Minute)
	w.hub.check()
	if view := *w.hub.view.Load(); len(view) != 0 {
		t.Errorf("a stopped server still has a status: %+v", view)
	}
	if len(w.hub.Players(w.server)) != 0 {
		t.Error("a stopped server still has players")
	}
}

func TestFrozenServerIsNoticedAndRecovers(t *testing.T) {
	w := newWorld(t)
	core := w.launch()
	say(t, core, "mission", `["op.Altis","Altis"]`)
	say(t, core, "tick", `[50,40,5,0,80,10]`)
	eventually(t, "the tick", func() bool { return w.status().State == server.AgentPlaying })

	w.advance(4 * time.Minute)
	w.hub.check()
	if st := w.status(); st.State != server.AgentPlaying || len(w.raised) != 0 {
		t.Fatalf("four quiet minutes are not frozen yet: %+v, raised %v", st, w.raised)
	}
	w.advance(2 * time.Minute)
	w.hub.check()
	w.hub.check()
	if st := w.status(); st.State != server.AgentFrozen {
		t.Fatalf("after six quiet minutes: %+v", st)
	}
	if w.count(&w.raised, problems.KindServerFrozen) != 1 || w.count(&w.events, EventFrozen) != 1 {
		t.Errorf("raised %v, events %v", w.raised, w.events)
	}
	// A frozen server's player count is the last one heard, not a reason to
	// restart "because it is empty".
	if _, known := w.hub.PlayerCount(w.server); known {
		t.Error("a frozen server's player count is offered as known")
	}
	// Nothing can be asked of a game loop that does not turn.
	if _, err := w.hub.Send(w.server, "ping", nil, 50*time.Millisecond); err != ErrNoMission {
		t.Errorf("Send to a frozen server: %v", err)
	}

	say(t, core, "tick", `[45,30,5,0,80,400]`)
	eventually(t, "the recovery", func() bool { return w.status().State == server.AgentPlaying })
	if w.count(&w.resolved, problems.KindServerFrozen) == 0 || w.count(&w.events, EventUnfrozen) != 1 {
		t.Errorf("resolved %v, events %v", w.resolved, w.events)
	}
}

func TestAddonThatNeverReportsIn(t *testing.T) {
	w := newWorld(t)
	core := w.launch()

	w.advance(4 * time.Minute)
	w.hub.check()
	if len(w.raised) != 0 {
		t.Fatalf("a server may take minutes to load: %v", w.raised)
	}
	w.advance(2 * time.Minute)
	w.hub.check()
	w.hub.check()
	if w.count(&w.raised, problems.KindAgentMissing) != 1 {
		t.Fatalf("raised: %v", w.raised)
	}
	if st := w.status(); st.State != server.AgentWaiting {
		t.Errorf("status: %+v", st)
	}

	// It reports in after all.
	say(t, core, "boot", `[220]`)
	eventually(t, "the hello", func() bool { return w.status().State == server.AgentConnected })
	if w.count(&w.resolved, problems.KindAgentMissing) == 0 {
		t.Errorf("resolved: %v", w.resolved)
	}
}

func TestServersThatDoNotGetTheAddon(t *testing.T) {
	w := newWorld(t)
	srv, _ := database.GetServer(w.server)
	w.start()

	w.enabled[w.server] = false
	if mod := w.hub.ServerMod(srv); mod != "" {
		t.Errorf("switched off, yet ServerMod = %q", mod)
	}
	if st := w.status(); st.State != server.AgentOff || st.Reason == "" {
		t.Errorf("status when switched off: %+v", st)
	}
	// Switched off is not "missing".
	w.advance(time.Hour)
	w.hub.check()
	if len(w.raised) != 0 {
		t.Errorf("raised for a server that has the add-on switched off: %v", w.raised)
	}

	w.enabled[w.server] = true
	srv.ServerBinary = "arma3server.exe"
	if mod := w.hub.ServerMod(srv); mod != "" {
		t.Errorf("32-bit binary, yet ServerMod = %q", mod)
	}
	srv.ServerBinary = "arma3server_x64.exe"
	if mod := w.hub.ServerMod(srv); mod != "ideal_agent" {
		t.Errorf("64-bit binary: ServerMod = %q", mod)
	}

	w.hub.available = func() (bool, string) {
		return false, "this build of Ideal was made without the server add-on's library"
	}
	if mod := w.hub.ServerMod(srv); mod != "" {
		t.Errorf("no library, yet ServerMod = %q", mod)
	}
	if st := w.status(); st.State != server.AgentUnavailable || !strings.HasPrefix(st.Reason, "This build") {
		t.Errorf("status without the library: %+v", st)
	}
}

func TestPrepareFillsTheCommandPasswordAndKeepsOnlyTheTokensHash(t *testing.T) {
	w := newWorld(t)
	srv, _ := database.GetServer(w.server)
	env, err := w.hub.Prepare(srv, server.InstanceDir(srv.Slug))
	if err != nil {
		t.Fatal(err)
	}
	var token string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, agentproto.EnvToken+"="); ok {
			token = v
		}
	}
	if len(token) < 40 {
		t.Fatalf("token: %q", token)
	}
	cfg, _ := server.ReadConfigFile("main", "server.cfg")
	if !strings.Contains(cfg, `hostname = "Main";`) || strings.Contains(cfg, `serverCommandPassword = "";`) || !strings.Contains(cfg, "serverCommandPassword = \"") {
		t.Errorf("server.cfg after the launch:\n%s", cfg)
	}
	// A second launch leaves the password it made, and replaces the token.
	env2, _ := w.hub.Prepare(srv, server.InstanceDir(srv.Slug))
	if cfg2, _ := server.ReadConfigFile("main", "server.cfg"); cfg2 != cfg {
		t.Error("a second launch changed server.cfg again")
	}
	if strings.Join(env2, " ") == strings.Join(env, " ") {
		t.Error("two launches got the same token")
	}
	if _, ok := w.hub.serverForToken(token); ok {
		t.Error("the previous launch's token still works")
	}
	if id, err := database.AgentServerByTokenHash(hashToken(token)); err == nil {
		t.Errorf("the old token's hash is still stored (server %d)", id)
	}
}

func post(t *testing.T, url, host, token, origin, body string) int {
	t.Helper()
	req, _ := http.NewRequest("POST", url, strings.NewReader(body))
	if host != "" {
		req.Host = host
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestListenerLetsOnlyALaunchedServerIn(t *testing.T) {
	w := newWorld(t)
	srv, _ := database.GetServer(w.server)
	env, _ := w.hub.Prepare(srv, server.InstanceDir(srv.Slug))
	var token string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, agentproto.EnvToken+"="); ok {
			token = v
		}
	}
	url := w.srv.URL + agentproto.PathHello
	hello := fmt.Sprintf(`{"proto":%d,"ext":"1.0.0","server":%d,"pid":1}`, agentproto.Version, w.server)

	cases := []struct {
		name                      string
		host, token, origin, body string
		want                      int
	}{
		{"no token", "", "", "", hello, http.StatusUnauthorized},
		{"a wrong token", "", "not-the-token", "", hello, http.StatusUnauthorized},
		// A web page that points a name of its own at 127.0.0.1.
		{"another host name", "evil.example:" + strings.Split(w.srv.URL, ":")[2], token, "", hello, http.StatusForbidden},
		{"a browser's request", "", token, "http://evil.example", hello, http.StatusForbidden},
		{"another server's id", "", token, "", fmt.Sprintf(`{"proto":%d,"server":%d}`, agentproto.Version, w.server+1), http.StatusForbidden},
		{"another protocol", "", token, "", fmt.Sprintf(`{"proto":99,"server":%d}`, w.server), http.StatusBadRequest},
		{"not JSON", "", token, "", "hello?", http.StatusBadRequest},
		{"oversized", "", token, "", `{"ext":"` + strings.Repeat("x", agentproto.MaxBody) + `"}`, http.StatusBadRequest},
		{"the launched server", "", token, "", hello, http.StatusOK},
	}
	for _, c := range cases {
		if got := post(t, url, c.host, c.token, c.origin, c.body); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	// Reports for a session that does not exist are refused in a way the
	// add-on understands as "say hello again".
	if got := post(t, w.srv.URL+agentproto.PathUp, "", token, "", `{"session":"nope","seq":1,"messages":[]}`); got != http.StatusConflict {
		t.Errorf("unknown session: %d", got)
	}
}

func TestCommandRoundTrip(t *testing.T) {
	w := newWorld(t)
	core := w.launch()

	if _, err := w.hub.Send(w.server+5, "ping", nil, time.Second); err != ErrNotConnected {
		t.Errorf("Send to a server without an add-on: %v", err)
	}
	say(t, core, "boot", `[220]`)
	eventually(t, "the hello", func() bool { return w.status().State == server.AgentConnected })
	if _, err := w.hub.Send(w.server, "ping", nil, time.Second); err != ErrNoMission {
		t.Errorf("Send between missions: %v", err)
	}
	say(t, core, "mission", `["op.Altis","Altis"]`)
	say(t, core, "tick", `[50,40,1,0,10,5]`)
	eventually(t, "the mission", func() bool { return w.status().State == server.AgentPlaying })

	type outcome struct {
		res CommandResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := w.hub.Send(w.server, "say", []any{`hello "all"`, 3.0}, 5*time.Second)
		done <- outcome{res, err}
	}()

	// The game's side: fetch, carry out, report. The first thing waiting is
	// Ideal's own request, made when the add-on connected, for the whole
	// picture; nobody waits for its answer.
	var got []string
	eventually(t, "the command to reach the game", func() bool {
		if out := core.Handle("poll", nil, 10240); out != "" {
			got = append(got, out)
		}
		return len(got) == 2
	})
	if got[0] != `0[1,"resync",[]]` || got[1] != `0[2,"say",["hello ""all""",3]]` {
		t.Fatalf("the game was handed %q", got)
	}
	say(t, core, "result", `[1,true,""]`)
	say(t, core, "result", `[2,true,"said"]`)
	answer := <-done
	if answer.err != nil || !answer.res.OK || answer.res.Value != "said" {
		t.Fatalf("result: %+v", answer)
	}

	// A command nobody answers gives up, and is not delivered late.
	if _, err := w.hub.Send(w.server, "ping", nil, 30*time.Millisecond); err != ErrTimeout {
		t.Errorf("unanswered command: %v", err)
	}
}

// Ideal restarts while the server keeps running. The add-on's token still
// opens the door, and the picture is rebuilt from what it reports next.
func TestServerOutlivesARestartOfIdeal(t *testing.T) {
	w := newWorld(t)
	core := w.launch()
	say(t, core, "mission", `["op.Altis","Altis"]`)
	say(t, core, "tick", `[50,40,3,0,10,5]`)
	eventually(t, "the tick", func() bool { return w.status().State == server.AgentPlaying })

	// A new hub on the same database and, as it would be, the same port. The
	// old listener goes down with a request for commands still held open.
	old := w.srv.Listener.Addr().String()
	w.srv.CloseClientConnections()
	w.srv.Close()
	w.srv = nil
	w.hub = w.newHubOn(old)

	if st := w.status(); st.State != server.AgentWaiting {
		t.Fatalf("right after the restart: %+v", st)
	}
	// The add-on's next reports: it is told its session is gone, says hello
	// again, and the tick and the half-minute resend bring the picture back.
	say(t, core, "tick", `[49,40,3,0,10,6]`)
	say(t, core, "mission", `["op.Altis","Altis"]`)
	eventually(t, "the picture to come back", func() bool {
		st := w.status()
		return st.State == server.AgentPlaying && st.Players == 3 && st.Mission == "op.Altis"
	})
	// The server was running all along; it is not "missing its add-on".
	if len(w.raised) != 0 {
		t.Errorf("raised: %v", w.raised)
	}
}

// newHubOn is newHub listening on a given address.
func (w *world) newHubOn(addr string) *Hub {
	h := w.newHub()
	w.srv.CloseClientConnections()
	w.srv.Close()
	var ln net.Listener
	var err error
	for i := 0; i < 50; i++ {
		if ln, err = net.Listen("tcp", addr); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		w.t.Fatalf("could not listen on %s again: %v", addr, err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	w.srv = &httptest.Server{Listener: ln, Config: &http.Server{Handler: h.Handler(port)}}
	w.srv.Start()
	w.t.Cleanup(w.srv.Close)
	h.mu.Lock()
	h.url = "http://" + addr
	h.mu.Unlock()
	return h
}

// The history asks what a server reports right now. What is not known comes
// back as nil, never as a zero that a chart would draw.
func TestReadingTellsUnknownFromZero(t *testing.T) {
	w := newWorld(t)
	if fps, fpsMin, players := w.hub.Reading(w.server); fps != nil || fpsMin != nil || players != nil {
		t.Fatal("a server nobody has heard of has a reading")
	}
	core := w.launch()
	say(t, core, "boot", "[220]")
	eventually(t, "the hello", func() bool { return w.status().State == server.AgentConnected })
	// Connected, between missions: an empty server has 0 players, and no frame rate.
	if fps, _, players := w.hub.Reading(w.server); fps != nil || players == nil || *players != 0 {
		t.Fatalf("between missions: fps %v, players %v", fps, players)
	}
	say(t, core, "mission", "[\"op.Altis\",\"Altis\"]")
	say(t, core, "tick", "[48.5,31,4,1,60,12]")
	eventually(t, "the mission", func() bool { return w.status().State == server.AgentPlaying })
	fps, fpsMin, players := w.hub.Reading(w.server)
	if fps == nil || *fps != 48.5 || fpsMin == nil || *fpsMin != 31 || players == nil || *players != 4 {
		t.Fatalf("in a mission: %v %v %v", fps, fpsMin, players)
	}
	// Frozen: the last frame rate is stale and is not passed on.
	w.advance(10 * time.Minute)
	w.hub.check()
	if w.status().State != server.AgentFrozen {
		t.Fatalf("state %q", w.status().State)
	}
	if fps, _, players := w.hub.Reading(w.server); fps != nil || players != nil {
		t.Errorf("a frozen server has a reading: fps %v, players %v", fps, players)
	}
}
