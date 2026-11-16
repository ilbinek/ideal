package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"arma3modmanager/internal/agentext"
)

// addon plays the server add-on inside the stand-in: what the add-on's scripts
// would do in the real game, done here in Go, through the same extension core
// the real library is built from. It shows that Ideal installed the add-on,
// passed the server mod and the environment, and understands what comes back.
// It does not run a line of the real scripts; only the game can.
type addon struct {
	core *agentext.Core
	say  func(format string, args ...any)

	mission string
	// players are the numbers of the pretend players who are connected.
	players []int
	frozen  bool
	// password is the serverCommandPassword of the config the server was
	// started with; server commands are only taken with it, as in the game.
	password string
	locked   bool
	// quit is set when a server command asked the server to shut down.
	quit      bool
	ticks     int
	rosterGen int
	partial   string
}

const gameBuffer = 10240

// findAddon looks for the installed add-on in the server mods, as the game
// would: its PBO and, next to it, the extension library for this system.
func findAddon(serverMods []string) (dir string, ok bool) {
	lib := "ideal_agent_x64.so"
	if os.PathSeparator == '\\' {
		lib = "ideal_agent_x64.dll"
	}
	for _, mod := range serverMods {
		if _, err := os.Stat(filepath.Join(mod, "addons", "ideal_agent.pbo")); err != nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(mod, lib)); err != nil {
			continue
		}
		return mod, true
	}
	return "", false
}

var commandPasswordLine = regexp.MustCompile(`(?im)^\s*serverCommandPassword\s*=\s*"([^"]*)"\s*;`)

func startAddon(serverMods []string, config string, say func(string, ...any)) *addon {
	dir, ok := findAddon(serverMods)
	if !ok {
		return nil
	}
	cfg := agentext.ConfigFromEnv()
	if cfg.URL == "" {
		say("[IDEAL] The add-on is in %s, but this server was not started by Ideal.", dir)
		return nil
	}
	a := &addon{core: agentext.New(cfg), say: say}
	if data, err := os.ReadFile(config); err == nil {
		if m := commandPasswordLine.FindSubmatch(data); m != nil {
			a.password = string(m[1])
		}
	}
	say("[IDEAL] Agent extension %s loaded.", a.core.Handle("version", nil, gameBuffer))
	a.up("boot", `[220,152984,"fakearma","x64"]`)
	return a
}

func (a *addon) up(kind, data string) {
	if out := a.core.Handle("up", []string{`"` + kind + `"`, data}, gameBuffer); out != "" {
		a.say("[IDEAL] up %s: %s", kind, out)
	}
}

func uid(n int) string { return fmt.Sprintf("7656119800000%04d", n) }

func (a *addon) startMission(name string) {
	a.mission, a.ticks = name, 0
	a.say("Mission %s read from bank.", name)
	a.up("mission", fmt.Sprintf(`["%s","Altis"]`, strings.ReplaceAll(name, `"`, `""`)))
}

func (a *addon) endMission() {
	if a.mission == "" {
		return
	}
	a.say("Mission %s ended.", a.mission)
	a.mission = ""
	a.up("event", `["mission_end"]`)
}

// setPlayers makes players 1 to n the ones who are connected.
func (a *addon) setPlayers(n int) {
	for i := 1; i <= n; i++ {
		if !slices.Contains(a.players, i) {
			a.connect(i)
		}
	}
	for _, i := range slices.Clone(a.players) {
		if i > n {
			a.disconnect(i)
		}
	}
}

func (a *addon) connect(i int) {
	if a.locked {
		a.say("Player Player %d was turned away: the server is locked.", i)
		return
	}
	if banned, _ := os.ReadFile("ban.txt"); strings.Contains(string(banned), uid(i)) {
		a.say("Player Player %d was turned away: banned.", i)
		return
	}
	a.players = append(a.players, i)
	slices.Sort(a.players)
	a.up("event", fmt.Sprintf(`["connected","%s","Player %d",%d]`, uid(i), i, i+2))
	a.say("Player Player %d connected (id=%s).", i, uid(i))
}

func (a *addon) disconnect(i int) {
	a.players = slices.DeleteFunc(a.players, func(p int) bool { return p == i })
	a.up("event", fmt.Sprintf(`["disconnected","%s","Player %d",%d]`, uid(i), i, i+2))
	a.say("Player Player %d disconnected.", i)
}

// byUID returns the number of the connected player with that Steam id, or 0.
func (a *addon) byUID(id string) int {
	for _, i := range a.players {
		if uid(i) == id {
			return i
		}
	}
	return 0
}

