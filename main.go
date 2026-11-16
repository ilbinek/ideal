package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"arma3modmanager/internal/agent"
	"arma3modmanager/internal/applog"
	"arma3modmanager/internal/appupdate"
	"arma3modmanager/internal/auth"
	"arma3modmanager/internal/automation"
	"arma3modmanager/internal/config"
	"arma3modmanager/internal/contentver"
	"arma3modmanager/internal/database"
	"arma3modmanager/internal/depot"
	"arma3modmanager/internal/diskinfo"
	"arma3modmanager/internal/handlers"
	"arma3modmanager/internal/metricsdb"
	"arma3modmanager/internal/problems"
	"arma3modmanager/internal/queue"
	"arma3modmanager/internal/server"
	"arma3modmanager/internal/steam"
	"arma3modmanager/internal/updatecheck"
	"arma3modmanager/internal/utils"
	"arma3modmanager/internal/version"
	"arma3modmanager/web"
)

func main() {
	if len(os.Args) > 1 {
		os.Exit(runCommand(os.Args[1:]))
	}

	// First, so that everything logged from here on is kept: in memory for the
	// web UI and in logs/ideal.log, as well as on the console.
	applog.Install(filepath.Join(utils.DataRoot(), "logs"))

	// Load configuration
	if err := config.Load(); err != nil {
		log.Fatal("Failed to load configuration:", err)
	}

	// Initialize database
	if err := database.Init(); err != nil {
		log.Fatal("Failed to initialize database:", err)
	}
	defer database.Close()
	// An install from before passwords were hashed has its password in
	// config.json; take it over before anything can ask for it.
	auth.MigrateConfigPassword()
	handlers.RefreshLogSecrets()

	auth.StartSessionCleanup()
	auth.WarnIfSteamLoginUnconfigured()

	server.Init()

	// Nothing downloads yet, so whatever is in the staging folder was left by a
	// download that the last exit cut short. It would block the next one.
	contentver.ClearAllStaging()

	// Downloads and installs ask this before they write: will the disk keep the
	// free space set under Settings?
	depot.SetSpaceGuard(diskinfo.NewGuard(utils.DataRoot, func() uint64 {
		settings, err := database.GetMonitorSettings()
		if err != nil {
			return database.DefaultDiskReserveGB << 30
		}
		return uint64(settings.DiskReserveGB) << 30
	}))
	// Sizes of what was downloaded before sizes were recorded.
	go contentver.BackfillSizes()

	updatecheck.Default.Start()
	appupdate.Default.Start()

	log.Printf("[IDEAL] version: %s", version.Version)
	log.Printf("[IDEAL] data directory: %s", utils.DataRoot())

	// Initialize the built-in Steam (gosteam) token/state store.
	if err := steam.Default.Init(); err != nil {
		log.Fatal("Failed to initialize Steam store:", err)
	}

	// A working Steam session ends the "Steam login needed" problem, however it
	// came about.
	steam.Default.SetLoggedInHook(func() {
		// Downloads that were waiting for a login can go ahead.
		queue.Default.Resume()
		problems.Resolve(problems.KindSteamLogin, problems.SubjectSteam, 0)
	})

	// Ensure addons directory exists
	if err := utils.EnsureAddonsDirectory(); err != nil {
		log.Fatal("Failed to create addons directory:", err)
	}

	// Take up the downloads that were waiting when Ideal last stopped, and show
	// again the ones that had failed.
	queue.Default.Restore()

	if !auth.PasswordIsSet() {
		log.Printf("[IDEAL] No admin password has been set. Open the web UI to set one.\n" +
			"  Until then, whoever opens it first sets the password and becomes the admin,\n" +
			"  so do this before the port can be reached by anyone else.")
	}

	// Public mission downloads live under /dl/ so server slugs cannot collide with
	// SPA routes (/servers, /login, …) or /api/.
	missions := http.NewServeMux()
	missions.HandleFunc("GET /dl/{slug}/missions/{name}", handlers.PublicMissionDownloadHandler)

	app := http.NewServeMux()
	app.Handle("/api/", handlers.APIHandler())
	app.Handle("/", web.Handler())

	root := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			// Handler() only checks a match; ServeHTTP is required so PathValue
			// wildcards ({slug}, {name}) are populated on the request.
			if _, pattern := missions.Handler(r); pattern != "" {
				missions.ServeHTTP(w, r)
				return
			}
		}
		app.ServeHTTP(w, r)
	})

	// Listen address: defaults to all interfaces on the configured port.
	// Override with IDEAL_LISTEN (e.g. "127.0.0.1:8080") to bind loopback only,
	// which avoids the OS firewall prompt during local testing.
	addr := os.Getenv("IDEAL_LISTEN")
	if addr == "" {
		addr = ":" + config.AppConfig.Port
	}

	// Ideal is built with MPTCP disabled (godebug multipathtcp=0 in go.mod), so its
	// own listeners are plain TCP. Still warn when the host has MPTCP enabled, as
	// an unpatched kernel exposes any MPTCP listener to the CVE-2026-98432 exploit.
	if utils.HostMPTCPEnabled() {
		log.Printf("[IDEAL] WARNING: host has net.mptcp.enabled=1. If the kernel is not patched for\n" +
			"  CVE-2026-98432 (IPv4 TCP use-after-free; fixed in 5.10.272 / 5.15.223 / 6.1.190 /\n" +
			"  6.6.159 / 6.12.113 / 6.18.56 / 7.2.10+), MPTCP listeners on this host are exposed to\n" +
			"  the demonstrated exploit. Ideal itself is built with MPTCP disabled (godebug multipathtcp=0).")
	}

	// The server add-on's side of Ideal: before automation starts anything, so
	// that every server it starts gets its add-on, and after the servers still
	// running from before were taken up again, so that theirs can reconnect.
	if err := agent.Default.Start(); err != nil {
		log.Printf("[AGENT] the server add-on is off for this run: %v", err)
	}
	go server.CheckAdminPasswords()

	// The history of what each server used and how it ran. It has a file and
	// a process sampler of its own, and nothing else depends on it.
	history := server.NewProcSampler()
	if err := metricsdb.Start(context.Background(), metricsdb.Sources{
		Running: func() map[int]int {
			history.Prune()
			return server.Default.RunningPIDs()
		},
		Process: func(pid int) (float64, uint64, bool) {
			m := history.Sample(pid)
			if m == nil {
				return 0, 0, false
			}
			return m.CPUPercent, m.MemoryBytes, true
		},
		Game: agent.Default.Reading,
		KeepDays: func() int {
			if settings, err := database.GetMonitorSettings(); err == nil {
				return settings.MetricsRetentionDays
			}
			return database.DefaultMetricsRetentionDays
		},
		Servers: func() ([]int, error) {
			servers, err := database.GetServers()
			if err != nil {
				return nil, err
			}
			ids := make([]int, 0, len(servers))
			for i := range servers {
				ids = append(ids, servers[i].ID)
			}
			return ids, nil
		},
	}); err != nil {
		log.Printf("[METRICS] the servers' history is off for this run: %v", err)
	}

	// Last, so nothing is started by a run that's about to exit over bad settings.
	automation.Default.Start()
	problems.StartMonitor()

	log.Printf("Starting Arma 3 Mod Manager on %s", addr)
	if err := http.ListenAndServe(addr, root); err != nil {
		log.Fatal(err)
	}
}

