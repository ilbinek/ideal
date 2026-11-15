package main

import (
	"fmt"
	"os"
	"path/filepath"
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

	mission   string
	players   int
	frozen    bool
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

func startAddon(serverMods []string, say func(string, ...any)) *addon {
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

func (a *addon) setPlayers(n int) {
	for i := a.players + 1; i <= n; i++ {
		a.up("event", fmt.Sprintf(`["connected","%s","Player %d",%d]`, uid(i), i, i+2))
		a.say("Player Player %d connected (id=%s).", i, uid(i))
	}
	for i := a.players; i > n; i-- {
		a.up("event", fmt.Sprintf(`["disconnected","%s","Player %d",%d]`, uid(i), i, i+2))
		a.say("Player Player %d disconnected.", i)
	}
	a.players = n
}

// tick is what the add-on's scripts do once a second while a mission runs.
func (a *addon) tick(uptime float64) {
	if a.mission == "" || a.frozen {
		return
	}
	a.ticks++
	a.up("tick", fmt.Sprintf(`[%.1f,%.1f,%d,0,%d,%.1f]`, 48.0+float64(a.ticks%5), 30.0, a.players, 40+a.players*2, uptime))
	if a.ticks%30 == 1 {
		a.sendPicture()
	}
	a.poll()
}

// sendPicture sends the mission and the full list of who is connected.
func (a *addon) sendPicture() {
	a.up("mission", fmt.Sprintf(`["%s","Altis"]`, a.mission))
	rows := make([]string, 0, a.players)
	for i := 1; i <= a.players; i++ {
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
		a.say("[IDEAL] command %s", name)
		switch name {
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