// pretendToRun answers code from Ideal's console. A stand-in cannot run
// script, so it gives the code back as a string, which is enough to try the
// way there and back: "nil" answers with no value, and an answer over 8,000
// characters is cut, as the add-on's script cuts it.
func (a *addon) pretendToRun(code string) string {
	a.say("[IDEAL] console code, %d characters (not run: this is a stand-in)", len(code))
	if strings.TrimSpace(code) == "nil" {
		return `["",false,true]`
	}
	text := `"` + strings.ReplaceAll(code, `"`, `""`) + `"`
	cut := false
	if runes := []rune(text); len(runes) > 8000 {
		text, cut = string(runes[:8000]), true
	}
	return fmt.Sprintf(`["%s",%t,false]`, strings.ReplaceAll(text, `"`, `""`), cut)
}

// serverCommand does what the game does with a server command given from a
// script: nothing without the right password, and otherwise as much of the
// command as a stand-in can.
func (a *addon) serverCommand(password, command string) bool {
	if a.password == "" || password != a.password {
		a.say("Server command refused: wrong password.")
		return false
	}
	verb, rest, _ := strings.Cut(command, " ")
	rest = strings.TrimSpace(rest)
	switch verb {
	case "#kick":
		if i := a.byUID(rest); i != 0 {
			a.say("Player Player %d kicked off by the admin.", i)
			a.disconnect(i)
		}
	case "#exec":
		if id, ok := strings.CutPrefix(rest, "ban "); ok {
			id = strings.Trim(id, `"`)
			f, err := os.OpenFile("ban.txt", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
			if err == nil {
				fmt.Fprintln(f, id)
				f.Close()
			}
			a.say("Player id %s banned.", id)
		}
	case "#lock":
		a.locked = true
		a.say("Server locked.")
	case "#unlock":
		a.locked = false
		a.say("Server unlocked.")
	case "#restart":
		name := a.mission
		a.endMission()
		a.startMission(name)
	case "#reassign":
		a.say("Everyone is back at the role selection.")
	case "#missions":
		a.endMission()
	case "#mission":
		name, _, _ := strings.Cut(rest, " ")
		a.endMission()
		a.startMission(name)
	case "#shutdown":
		a.say("Shutdown asked for by server command.")
		a.quit = true
	default:
		a.say("Unknown server command %s", command)
	}
	return true
}

// tick is what the add-on's scripts do once a second while a mission runs.
func (a *addon) tick(uptime float64) {
	if a.mission == "" || a.frozen {
		return
	}
	a.ticks++
	a.up("tick", fmt.Sprintf(`[%.1f,%.1f,%d,0,%d,%.1f]`, 48.0+float64(a.ticks%5), 30.0, len(a.players), 40+len(a.players)*2, uptime))
	if a.ticks%30 == 1 {
		a.sendPicture()
	}
	a.poll()
}

// sendPicture sends the mission and the full list of who is connected.
func (a *addon) sendPicture() {
	a.up("mission", fmt.Sprintf(`["%s","Altis"]`, a.mission))
	rows := make([]string, 0, len(a.players))
	for _, i := range a.players {
		rows = append(rows, fmt.Sprintf(`["%s","Player %d",%d,false,0]`, uid(i), i, i+2))
	}
	a.rosterGen++
	a.up("players", fmt.Sprintf(`[%d,true,[%s]]`, a.rosterGen, strings.Join(rows, ",")))
}

// poll fetches what Ideal asked for and answers it.
func (a *addon) poll() {
	for n := 0; n < 8; n++ {
		out := a.core.Handle("poll", nil, gameBuffer)
		if out == "" {
			return
		}
		a.partial += out[1:]
		if out[0] != '0' {
			continue
		}
		cmd, err := agentext.ParseArray(a.partial)
		a.partial = ""
		if err != nil || len(cmd) != 3 {
			continue
		}
		id, _ := cmd[0].(float64)
		name, _ := cmd[1].(string)
		args, _ := cmd[2].([]any)
		word := func(i int) string {
			if i < len(args) {
				s, _ := args[i].(string)
				return s
			}
			return ""
		}
		a.say("[IDEAL] command %s", name)
		switch name {
		case "say":
			a.say("(chat, to everyone) %s", word(0))
			a.up("result", fmt.Sprintf(`[%d,true,""]`, int(id)))
		case "sqf":
			a.up("result", fmt.Sprintf(`[%d,true,%s]`, int(id), a.pretendToRun(word(0))))
		case "servercmd":
			// The answer first, as in the game: after #shutdown there is
			// nobody left to send it.
			if a.serverCommand(word(0), word(1)) {
				a.up("result", fmt.Sprintf(`[%d,true,""]`, int(id)))
			} else {
				a.up("result", fmt.Sprintf(`[%d,false,"refused"]`, int(id)))
			}
		case "ping":
			a.up("result", fmt.Sprintf(`[%d,true,%d]`, int(id), a.ticks))
		case "resync":
			a.sendPicture()
			a.up("result", fmt.Sprintf(`[%d,true,""]`, int(id)))
		default:
			a.up("result", fmt.Sprintf(`[%d,false,"fakearma does not know the command '%s'."]`, int(id), name))
		}
	}
}