// runCommand handles `ideal <command>`, for the few things that are done at the
// machine rather than in the web UI. It returns the process's exit code.
func runCommand(args []string) int {
	switch args[0] {
	case "reset-password":
		return resetPassword()
	case "version", "--version", "-v":
		fmt.Println(version.Version)
		return 0
	case "help", "--help", "-h":
		printUsage(os.Stdout)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "ideal: unknown command %q\n\n", args[0])
		printUsage(os.Stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `Usage:
  ideal                  run Ideal
  ideal reset-password   forget the admin password, so the web UI asks for a new one
  ideal version          print the version

Ideal reads IDEAL_DATA_DIR (its data folder) and IDEAL_LISTEN (address to listen on).
`)
}

// resetPassword is the way back in for an admin who has forgotten the password.
// It needs access to the machine and the data folder, which is the same trust
// that editing config.json used to need.
func resetPassword() int {
	if err := database.Init(); err != nil {
		fmt.Fprintf(os.Stderr, "ideal: cannot open the database in %s: %v\n", utils.DataRoot(), err)
		return 1
	}
	defer database.Close()
	if err := auth.ResetPassword(); err != nil {
		fmt.Fprintf(os.Stderr, "ideal: cannot reset the password: %v\n", err)
		return 1
	}
	fmt.Printf(`The admin password of the install in %s has been removed,
and everyone who was signed in with it has been signed out.

Open the web UI now and set a new password: until you do, whoever opens it
first becomes the admin. If Ideal is not running, start it first.
`, utils.DataRoot())
	return 0
}
