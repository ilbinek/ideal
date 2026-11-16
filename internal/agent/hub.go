// Package agent is Ideal's side of the server add-on: it hands a server its
// add-on and a token at launch, listens on the loopback interface for what the
// add-on reports, keeps the picture of each running server that results, and
// notices when a server that should be ticking has gone quiet.
package agent

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"arma3modmanager/internal/agentaddon"
	"arma3modmanager/internal/agentproto"
	"arma3modmanager/internal/database"
	"arma3modmanager/internal/problems"
	"arma3modmanager/internal/server"
)

const (
	// pollSeconds is how long a request for commands is held open.
	pollSeconds = 25
	// missingAfter is how long a started server may take to report in before
	// its add-on counts as missing. A modded server can need minutes to load.
	missingAfter = 5 * time.Minute
	// launchGrace is how long a server's state is kept although the server is
	// not (yet) running: it is created before the process is.
	launchGrace = 2 * time.Minute
	// maxRoster bounds the list of connected players kept per server.
	maxRoster = 512
)

// Player is someone connected to a server, as the add-on reports it.
type Player struct {
	UID  string `json:"uid"`
	Name string `json:"name"`
	// Headless marks a headless client; Admin is 0 (no), 1 (voted in) or 2 (logged in).
	Headless bool `json:"headless"`
	Admin    int  `json:"admin"`
}

// serverState is what is known about one server. Guarded by Hub.mu.
type serverState struct {
	id int
	// launchedAt is when Ideal last prepared a launch of this server; zero
	// when the server was already running when Ideal started.
	launchedAt time.Time

	session string
	helloAt time.Time
	ext     string
	seq     uint64 // last batch taken

	playing      bool
	mission      string
	world        string
	missionSince time.Time
	lastTick     time.Time
	fps, fpsMin  float64
	players      int
	headless     int
	units        int

	roster     map[string]Player
	rosterGen  float64
	rosterNext map[string]Player // the list being received, in parts

	frozen        bool
	missingRaised bool

	// cmdPassword is the serverCommandPassword this launch started with;
	// empty when Ideal did not see the launch.
	cmdPassword string

	// leaving notes the players Ideal is removing, for the player log.
	leaving map[string]leavingMark

	// Commands on their way to the game, and who waits for their results.
	nextCmd uint64
	pending []agentproto.Command
	waiters map[uint64]chan CommandResult
	// wake is closed and replaced whenever a waiting poll should look again.
	wake chan struct{}
}

// CommandResult is the game's answer to a command.
type CommandResult struct {
	OK    bool
	Value any
}

// Hub is the add-on's counterpart in Ideal.
type Hub struct {
	mu      sync.Mutex
	servers map[int]*serverState
	// tokens maps the hash of a launch token to its server.
	tokens map[string]int
	// url is the listener's address as a server process is to use it; empty
	// until the listener is up.
	url string

	view atomic.Pointer[map[int]server.AgentStatus]

	// wasRunning and lastPrune belong to the watch alone.
	wasRunning map[int]bool
	lastPrune  time.Time

	// What the hub needs from the rest of Ideal; tests replace them.
	now         func() time.Time
	running     func(serverID int) (bool, time.Time)
	broadcast   func()
	frozenAfter func() time.Duration
	enabled     func() map[int]bool
	raise       func(problems.Report)
	resolve     func(kind string, serverID int)
	addEvent    func(serverID int, kind, detail string)
	install     func(dir string) (bool, error)
	available   func() (bool, string)
	// cmdPassword reads a server's serverCommandPassword from its config.
	cmdPassword func(serverID int) string
}

// Default is the process-wide hub.
var Default = newHub()

