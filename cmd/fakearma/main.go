// Command fakearma stands in for an Arma 3 dedicated server where the real one
// cannot run: on a developer's PC without the game installed, and in tests.
// It is not part of a release.
//
// Copied into a branch folder under the server binary's name
// (arma3server_x64.exe, arma3server_x64), Ideal starts it like the real thing.
// It takes the real server's arguments, holds the game port (UDP), writes an
// RPT file into the profiles folder the way the game names it, and exits when
// asked to close.
//
// A running fakearma is steered through a file named fakearma.ctl in its
// profiles folder, read once a second and removed when taken:
//
//	exit <code>     leave with that exit code
//	crash           write a crash dump stand-in and leave with code 0xC0000005
//	log <text>      write a line to the RPT
//
// When Ideal has put its server add-on into one of the -serverMod folders,
// fakearma also plays the add-on's part (see addon.go): it reports to Ideal as
// a server with a running mission would. More verbs steer that:
//
//	players <n>     that many pretend players are connected
//	endmission      the mission ends; the server idles
//	mission <name>  a mission starts
//	freeze          the game loop stops giving signs of life; the process stays
//	thaw            and starts again
//
// It also does what Ideal asks through the add-on: it writes messages to the
// players into the RPT, and obeys the server commands #kick, #exec ban (into
// ban.txt in its folder), #lock, #unlock, #restart, #missions, #mission and
// #shutdown, given the serverCommandPassword of its -config file.
// Code from Ideal's console is not run; it comes back as a string ("nil"
// comes back as no value).
package main

import (
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type options struct {
	port     int
	profiles string
	name     string
	config   string
	mods     []string
	srvMods  []string
}

func parseArgs(args []string) options {
	o := options{port: 2302, profiles: "profiles", name: "server"}
	for _, a := range args {
		a = strings.Trim(a, `"`)
		key, value, _ := strings.Cut(a, "=")
		switch strings.ToLower(key) {
		case "-port":
			if n, err := strconv.Atoi(value); err == nil {
				o.port = n
			}
		case "-profiles":
			o.profiles = value
		case "-name":
			o.name = value
		case "-config":
			o.config = value
		case "-mod":
			o.mods = splitList(value)
		case "-servermod":
			o.srvMods = splitList(value)
		}
	}
	return o
}

func splitList(v string) []string {
	var out []string
	for _, part := range strings.Split(v, ";") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func main() {
	o := parseArgs(os.Args[1:])
	if err := os.MkdirAll(o.profiles, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "fakearma:", err)
		os.Exit(2)
	}

	stamp := time.Now().Format("2006-01-02_15-04-05")
	rptPath := filepath.Join(o.profiles, "arma3server_x64_"+stamp+".rpt")
	rpt, err := os.OpenFile(rptPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fakearma:", err)
		os.Exit(2)
	}
	defer rpt.Close()
	say := func(format string, args ...any) {
		line := time.Now().Format("15:04:05") + " " + fmt.Sprintf(format, args...)
		fmt.Fprintln(rpt, line)
		fmt.Println(line)
	}

	exe, _ := os.Executable()
	fmt.Fprintf(rpt, "=====================================================================\n== %s\n== %s %s\n\nOriginal output filename: fakearma (a stand-in, not Arma 3)\n=====================================================================\n\n",
		exe, exe, strings.Join(os.Args[1:], " "))

	// The game port, which is what Ideal and the players look at.
	conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: o.port})
	if err != nil {
		say("Cannot bind game port %d: %v", o.port, err)
		os.Exit(1)
	}
	defer conn.Close()

	for _, m := range o.mods {
		say("Mod loaded: %s", m)
	}
	for _, m := range o.srvMods {
		say("Server mod loaded: %s", m)
	}
	say("Dedicated host created.")
	say("Host identity created.")
	say("Game Port: %d, Steam Query Port: %d", o.port, o.port+1)

	agent := startAddon(o.srvMods, o.config, say)
	if agent != nil {
		agent.startMission("fake_mission.Altis")
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	ctl := filepath.Join(o.profiles, "fakearma.ctl")
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for started := time.Now(); ; {
		select {
		case <-stop:
			say("Shutdown asked for after %s. Bye.", time.Since(started).Round(time.Second))
			return
		case <-tick.C:
		}
		if agent != nil {
			agent.tick(time.Since(started).Seconds())
			if agent.quit {
				// Long enough for the answer to the command to leave.
				time.Sleep(300 * time.Millisecond)
				say("Shut down after %s. Bye.", time.Since(started).Round(time.Second))
				return
			}
		}
		data, err := os.ReadFile(ctl)
		if err != nil {
			continue
		}
		_ = os.Remove(ctl)
		verb, rest, _ := strings.Cut(strings.TrimSpace(string(data)), " ")
		switch verb {
		case "exit":
			code, _ := strconv.Atoi(strings.TrimSpace(rest))
			say("Told to exit with code %d", code)
			rpt.Close()
			os.Exit(code)
		case "crash":
			say("Exception code: C0000005 ACCESS_VIOLATION at 00000000")
			_ = os.WriteFile(filepath.Join(o.profiles, "arma3server_x64_"+stamp+".mdmp"), []byte("not a real dump"), 0o644)
			rpt.Close()
			os.Exit(0xC0000005)
		case "log":
			say("%s", rest)
		}
		if agent == nil {
			continue
		}
		switch verb {
		case "players":
			n, _ := strconv.Atoi(strings.TrimSpace(rest))
			agent.setPlayers(max(n, 0))
		case "endmission":
			agent.endMission()
		case "mission":
			agent.endMission()
			agent.startMission(strings.TrimSpace(rest))
		case "freeze":
			say("(the game loop stops here; the process stays)")
			agent.frozen = true
		case "thaw":
			agent.frozen = false
		}
	}
}