func newHub() *Hub {
	h := &Hub{
		servers:    map[int]*serverState{},
		tokens:     map[string]int{},
		wasRunning: map[int]bool{},
		now:        time.Now,
		running:    server.Default.Running,
		broadcast: func() {
			server.Default.Broadcast()
		},
		frozenAfter: func() time.Duration {
			if s, err := database.GetAgentSettings(); err == nil && s.FrozenAfterSec > 0 {
				return time.Duration(s.FrozenAfterSec) * time.Second
			}
			return 5 * time.Minute
		},
		enabled: func() map[int]bool {
			m, err := database.AgentEnabledByServer()
			if err != nil {
				return map[int]bool{}
			}
			return m
		},
		raise: problems.Raise,
		resolve: func(kind string, serverID int) {
			problems.Resolve(kind, problems.SubjectServer, serverID)
		},
		addEvent: func(serverID int, kind, detail string) {
			if err := database.AddServerEvent(serverID, kind, string(server.ActorSystem), detail); err != nil {
				log.Printf("[AGENT] recording %s for server %d: %v", kind, serverID, err)
			}
		},
		install:     agentaddon.Install,
		available:   func() (bool, string) { return agentaddon.Available(), agentaddon.WhyUnavailable() },
		cmdPassword: commandPasswordFromConfig,
	}
	return h
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomID(bytes int) string {
	buf := make([]byte, bytes)
	if _, err := rand.Read(buf); err != nil {
		panic(fmt.Sprintf("no randomness available: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

func (h *Hub) stateLocked(serverID int) *serverState {
	st := h.servers[serverID]
	if st == nil {
		st = &serverState{id: serverID, roster: map[string]Player{}, waiters: map[uint64]chan CommandResult{}, wake: make(chan struct{})}
		h.servers[serverID] = st
	}
	return st
}

// wakeLocked makes every poll that waits on this server look again.
func (st *serverState) wakeLocked() {
	close(st.wake)
	st.wake = make(chan struct{})
}

// endSessionLocked forgets a session: its commands will never be answered.
func (st *serverState) endSessionLocked(why string) {
	for id, ch := range st.waiters {
		ch <- CommandResult{OK: false, Value: why}
		delete(st.waiters, id)
	}
	st.pending = nil
	st.session = ""
	st.seq = 0
	st.nextCmd = 0
	st.wakeLocked()
}

// --- launch ---------------------------------------------------------------

// ServerMod implements server.Addon.
func (h *Hub) ServerMod(srv *database.Server) string {
	if ok, _ := h.usable(srv, h.enabled()); !ok {
		return ""
	}
	return agentaddon.ModDir
}

// usable says whether a server gets the add-on, and if not, in which state
// and why that shows.
func (h *Hub) usable(srv *database.Server, enabled map[int]bool) (ok bool, status server.AgentStatus) {
	if on, known := enabled[srv.ID]; known && !on {
		return false, server.AgentStatus{State: server.AgentOff, Reason: "The add-on is switched off for this server."}
	}
	if ok, why := h.available(); !ok {
		return false, server.AgentStatus{State: server.AgentUnavailable, Reason: sentence(why)}
	}
	// The library exists for the 64-bit server only, and a 32-bit one would
	// not even look for it.
	if bin := strings.ToLower(strings.TrimSpace(srv.ServerBinary)); bin != "" && !strings.Contains(bin, "x64") {
		return false, server.AgentStatus{State: server.AgentUnavailable, Reason: "The add-on needs the 64-bit server binary; this server is set to " + srv.ServerBinary + "."}
	}
	return true, server.AgentStatus{}
}

func sentence(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

// Prepare implements server.Addon: it puts the add-on into the server's
// folder and issues the token this launch proves itself with. Only the token's
// hash is kept, so the token exists in the server process's environment and
// nowhere else.
func (h *Hub) Prepare(srv *database.Server, instanceDir string) ([]string, error) {
	h.mu.Lock()
	url := h.url
	h.mu.Unlock()
	if url == "" {
		return nil, errors.New("the add-on's listener is not running")
	}
	if _, err := h.install(filepath.Join(instanceDir, agentaddon.ModDir)); err != nil {
		return nil, fmt.Errorf("install the add-on: %w", err)
	}
	// The add-on's admin commands need this password to exist. A failure here
	// only costs those commands, not the add-on.
	cmdPassword, err := server.EnsureServerCommandPassword(srv.Slug)
	if err != nil {
		log.Printf("[AGENT] could not make sure server %d has a serverCommandPassword: %v", srv.ID, err)
	}

	token := randomID(32)
	hash := hashToken(token)
	if err := database.SetAgentToken(srv.ID, hash, h.now().Unix()); err != nil {
		return nil, fmt.Errorf("store the add-on's token: %w", err)
	}

	h.mu.Lock()
	for old, id := range h.tokens {
		if id == srv.ID {
			delete(h.tokens, old)
		}
	}
	h.tokens[hash] = srv.ID
	st := h.stateLocked(srv.ID)
	st.endSessionLocked("the server was restarted")
	*st = serverState{id: srv.ID, launchedAt: h.now(), roster: map[string]Player{}, waiters: map[uint64]chan CommandResult{}, wake: st.wake, cmdPassword: cmdPassword}
	h.mu.Unlock()
	h.resolve(problems.KindAgentMissing, srv.ID)
	h.resolve(problems.KindServerFrozen, srv.ID)

	return []string{
		agentproto.EnvURL + "=" + url,
		agentproto.EnvToken + "=" + token,
		fmt.Sprintf("%s=%d", agentproto.EnvServer, srv.ID),
	}, nil
}

// serverForToken returns the server a bearer token belongs to.
func (h *Hub) serverForToken(token string) (int, bool) {
	if token == "" {
		return 0, false
	}
	hash := hashToken(token)
	h.mu.Lock()
	id, ok := h.tokens[hash]
	h.mu.Unlock()
	if ok {
		return id, true
	}
	// Ideal was restarted while the server kept running: the hash is in the
	// database, not in memory.
	id, err := database.AgentServerByTokenHash(hash)
	if err != nil {
		return 0, false
	}
	h.mu.Lock()
	h.tokens[hash] = id
	h.mu.Unlock()
	return id, true
}

// --- what the add-on reports ----------------------------------------------

// hello opens a session for a server, replacing any it had.
func (h *Hub) hello(serverID int, in agentproto.Hello) agentproto.HelloReply {
	h.mu.Lock()
	st := h.stateLocked(serverID)
	if st.session != "" {
		st.endSessionLocked("the add-on connected anew")
	}
	st.session = randomID(12)
	st.helloAt = h.now()
	st.ext = in.Ext
	// A new session knows nothing of the mission yet; the add-on says so
	// within its next half minute if one runs.
	st.playing, st.frozen = false, false
	st.lastTick = time.Time{}
	wasMissing := st.missingRaised
	st.missingRaised = false
	// Ask for the whole picture at once. If a mission runs, the add-on fetches
	// this within a second and sends the mission and who is connected; if
	// none runs, nothing fetches it and there is nothing to send. Nobody waits
	// for the answer.
	st.nextCmd++
	st.pending = append(st.pending, agentproto.Command{ID: st.nextCmd, Name: "resync", Args: []any{}})
	session := st.session
	h.mu.Unlock()

	log.Printf("[AGENT] server %d: add-on %s connected (pid %d)", serverID, in.Ext, in.PID)
	if wasMissing {
		h.resolve(problems.KindAgentMissing, serverID)
	}
	h.resolve(problems.KindServerFrozen, serverID)
	h.publish()
	return agentproto.HelloReply{Proto: agentproto.Version, Session: session, PollSeconds: pollSeconds}
}

var errUnknownSession = errors.New("unknown session")

// up takes a batch of reports. A batch that was taken before (the add-on did
// not get the answer and sent it again) is acknowledged without effect.
func (h *Hub) up(serverID int, batch agentproto.UpBatch) error {
	var after []func()
	h.mu.Lock()
	st := h.servers[serverID]
	if st == nil || st.session == "" || st.session != batch.Session {
		h.mu.Unlock()
		return errUnknownSession
	}
	if batch.Seq != 0 && batch.Seq <= st.seq {
		h.mu.Unlock()
		return nil
	}
	st.seq = batch.Seq
	if batch.Dropped > 0 {
		log.Printf("[AGENT] server %d: the add-on dropped %d report(s) while Ideal was not listening", serverID, batch.Dropped)
	}
	changed := false
	for _, m := range batch.Messages {
		c, fn := h.applyLocked(st, m)
		changed = changed || c
		if fn != nil {
			after = append(after, fn)
		}
	}
	h.mu.Unlock()

	for _, fn := range after {
		fn()
	}
	if changed {
		h.publish()
	}
	return nil
}

func num(data []any, i int) float64 {
	if i < len(data) {
		if f, ok := data[i].(float64); ok {
			return f
		}
	}
	return 0
}

func text(data []any, i int) string {
	if i < len(data) {
		if s, ok := data[i].(string); ok {
			return s
		}
	}
	return ""
}

func flag(data []any, i int) bool {
	if i < len(data) {
		if b, ok := data[i].(bool); ok {
			return b
		}
	}
	return false
}

// applyLocked takes one report. changed says whether what the UI shows of the
// server changed in a way worth pushing at once; after, when set, is to be run
// without the lock (it writes to the database).
func (h *Hub) applyLocked(st *serverState, m agentproto.Message) (changed bool, after func()) {
	now := h.now()
	switch m.Kind {
	case "tick":
		// [fps, fpsMin, players, headless, units, missionTime]
		st.lastTick = now
		st.fps, st.fpsMin = num(m.Data, 0), num(m.Data, 1)
		players, headless := int(num(m.Data, 2)), int(num(m.Data, 3))
		changed = players != st.players || headless != st.headless
		st.players, st.headless, st.units = players, headless, int(num(m.Data, 4))
		if !st.playing {
			st.playing, st.missionSince, changed = true, now, true
		}
		if st.frozen {
			st.frozen, changed = false, true
			id := st.id
			after = func() {
				h.resolve(problems.KindServerFrozen, id)
				h.addEvent(id, EventUnfrozen, "the game loop is ticking again")
			}
		}

	case "mission":
		// [missionName, worldName]
		mission, world := text(m.Data, 0), text(m.Data, 1)
		if !st.playing || mission != st.mission || world != st.world {
			if !st.playing || mission != st.mission {
				st.missionSince = now
			}
			st.playing, st.mission, st.world, changed = true, mission, world, true
		}

	case "event":
		switch text(m.Data, 0) {
		case "connected":
			// ["connected", uid, name, owner]. The server announces itself
			// this way too, without a Steam id.
			uid, name := text(m.Data, 1), text(m.Data, 2)
			if uid == "" || name == "__SERVER__" || len(st.roster) >= maxRoster {
				break
			}
			p := st.roster[uid]
			p.UID, p.Name, p.Headless = uid, name, strings.HasPrefix(uid, "HC")
			st.roster[uid] = p
			if !p.Headless {
				id, mission := st.id, st.mission
				after = func() { playerJoined(id, uid, name, mission, now) }
			}
		case "disconnected":
			uid := text(m.Data, 1)
			delete(st.roster, uid)
			id, reason := st.id, st.takeLeavingLocked(uid, now, database.LeftByThemselves)
			after = func() { playerLeft(id, uid, reason, now) }
		case "admin":
			// ["admin", uid, name, loggedIn, votedIn]
			if p, ok := st.roster[text(m.Data, 1)]; ok {
				switch {
				case flag(m.Data, 3) && flag(m.Data, 4):
					p.Admin = 1
				case flag(m.Data, 3):
					p.Admin = 2
				default:
					p.Admin = 0
				}
				st.roster[p.UID] = p
			}
		case "mission_end":
			st.playing, st.frozen, changed = false, false, true
			st.lastTick = time.Time{}
			id := st.id
			after = func() { h.resolve(problems.KindServerFrozen, id) }
		}

	case "players":
		// [generation, last, [[uid, name, owner, headless, admin], …]]
		gen := num(m.Data, 0)
		if gen != st.rosterGen || st.rosterNext == nil {
			st.rosterGen, st.rosterNext = gen, map[string]Player{}
		}
		if len(m.Data) > 2 {
			rows, _ := m.Data[2].([]any)
			for _, r := range rows {
				row, _ := r.([]any)
				uid := text(row, 0)
				if uid == "" || len(st.rosterNext) >= maxRoster {
					continue
				}
				st.rosterNext[uid] = Player{UID: uid, Name: text(row, 1), Headless: flag(row, 3), Admin: int(num(row, 4))}
			}
		}
		if flag(m.Data, 1) {
			st.roster, st.rosterNext = st.rosterNext, nil
			// The whole list is in: the player log is brought in line with it.
			id, mission := st.id, st.mission
			roster := make([]Player, 0, len(st.roster))
			for _, p := range st.roster {
				roster = append(roster, p)
			}
			reasons := map[string]string{}
			for uid := range st.leaving {
				if _, still := st.roster[uid]; !still {
					reasons[uid] = st.takeLeavingLocked(uid, now, "")
				}
			}
			after = func() { reconcilePlayers(id, roster, mission, reasons, now) }
		}

	case "result":
		// [id, ok, value]
		id := uint64(num(m.Data, 0))
		if ch, ok := st.waiters[id]; ok {
			delete(st.waiters, id)
			var value any
			if len(m.Data) > 2 {
				value = m.Data[2]
			}
			ch <- CommandResult{OK: flag(m.Data, 1), Value: value}
		}
	}
	return changed, after
}

// History entries the hub writes.
const (
	EventFrozen   = "frozen"
	EventUnfrozen = "unfrozen"
)

// --- commands ---------------------------------------------------------------

// Errors of Send.
var (
	ErrNotConnected = errors.New("the server's add-on is not connected")
	ErrNoMission    = errors.New("no mission is running on the server, so the add-on cannot act")
	ErrTimeout      = errors.New("the server did not answer in time")
)

// Send asks a server's add-on to do something and waits for the answer. The
// add-on fetches commands from inside a running mission, once a second, so
// without a mission nothing would ever fetch this one.
func (h *Hub) Send(serverID int, name string, args []any, timeout time.Duration) (CommandResult, error) {
	h.mu.Lock()
	st := h.servers[serverID]
	if st == nil || st.session == "" {
		h.mu.Unlock()
		return CommandResult{}, ErrNotConnected
	}
	if !st.playing || st.frozen {
		h.mu.Unlock()
		return CommandResult{}, ErrNoMission
	}
	st.nextCmd++
	id := st.nextCmd
	ch := make(chan CommandResult, 1)
	st.waiters[id] = ch
	st.pending = append(st.pending, agentproto.Command{ID: id, Name: name, Args: args})
	st.wakeLocked()
	h.mu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res := <-ch:
		return res, nil
	case <-timer.C:
		h.mu.Lock()
		if cur := h.servers[serverID]; cur != nil {
			delete(cur.waiters, id)
			kept := cur.pending[:0]
			for _, c := range cur.pending {
				if c.ID != id {
					kept = append(kept, c)
				}
			}
			cur.pending = kept
		}
		h.mu.Unlock()
		return CommandResult{}, ErrTimeout
	}
}

// down returns the commands that wait for a session, after dropping those the
// add-on has acknowledged. wait is closed when it is worth asking again.
func (h *Hub) down(serverID int, poll agentproto.DownPoll) (cmds []agentproto.Command, wait <-chan struct{}, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.servers[serverID]
	if st == nil || st.session == "" || st.session != poll.Session {
		return nil, nil, errUnknownSession
	}
	kept := st.pending[:0]
	for _, c := range st.pending {
		if c.ID > poll.Ack {
			kept = append(kept, c)
		}
	}
	st.pending = kept
	return append([]agentproto.Command(nil), st.pending...), st.wake, nil
}

// --- what the rest of Ideal sees -------------------------------------------

// Players returns who is connected to a server, players first, by name.
func (h *Hub) Players(serverID int) []Player {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.servers[serverID]
	if st == nil {
		return []Player{}
	}
	out := make([]Player, 0, len(st.roster))
	for _, p := range st.roster {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Headless != out[j].Headless {
			return !out[i].Headless
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// PlayerCount implements what server.SetPlayerCounter wants: how many players
// a server has, if its add-on says. It reads the published view and takes no lock.
func (h *Hub) PlayerCount(serverID int) (int, bool) {
	view := h.view.Load()
	if view == nil {
		return 0, false
	}
	st, ok := (*view)[serverID]
	if !ok || (st.State != server.AgentPlaying && st.State != server.AgentConnected) {
		return 0, false
	}
	return st.Players, true
}

// decorate adds the add-on's status to a server's snapshot. Called with the
// server manager's lock held: it only reads the published view.
func (h *Hub) decorate(snap *server.StatusSnapshot) {
	view := h.view.Load()
	if view == nil {
		return
	}
	st, ok := (*view)[snap.ID]
	if !ok || (snap.Status != database.ServerStatusRunning && snap.Status != database.ServerStatusStarting) {
		return
	}
	snap.Agent = &st
}

// publish rebuilds the view the snapshots read, and pushes a snapshot when
// something an admin would want to see at once has changed.
func (h *Hub) publish() {
	servers, err := database.GetServers()
	if err != nil {
		return
	}
	next := make(map[int]server.AgentStatus, len(servers))
	enabled := h.enabled()
	h.mu.Lock()
	for i := range servers {
		srv := &servers[i]
		if running, _ := h.running(srv.ID); !running {
			continue
		}
		st := h.servers[srv.ID]
		if st == nil || st.session == "" {
			// Not reported in. Say why, if it never will.
			if ok, status := h.usable(srv, enabled); !ok {
				next[srv.ID] = status
			} else {
				next[srv.ID] = server.AgentStatus{State: server.AgentWaiting}
			}
			continue
		}
		status := server.AgentStatus{
			State:    server.AgentConnected,
			Players:  st.players,
			Headless: st.headless,
		}
		if !st.playing {
			// Between missions the tick's counts are stale; the list of who
			// is connected is what there is.
			status.Players, status.Headless = 0, 0
			for _, p := range st.roster {
				if p.Headless {
					status.Headless++
				} else {
					status.Players++
				}
			}
		} else {
			status.State = server.AgentPlaying
			if st.frozen {
				status.State = server.AgentFrozen
			}
			status.Mission, status.World = st.mission, st.world
			status.MissionSince = st.missionSince.Unix()
			status.Units, status.FPS, status.FPSMin = st.units, st.fps, st.fpsMin
			if !st.lastTick.IsZero() {
				status.LastTick = st.lastTick.Unix()
			}
		}
		next[srv.ID] = status
	}
	h.mu.Unlock()

	previous := h.view.Swap(&next)
	if previous == nil || worthPushing(*previous, next) {
		h.broadcast()
	}
}

// worthPushing compares two views by what an admin watches for. The frame
// rate changes every second and rides along with the regular snapshots.
func worthPushing(a, b map[int]server.AgentStatus) bool {
	if len(a) != len(b) {
		return true
	}
	for id, x := range a {
		y, ok := b[id]
		if !ok || x.State != y.State || x.Players != y.Players || x.Headless != y.Headless ||
			x.Mission != y.Mission || x.World != y.World || x.Reason != y.Reason {
			return true
		}
	}
	return false
}

// Reading returns what a server's add-on reports right now, for the history:
// the frame rate while a mission runs and its game loop turns, the number of
// players while the add-on is connected. A nil value is one that is not known,
// which is not the same as zero. It reads the published view and takes no lock.
func (h *Hub) Reading(serverID int) (fps, fpsMin *float64, players *int) {
	view := h.view.Load()
	if view == nil {
		return nil, nil, nil
	}
	st, ok := (*view)[serverID]
	if !ok {
		return nil, nil, nil
	}
	switch st.State {
	case server.AgentPlaying:
		fps, fpsMin = &st.FPS, &st.FPSMin
		fallthrough
	case server.AgentConnected:
		players = &st.Players
	}
	return fps, fpsMin, players
}
