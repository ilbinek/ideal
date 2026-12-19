# IDEAL

**ilbinek's Dedicated Environment for Arma on Linux**

A web-based Arma 3 **dedicated server manager for linux**: install server branches, run and stop server instances, download Workshop mods, import launcher modsets, and generate A3Sync repositories. Runs on Linux.

---

## Disclaimer

The frontend was built quickly for functionality over polish. Contributions that improve UI/UX are welcome.

---

## Features

- **Dashboard** — what needs attention, every server at a glance, and the disk
- **Branches** — install Arma 3 dedicated server builds (built-in gosteam by default, or SteamCMD)
- **Servers** — create instances, assign mods, edit config/profiles, upload missions, start/stop/restart, live logs
- **Import from FASTER** — recreate the server profiles of a FASTER install from its settings file: configs, launch parameters, mods and headless clients
- **Automation** — start servers when Ideal launches, restart them after unexpected exits, and restart them on a schedule with player warnings
- **Problems** — one inbox for what went wrong (failed downloads and installs, servers that would not start or exited, an expired Steam login, low disk space), also sent to Discord
- **Server add-on** — an add-on of Ideal's own, loaded on the server only: who is connected, the mission and the server's frame rate, a warning when the game loop freezes, and from the web UI messages to the players, kick, ban, lock, mission changes, a log of who was on when, and for full admins a console that runs SQF on the server
- **History** — charts of each server's CPU, memory, frame rate and players over the last hour to the last month, with its starts, stops and crashes marked
- **Docker isolation (Linux)** — optional global setting to run each server in a local Docker container with host networking and Docker-enforced CPU/RAM limits
- **Mods** — download from Steam Workshop (built-in gosteam, DepotDownloader, or SteamCMD), update checks, download queue
- **Modsets** — import Arma 3 Launcher HTML presets, and re-import them with a preview of what changed
- **A3Sync** — generate a symlink-based repository from downloaded mods

---

## Screenshots

**Dashboard**

![Dashboard](screenshots/dashboard.png)

**Settings** — built-in gosteam downloader and Steam login

![Settings](screenshots/settings.png)

**Branches** — dedicated server installs

![Branches](screenshots/branches.png)

**Modsets** — import Arma 3 Launcher HTML presets

![Modsets](screenshots/modsets.png)

**Mods** — Workshop downloads, updates, and A3Sync generation

![Mods](screenshots/mods.png)

**Servers** — instance list

![Servers](screenshots/servers.png)

**Server overview** — branch, ports, launch params, command preview

![Server overview](screenshots/server-overview.png)

**Server mods** — Workshop / custom mods and provisioning

![Server mods](screenshots/server-mods.png)

**Server mods (local folders)** — scan a mods root or add custom paths

![Server mods local](screenshots/server-mods-local.png)

**Keys** — automatic `.bikey` collection

![Keys](screenshots/server-keys.png)

**Config** — simple / raw editors for `server.cfg`, `basic.cfg`, and profile

![Config](screenshots/server-config.png)

**Headless clients**

![Headless clients](screenshots/headless-clients.png)

**Missions** — upload and optional HTTP serving

![Missions](screenshots/missions.png)

---

## Prerequisites

### Downloader (pick one in Settings)

Used for **Workshop mods** and **dedicated server branch installs** (app `233780`).

| Downloader | Notes |
|---|---|
| **Built-in (gosteam)** — default | No external binary. Log in via Settings (credentials or QR). Supports Steam Guard. Session token stored under `.gosteam/`. Covers mods and server branches — SteamCMD is not required. |
| **DepotDownloader** | [SteamRE/DepotDownloader](https://github.com/SteamRE/DepotDownloader) on `PATH` or an explicit path in Settings. Per-file progress for mods. Branch installs still use SteamCMD when this option is selected. |
| **SteamCMD** | Optional. Coarse progress; workshop items are moved into `./mods/<id>` after download. Also used for branch installs when selected. |

For DepotDownloader / SteamCMD mod downloads, Steam username and password are stored in the SQLite DB (plain text). Prefer a dedicated Steam account. The built-in downloader does **not** require storing a password long-term once logged in.

A Steam Web API key (Settings) is used for update checks.

### Docker isolation (Linux only)

Optional. In **Settings → Server isolation**, enable **Use Docker for servers**. Ideal must be able to reach a local Docker Engine (`docker` on `PATH`, daemon running).

When enabled, each dedicated server starts as container `ideal-server-<id>` with:

- **Host networking** (game/Steam ports and headless `127.0.0.1` unchanged)
- **Bind-mount** of the Ideal data root at the same absolute path (so instance symlinks resolve); custom mod folders outside the data root are mounted read-only as needed
- **CPU affinity** via `--cpuset-cpus`
- **RAM limit** via `--memory=Nm` and `--memory-swap=2Nm` (allows swap equal to the RAM cap)

Headless clients run inside the same container (`docker exec`) so they share that memory/CPU budget. Windows installs keep process-based launch (Job Objects / affinity) and ignore this setting.

On first use Ideal builds the `ideal-arma-runtime:local` image from the embedded Dockerfile (same as `docker/arma-runtime/Dockerfile`). You can also build it manually:

```bash
docker build -t ideal-arma-runtime:local docker/arma-runtime
```

The mode applies on the **next** server start (running processes/containers are not migrated mid-flight).

---

## Installation (release)

1. Download the release for your platform and extract it
2. Run the binary:
   ```bash
   # Linux
   ./ideal
   ```
3. Open `http://localhost:8080`. A new install shows its **setup page**: choose the admin password there (at least 8 characters) and you are signed in. While no password is set, Ideal prints the setup page's address when it starts, also under the machine's own addresses for a server you reach from another PC.
4. From then on, log in with that password, or sign in through Steam (Steam users must be added first on the Users page)

**Do step 3 right away, before the port can be reached by anyone else.** Until a password has been set, whoever opens the site first sets it and becomes the admin. On a server reachable from the internet, start Ideal with `IDEAL_LISTEN=127.0.0.1:8080`, do the setup through an SSH tunnel or on the machine itself, and only then open the port.

To use another port, edit `port` in the `config.json` that Ideal creates on its first start, and restart it.

### Upgrading

Stop Ideal, replace the binary with the new release's, start it again. Your data folder stays as it is.

- **From 1.0.7 or earlier:** the admin password used to sit in `config.json` in clear text. On its first start the new version moves it into the database as a hash and replaces it in the file with a marker. Your password keeps working, and it can now be changed under **Settings → Admin password**; editing `config.json` no longer changes it.
- Releases no longer contain a `config.json`, so extracting one over an install cannot overwrite yours.
- Going **back** to 1.0.7 or earlier after that: password sign-in will not work in the old version, because the file no longer holds the password. Put a password back into `config.json` by hand first.

---

## Configuration

### `config.json`

```json
{
  "port": "8080"
}
```

| Field | Purpose |
|---|---|
| `port` | HTTP listen port (unless overridden by `IDEAL_LISTEN`). |

The file lives in the data folder and is created on the first start, readable by its owner only. An install made before it was looked up there, with the file in the directory Ideal is started from, keeps working. It does not hold the admin password: see the next section.

### Admin password

The admin password signs in with full access, without a Steam account.

- It is **set on the setup page** of a new install and **changed under Settings → Admin password**, which asks for the current one. Changing it signs out every other browser that was signed in with the old one.
- It is stored as a salted PBKDF2-SHA256 hash (600,000 rounds), so it cannot be read back, not from the database either.
- **Wrong passwords are slowed down.** After five wrong passwords from one address, each further attempt from it has to wait, 30 seconds at first and doubling up to 15 minutes. More than 100 wrong passwords a minute from all addresses together pause password sign-in for everyone for a minute. Failed attempts are logged with the address they came from. Behind a reverse proxy, the address is the last entry of `X-Forwarded-For`, so make sure your proxy sets it.
- **Forgotten?** On the machine Ideal runs on, with the same `IDEAL_DATA_DIR` as the running instance if you set one:
  ```bash
  ./ideal reset-password
  ```
  This removes the password and signs out everyone who used it. The site then shows the setup page again, to whoever opens it first, so set the new password straight away.

Requests that change something are refused when the browser reports that another site made them, which keeps a page on a sibling sub-domain or on another port of the same machine from acting with your session. Scripts and tools that are not browsers are unaffected.

### Site address and Steam sign-in

Steam sign-in works only at the addresses listed under **Settings → Site address**, for example `https://ideal.example.com`. Until a full admin has saved at least one, Steam sign-in is off and only the password admin can log in. After upgrading from 1.0.6 or earlier, sign in with the password once and set it.

Ideal needs to be told its own address because it checks that Steam approved the sign-in for this site and not for another one. It cannot take the address from the request, since whoever sends a request chooses its `Host` header.

- List every address people use, up to five: a public name and a LAN address are two addresses. `http://` and `https://` are different addresses too.
- Behind a reverse proxy, forward `X-Forwarded-Proto` and `X-Forwarded-Host` (or `Host`) so Ideal can tell which of the listed addresses a visitor is on. Those headers only pick from the list; they never add to it.

Steam credentials, downloader choice, and related options live in the SQLite database and are edited in the **Settings** UI — not in `config.json`.

### Users and permissions

- **Password admin** — logs in with the [admin password](#admin-password); always full admin.
- **Steam users** — must be added manually on the **Users** page (SteamID64 or steamcommunity.com profile/vanity URL) before they can sign in. Grant roles there as needed.
- **Roles:** full admin; manage mods; manage branches; per-server admin (assigned servers only).
- **What a per-server admin cannot do**, because it reaches outside their server's folder:
  - add or change a **custom mod path** or scan a host folder for mods (they can still enable, disable, reorder and remove the custom mods already on the server);
  - set **extra launch parameters** that name a file or folder, such as `-mod=`, `-profiles=`, `-config=` or `-bepath=`. Tuning switches such as `-limitFPS=60`, `-autoInit` or `-enableHT` are allowed.

  A full admin does both.
- Sessions are stored in SQLite and last 30 days (survive restarts).

### Names and paths Ideal refuses

- A **profile name** becomes a folder under `servers/<slug>/profiles`, so it cannot contain slashes, `..`, or any of `< > : " | ? *`, and cannot start or end with a dot. New names are limited to 64 characters and cannot be `home`, `users` or `battleye`.
- A **custom mod path** cannot be Ideal's data folder, a folder that contains it, or anything inside `servers/` or `.gosteam/`. Keep local mods in a folder of their own.
- **`-bepath`** must point inside the server's own folder.

A server whose stored value breaks one of these rules is listed in the log at start-up and will not start until the value is changed. A custom mod that is refused shows the reason on the server's Mods tab.

### Ideal updates

A release build knows its own version (shown at the bottom of the sidebar) and asks GitHub whether a newer release of Ideal has been published: once shortly after it starts, then every 6 hours. When one is out, full admins see a banner with a link to the release page. Closing the banner hides it in that browser until the next release.

- The request goes to `api.github.com` from the machine Ideal runs on. It carries the running version and nothing else about the installation.
- Ideal does not update itself. Download the new release and replace the binary by hand.
- **Settings → Ideal updates** shows the running and the latest version, has a **Check now** button, and a switch to turn the check off.
- A build that was not made from a release tag reports its version as `dev` and never checks.

### Environment variables

| Variable | Purpose |
|---|---|
| `IDEAL_LISTEN` | Override HTTP bind address (e.g. `127.0.0.1:8080`). Default is all interfaces on the configured port (`:8080`). A loopback address also keeps server port checks on loopback, which avoids firewall prompts during local testing, but those checks can then miss a port held on another interface. |
| `IDEAL_DATA_DIR` | Override the data root (config, DB, mods, servers, branches). |

The binary also takes a few commands instead of running: `ideal reset-password` (see [Admin password](#admin-password)), `ideal version`, and `ideal help`.

---

## Usage

The **Dashboard** is the start page. It lists what needs attention (open problems, servers running on mods or game files that have changed since they started, mods and branches with an update waiting, downloads that failed or are paused), shows every server you may see with its state, players, mission, frame rate and next restart, and says how full the disk is. What it shows depends on your permissions.

### 1. Install a server branch

1. Open **Branches**
2. Create a branch (name + optional Steam beta branch)
3. Install it — Ideal downloads the dedicated server (app `233780`) with the configured downloader (gosteam by default)

### 2. Create and run a server

1. Open **Servers** → create a server (pick a branch, ports, optional modset)
2. On the server detail page, assign client/server mods, edit config, upload missions as needed
3. Click **Start** — Ideal provisions the instance (`servers/<slug>/`), copies keys, and launches the process (or a Docker container when Server isolation is enabled on Linux)
4. Use **Stop** / **Restart** from the UI; live status updates over SSE. Both shut down gracefully (see [Automation](#automation)); **Force stop** appears while a server is stopping and kills it right away
5. **Logs** tab tails session output and RPT files, and opens older ones (see [Logs](#logs)). A server writes its own output straight into its session log under `servers/<slug>/logs/`, so the log keeps growing while Ideal is restarted, and Ideal's own console no longer repeats every server's output

Default ports per server: game `2302`, Steam query `2303` (Steam defaults to game port + 1 if omitted).

**Extra launch parameters** are added after the ones Ideal builds. Options Ideal sets itself and then relies on (`-port`, `-steamPort`, `-cfg`, `-config`, `-profiles`, `-name`) are refused there, with a pointer to where each is set instead; ones saved before this check keep working until the parameters are next changed.

**Editing a server.** Each tab that can be edited has its own Save button, enabled only while something is unsaved, and saving says whether it worked. Leaving a tab, the page or the browser tab with unsaved changes asks first, as does opening another file on the Config tab. The open tab is part of the address (`/servers/3?tab=mods`), so a reload or a shared link lands on it.

**Mods tab.** *Add mods* opens a picker over the mod catalog with a search box: tick as many as you need and choose how they are loaded. The list is the load order, top first; drag a row by its handle or use the arrows to move it. Nothing changes on the server until **Save & provision**.

**Restart needed.** A running server keeps the mod and game files it was started with, so an update does not reach it until it restarts. Ideal marks such a server **restart needed**, on the server list and on its page, and says what changed since it started: the game files, mods updated, mods added to or removed from its list. From the notice you can **Restart now**, or **Restart later**:

- **In a while, with a warning** (5 to 60 minutes): the players are told in chat at once, and again at the warning times set on the Automation tab, then the server restarts. This works with automation paused, because you asked for it. The warnings go through [the server add-on](#the-server-add-on), or over RCON where the add-on cannot be used; a server with neither restarts unannounced.
- **When the server is empty**: the server restarts once nobody has been connected for a minute. Ideal has to know the player count for this, which it only does through [the server add-on](#the-server-add-on).

The notice shows a planned restart with a **Call off** button; players who were warned are told that it is off. Stopping, starting or restarting the server by hand replaces a planned restart. A planned restart whose time passed while Ideal was not running is dropped, not caught up. The **Later** button next to Restart offers the same at any time, not only when a restart is needed. Changes to `server.cfg`, launch parameters and Creator DLC updates are not tracked by the notice.

**Following the modset.** A server takes its modset's mods when the modset is chosen and keeps its own list from then on, so re-importing a preset or adding a mod to the modset does not change a server by itself. The Mods tab says when the two differ, and **Sync from modset** shows the difference before anything is changed: mods to add, mods to remove because they left the modset, and, unticked, mods someone added to this server by hand. Untick what the server should not take over. Mods that stay keep their place in the load order, their load mode and their on/off switch; new mods go to the end. A running server loads the new list at its next start.

**Duplicate** (server header, full admins) makes an independent copy under a new name — e.g. to test new addons without touching the live setup. It copies all settings (automation toggles start switched off, though the schedule is kept, so a copy doesn't start or restart itself), the mod list (incl. server-only / optional flags), custom keys, server admins, headless clients, `server.cfg`/`basic.cfg`, profiles and missions. Ports are shifted by the next free multiple of 100 (e.g. `2302` → `2402`, BattlEye `RConPort` likewise) and the copy's `server.cfg` hostname is set to the new name. Logs, crash dumps, caches and generated folders (`mods/`, `keys/`, …) are not copied; they are rebuilt on provision.

**Import from FASTER** (Servers page, full admins) recreates the server profiles of [FASTER](https://github.com/Foxlider/FASTER) from its settings file. On the PC FASTER runs on, the file is `%LocalAppData%\FoxliCorp\FASTER_StrongName_…\<version>\user.config`, one folder per FASTER version; take the one of the version you use. The file is uploaded (up to 32 MB) and you see its profiles and what each would become before anything is created. Each ticked profile becomes a stopped server with:

- FASTER's `server.cfg`, `basic.cfg` and difficulty profile, as they were;
- its game port (Steam port = game port + 1). Profiles that share a port keep it: as in FASTER, only one of them can run at a time;
- its Creator DLCs, and its headless clients where FASTER had them switched on;
- launch parameters built the way FASTER builds its command line (`-enableHT`, `-filePatching`, `-netlog`, `-autoInit`, `-maxMem`, `-cpuCount`, then the free text). Left out, and named in the preview: the ones Ideal sets itself, `-mod`/`-serverMod`, and any that names a path on the old PC;
- a modset named after the profile, and a mod list in FASTER's load order. Mods ticked *server* are loaded server-only, mods ticked only *optional* are key-only. If a modset of that name exists, the profile's mods are added to it.

All servers of one import go on the branch you pick in the preview; it does not have to be installed yet. A profile that ran the profiling build keeps it on the Performance branch. The mods that are not downloaded yet can be queued in the same step.

What does not come across: the Steam sign-in (FASTER encrypts the saved password with a key of the PC it was saved on, so sign in under Settings), mission files (the settings file only names them; upload them on the Missions tab), mods ticked for headless clients only (Ideal's headless clients load the server's mods), and local mods whose folders are not on this machine. FASTER's Steam Web API key is taken over only when Ideal has none. Nothing that exists is changed: a profile whose name a server already has starts unticked, and ticking it creates a second server next to the first.

After Ideal restarts, transitional statuses are reconciled (e.g. a stuck `stopping` after a reboot becomes `stopped` when the process is gone). Servers still running are picked back up, once Ideal has checked that the recorded process really is that server and not something else that reused its PID.

### Automation

Each server's **Automation** tab has three independent settings. Server admins can change them; a full admin can **Pause all automation** in Settings for maintenance, which also cancels anything pending, with no catch-up afterwards.

| Setting | What it does |
|---------|--------------|
| **Start when Ideal launches** | Starts the server whenever Ideal starts, one server at a time after a short delay (both set in Settings). This is what brings a server back after a power loss, provided Ideal itself gets started. |
| **Restart if it exits unexpectedly** | Restarts after any exit not requested through Ideal, including `#shutdown` typed in-game. Waits 10s, 30s, 1m, then 5m between tries, and stops trying after 5 failures in 15 minutes. With this off, Ideal never restarts the server by itself. |
| **Restart on a schedule** | Restarts at set times and weekdays. Never starts a stopped server, and skips one started under 10 minutes earlier or a time Ideal wasn't running for. Times are entered in your browser's timezone and stored in UTC, so they move by an hour locally when daylight saving starts or ends. |

**Stopping a server on purpose keeps it off**, including across Ideal restarts, until someone starts it again. The same goes for a server Ideal gave up on.

Automatic starts use the newest downloaded mods and branch files, just like a manual restart, and the server's **History** notes when that changed anything. History also records starts, stops, exits and skipped restarts, and what people did with the running server (messages, kicks, bans, mission changes, code run from the console). It keeps the last 500 entries about the server itself and, apart from those, the last 1000 about such activity, so that a busy day of messages cannot push the last crash out of it. Unexpected exits, giving up and failed starts also land on the [Problems](#problems) page, and in Discord if a webhook is set.

**When a server exits unexpectedly**, its History entry and its problem carry **Crash details**: how the process ended (the exit code, or on Linux the signal that killed it, put into words where Ideal knows the meaning), how long it had been up, the names of crash dump files (`.mdmp`, `.bidmp`, `core`) written during that run, and the last 40 lines of its log. The Discord notice has the reason and as many of the last lines as fit. For a server that Ideal picked back up after its own restart, the exit code is not known, because only the program that started a process can read it.

Ideal only restarts a server whose process has exited. A frozen server, one whose process is there but whose game loop has stopped, is noticed through [the server add-on](#the-server-add-on) and reported, but not restarted.

**Graceful shutdown.** Stop, Restart and planned restarts try each of these in turn, moving on if the server is still up:

1. **The server add-on** has the game run `#shutdown`, waiting up to 45s. This works while a mission is running and the add-on is connected. If the game took the request and is still up after that, the next step is the OS, not RCON, which would only ask the same thing again.
2. **BattlEye RCON** `#shutdown`, waiting up to 45s, when the add-on could not be asked. This needs BattlEye on and RCON set up: the Automation tab reads the password and port from the server's BattlEye config, and **Generate RCON settings** adds any that are missing without changing existing values. Generated settings take effect the next time the server starts.
3. **Asking the OS to close it**, waiting up to 30s: closing its window on Windows, or a signal on Linux and Docker.
4. **A hard kill**.

**Warnings before a restart** take the same route: the add-on first, RCON otherwise, at the offsets you set. History notes which of the two carried each warning. A server that has neither, or has no mission running and no RCON, restarts without one.

### The server add-on

Ideal loads a small add-on of its own into the servers it starts. It is a server mod (`-serverMod`), so players neither get it nor need it, and headless clients do not load it. Through it Ideal learns what the process alone cannot tell:

- **who is connected**: the player count on the server list and the server's page, and on the **Players** tab the names, Steam IDs and how long each has been on. Headless clients are counted apart;
- **the mission**, how long it has been running, the server's frame rate and its number of units;
- **whether the game loop is alive.** A server in a mission sends a sign of life every second. When none has come for 5 minutes (**Settings → Problem checks**, 1 to 60 minutes) the server is marked **frozen**, its History says so, and a problem is raised, which closes by itself when the server ticks again. Ideal does not restart a frozen server: a long mission load or a save can look the same for a while. A server without a mission has no game loop to watch and is never called frozen.

**Talking to a running server.** While a mission is running, a server admin can:

- **send a message** to the chat of everyone in the mission (one line, up to 300 characters), from the add-on card on the Overview tab;
- **kick or ban** a connected player, on the Players tab. A ban is the game's own: the Steam ID goes into `ban.txt` in the server's folder, for that server only. Ideal keeps no ban list of its own and has no button to lift a ban; take the ID out of that file and restart the server;
- **lock and unlock** the server, on the add-on card. The game does not report whether it is locked, so neither does Ideal;
- **restart the mission**, go back to the role or mission selection, or **load another mission** from the server's `mpmissions` folder, on the add-on card. A mission whose file name has a space in it cannot be loaded this way.

Every one of these is recorded in the server's History with who did it. They are the game's server commands (`#kick`, `#exec ban`, `#lock`, `#restart`, `#mission`…), given with the server's `serverCommandPassword`. The add-on fetches what Ideal asks from inside the running mission, once a second, so none of this is available between missions or on a frozen server. If the server answers that it did not accept a command, its `serverCommandPassword` was changed in `server.cfg` after it started: restart it.

**The console.** A full admin also has a **Console** tab on the server's page: it runs SQF on the server, inside the running mission, and shows what the code returns. A server's own admins do not see it, and the route refuses them.

- Every run is written into the server's History **before** it is sent, with who ran it and the whole code, so code that takes the server down is still on record.
- The code runs on the server only, in one go inside a frame of the game. It cannot wait: `sleep` and `waitUntil` need `[] spawn { … }` around them, and a long loop stalls the server for as long as it runs.
- `//` comments are not understood by the game in code handed to it this way.
- The value of the last statement comes back as text, up to 8,000 characters; Ideal waits 10 seconds for it. Code that returns nothing shows *No value came back*. So does a script error, which the game writes to the server's RPT (Logs tab) and nowhere a script could catch it.
- Up to 16 KB of code per run.

This is as much power over the server as uploading a mission gives, in a quicker form. Give the full-admin role accordingly.

**The player log.** Each server's Players tab also has a log of who was on that server and when: name, Steam ID, when they joined, how long they stayed, the mission that ran when they joined, and how the stay ended (left, kicked, banned, the server stopped). It can be searched by a part of a name or the start of a Steam ID. *Not seen leaving* means Ideal was not running, or the add-on was not connected, when they went; the time is then when Ideal noticed. The log is written from what the add-on reports, so it starts with the add-on and has gaps where it was switched off.

The log holds names and Steam IDs of people. A server's admins see that server's log and nobody else does; Ideal sends it nowhere. An entry is deleted 90 days after the player left, or after the number of days a full admin sets under **Settings → Problem checks** (1 to 3650).

It works by itself: the add-on is part of Ideal's binary, is written to `servers/<slug>/ideal_agent/` at each start and added to the end of the server mods. Nothing is installed into the game or the branch. The Overview tab shows its state and has the switch to leave it out for one server; the switch takes effect at the next start. It needs a 64-bit server binary, and a build of Ideal that carries the add-on's library (the releases for Linux and Windows on amd64 do).

**How it talks to Ideal.** The add-on connects from the server to Ideal on a port of its own, on `127.0.0.1` only, never the other way round, so no port is opened on the server and nothing is reachable from the network. Each start gives the server a new random token in its environment; Ideal keeps only a hash of it, and the token is never written to a file. A server that keeps running while Ideal restarts reconnects by itself.

**`serverCommandPassword`.** The add-on needs one for admin commands. If the server's `server.cfg` has none or an empty one, Ideal fills in a random one at the next start; one you set is left alone.

**If it does not report in.** Five minutes after a start without a word from the add-on, Ideal raises *The server add-on has not reported in*. The server's RPT says whether the add-on loaded: its lines start with `[IDEAL]`. A `-serverMod=` of your own among the extra launch parameters can take the place of the list Ideal builds; server mods belong on the Mods tab.

**The admin password.** A new server's `server.cfg` gets a random `passwordAdmin` and `serverCommandPassword`. Older versions wrote `admin123` into every server; for each server that still has it, Problems shows *Server still has the default admin password* with **Generate a new one**, which writes a random password into the config and shows it once (the Config tab shows it at any time). A running server uses the new password from its next start. This warning is not sent to Discord.

### History

Each server's **History** tab charts what its process used and how the game ran: CPU (in percent of one core, so 200% is two cores busy), the process's memory, the server's frame rate with the lowest it reported, and the number of players. The time shown is the last hour, 6 hours, 24 hours, 7 days or 30 days. Thin vertical lines mark when the server started, stopped or exited unexpectedly in that time, and a list under the charts says which line is what. The same numbers can be opened as a table.

- A running server is measured every 15 seconds. Those single measurements are kept for a day. Stretches longer than 6 hours, and anything older than a day, are shown as averages over five minutes, which are kept for 7 days, or for as long as a full admin sets under **Settings → Problem checks** (1 to 365 days).
- A gap in a line is time the server was not running. Frame rate and players come from [the server add-on](#the-server-add-on) and have a gap whenever it did not report: between missions for the frame rate, and with the add-on off for both.
- The history lives in a file of its own, `ideal-metrics.db`, next to the main database. Nothing else needs it: deleting it while Ideal is stopped loses the charts and nothing more. A deleted server's history goes within the hour.

### Logs

**A server's logs** are on its **Logs** tab: the live output while it runs, and every session log and RPT it has left.

- A log file opens at its **end**, a megabyte at a time. *Load earlier* and *Load later* add the neighbouring parts, so a log of any size can be read without loading all of it.
- Lines that look like **errors or warnings** are marked, and counted for the part that is loaded. The arrows next to the count jump from one to the next, and **Problems only** hides everything else. Arma has no log levels, so this goes by wording (`Error in expression`, `ErrorMessage:`, `Warning Message:`, `No entry '…'` and the like) and is a guide, not a verdict.
- The **search box** finds text in the loaded part as you type; Enter and Shift+Enter step through the matches. **Whole file** searches every line of the file on the server and lists the matching lines with their line numbers; clicking one loads that part of the file and shows the line.
- The live view follows new output until you scroll up, and resumes when you scroll back to the end or tick **Follow**.

**Ideal's own log** (starts and stops, downloads, automation, and errors) used to go only to the console Ideal was started from. It is now also kept in `logs/ideal.log` in the data folder, and full admins can read it under **Settings → Ideal's log**, with the same search and marking, and download it. The file is rotated at 5 MB and the five most recent old files are kept. Passwords, the Steam Web API key and the Discord webhook address are removed from every line before it is shown, stored or printed.

### Problems

The bell in the header opens **Problems**: what went wrong and has not been dealt with yet. The number on the bell counts the problems nobody has acknowledged.

| Problem | Raised when | Goes away when |
|---------|-------------|----------------|
| **Mod download failed** | A mod fails to download or to be put in place. | That mod downloads successfully, or you dismiss it. |
| **Mod downloads failed** | The queue could not start a batch at all, for example because the downloader is not set up. | A later batch runs, or you dismiss it. |
| **Branch install failed** | A branch install or update fails. | That branch installs successfully, or you dismiss it. |
| **Server failed to start** | A start fails, whether you clicked Start or Ideal started it. | The server next starts, or you dismiss it. |
| **Server exited unexpectedly** | A server exits without being asked to through Ideal. | You dismiss it. |
| **Gave up restarting server** | Ideal stopped retrying after 5 failures in 15 minutes. | The server next starts, or you dismiss it. |
| **Steam login needed** | A download or install needs the Steam login and there is none, or the saved one stopped working. | A Steam session works again. |
| **Disk space is running low** | The disk that holds Ideal's data folder has less free space than the level in **Settings → Problem checks** (10 GB by default; 0 turns the check off). | Free space is back about a tenth above that level. |
| **Server looks frozen** | A server in a mission has given no sign of life from its game loop for the time set in **Settings → Problem checks** (5 minutes by default). Needs [the server add-on](#the-server-add-on). | The server ticks again, or stops. |
| **The server add-on has not reported in** | A server has been running for 5 minutes and its add-on has not connected. | The add-on connects, or the server stops. |
| **Server still has the default admin password** | A server's `server.cfg` has `passwordAdmin = "admin123"`. | The config has another password. |

- **Repeats fold into one entry** with a count. A repeat of something you had acknowledged counts as new again.
- **Acknowledge** marks a problem as seen; it stays listed until it is resolved. **Dismiss** removes it. Problems that describe a state (*Steam login needed*, *Disk space is running low*, a frozen server, a missing add-on, the default admin password) cannot be dismissed, because they would only come back at the next check: they close by themselves once fixed.
- **Show resolved** lists what was resolved in the last 30 days, and by whom.
- **Who sees what:** server problems are shown to whoever may manage that server, mod and download problems to the mods role, branch problems to the branches role. The Steam login and disk space are shown to full admins.
- **Discord:** with a webhook set in Settings, every new problem is sent there too, except the default admin password, which would tell a whole channel which server can be taken over. Something that happens (an exit, a failed download) is sent each time; a state that lasts (no Steam login, low disk) is sent once when it begins. Mod and branch update notices are sent as before.

### 3. Mods and modsets

**Modsets:** export an HTML preset from the Arma 3 Launcher → **Modsets** → **Import preset**. Before anything is saved, Ideal shows what the import does: the modset it creates and its mods, with a tick box to download the ones not downloaded yet.

**Re-importing a preset.** When the preset changed in the launcher, export it again and use **Re-import** on the modset's row (or **Import preset**: a preset whose name matches a modset is offered as an update of that modset). The preview lists the mods that come in and the mods that go out; **Update modset** makes the modset match the preset. A mod that leaves a modset stays in the catalogue with its files, and servers that use it keep it. The modset keeps its own name, whatever the preset is called. Local mods in a preset are skipped, and counted in the preview: only Workshop mods can be imported.

**Mods page:**
- Download individual mods or enqueue missing/outdated ones (see **Download queue** below)
- Check for updates (needs Steam API key)
- **Add mods**: paste Workshop IDs or Workshop links, one or up to 500, in any mix, separated by new lines, blanks or commas. Ideal looks them all up on Steam together (needs the Steam API key), adds them, optionally to a modset, and by default queues them for download. Items that do not exist, or that belong to another game, are left out and listed with the reason; mods the catalogue already has are not looked up again.
- Delete mods to free disk space. A mod that a running server was started with, or that is being downloaded, is not deleted; the message says which server to stop. The same goes for a branch a running server was started from. When a mod's or branch's files cannot be removed, it stays listed so the delete can be repeated

**Download queue.** Everything that is queued shows in a panel on the Mods page: what is running, waiting, due another try, and failed.

- **Cancel** one mod (the ✕ on its row or in the panel) or **Cancel all**. A running download is stopped, an external tool is killed with everything it started, and the half-written files are removed.
- **A failed download is tried again by itself**, after 30 seconds, 2 minutes and 10 minutes. **Retry now** skips the wait. After the fourth failure the mod is shown as failed, with the reason, until you **Retry** or dismiss it, and only then does it go to the problems inbox and Discord. A mod that Steam does not know, or that is not a single mod (a collection), fails at once: trying again would change nothing.
- **One bad mod no longer stops the others.** Each mod is looked up and downloaded on its own.
- **When Steam itself is the problem** (no login, Steam not reachable, the external download tool cannot be started) the queue is paused as a whole instead of failing every mod in it. There is one message in the inbox. The queue tries again by itself after 1, 5 and then every 15 minutes, and at once after a Steam login or when you queue or retry something. *Steam login needed* is only reported when there is no saved login or Steam turned it down, not when Steam is unavailable for a while.
- **The queue survives a restart of Ideal.** Mods that were waiting or half downloaded are queued again, and failed ones are still listed with their reason.
- With the built-in downloader, as many mods download side by side as **Max concurrent downloads** in Settings says; the external tools download one at a time.

An interactive Steam login (Steam Guard code, QR code) that nobody finishes is given up after 10 minutes, so that it cannot hold downloads and branch installs for ever.

**Disk space.** The Mods and Branches pages show what each downloaded mod and installed branch takes, and **Settings → Storage** shows the disk that holds Ideal's data: free space, what mods and branches take, and the rest. A server's **Overview** tab lists what its own folder holds (logs, profiles, missions), largest first; mods and the game are linked into that folder and are not counted there.

- **A download that would fill the disk is not started.** Ideal keeps a reserve free, 2 GB unless you change **Space that downloads leave free** under Settings → Problem checks (0 turns the check off). With the built-in downloader it knows before it writes how much a mod or a branch update needs: everything on a first download, only the changed files on an update. Downloads that are already running count with what they still have to write. The external tools do not say how much they will write, so they are only refused once the reserve itself is used up.
- A mod that does not fit is shown as failed in the queue with the numbers (needed, free, kept free) and is not tried again by itself. The inbox and Discord are told once for the queue, not once per mod. Make room, or lower the reserve, then **Retry failed**.
- This is separate from the low-disk **warning** (Settings → Problem checks), which only tells you.
- Sizes of content downloaded before this version are measured in the background after the first start.

Downloaded mods live under `./mods/<workshopId>/`. An `./addons/` tree of lowercased symlinks is maintained for server provisioning.

### 4. Keys

For **managed servers**, `.bikey` files are copied into `servers/<slug>/keys/` automatically when the instance is provisioned. You do not need to copy keys by hand for Ideal-started servers.

**Optional / client-side mods:** in a server's **Mods** tab set a mod's **Load as** to **Optional (key only)**. Its `.bikey` is added to the server's keys, but the mod is not passed to `-mod=`/`-serverMod=` (nor to headless clients), so players may run it optionally.

**Signature check:** a shield icon next to each mod (Mods page and server mod list) shows signing health — green: every `addons/*.pbo` has a `.bisign` and a matching `.bikey` exists; yellow: PBOs are signed but the matching `.bikey` is missing; red: some PBOs have no `.bisign`. Hover for details. In the server list, keys already present in the server's `keys/` (custom uploads, other mods) count as available. Bisigns are matched to bikeys by their embedded public key, not by file name; PBO contents are not re-hashed.

### 5. A3Sync folder

1. Open **Mods**
2. Click **Generate A3Sync Folder**
3. Ideal creates `./a3sync` with file-level symlinks to downloaded mods

Point your A3Sync repository at that directory.

---

## Directory structure

```
.
├── ideal / ideal.exe     # Main executable (release) or under dist/ when built with Task
├── config.json           # The port; created on first start
├── arma3mods.db          # SQLite database
├── ideal-metrics.db      # The servers' history of CPU, memory, frame rate and players
├── .gosteam/             # Built-in downloader token/cache
├── logs/                 # Ideal's own log: ideal.log plus up to five older ones
├── mods/                 # Workshop mods (<workshopId>/)
├── addons/               # Lowercased symlink mirrors for provisioning
├── keys/                 # Keys for legacy/manual startup-command flows
├── a3sync/               # Generated A3Sync repository
├── arma3/branches/       # Installed dedicated server branches
├── servers/<slug>/       # Per-server instances (configs, mods, logs, missions, ideal_agent/)
├── docker/arma-runtime/  # Dockerfile for the Linux Arma runtime image
├── web/                  # React SPA source
├── web/dist/             # Built SPA (embedded via go:embed; not committed)
├── screenshots/          # UI screenshots for this README
└── dist/                 # task build / task run output
```

The SPA is embedded in the binary with `go:embed`, so releases do not ship a separate `web/dist` folder.

---

## Development

Requires [Task](https://taskfile.dev), Go (see `go.mod`), Node.js/npm, and a C compiler (**CGO** is required for SQLite).

```bash
git clone https://gitea.tbdevent.eu/ilbinek/ideal.git
cd ideal
task install
```

### Useful tasks

| Task | Description |
|---|---|
| `task install` | Download Go modules and install frontend deps |
| `task dev` | Run the Go API with `IDEAL_LISTEN=127.0.0.1:8080` |
| `task web:dev` | Vite dev server (proxies `/api` → `:8080`) |
| `task web:build` | Build the SPA into `web/dist` |
| `task build` | Build SPA (if needed) + binary → `dist/ideal` |
| `task run` | Build if sources changed, then run `dist/ideal` |
| `task build:all` | Cross-compile Linux amd64/arm64 into `dist/` |
| `task lint` | `go vet` + frontend typecheck |
| `task clean` | Remove `web/dist` and `dist` |

### Dev workflow (hot-reload UI)

```bash
# Terminal 1 — API
task dev

# Terminal 2 — frontend
task web:dev
```

Open `http://localhost:5173` (Vite). The API listens on `127.0.0.1:8080`.

### The server add-on's library

The add-on Ideal loads into its servers has a native half: a C shared library written in Go (`agent/ext`, with all its logic in `internal/agentext`), which the game loads into its own process. It is built separately, before Ideal, and embedded into Ideal's binary from `internal/agentaddon/dist/<os>/`:

```bash
task agent:ext     # builds it for this machine; `task build` does this first
task agent:test    # includes agent/harness, which loads the built library into a C program the way the game does
```

Both need a C compiler, as the SQLite driver already does. A build of Ideal made without the library works, but has no add-on to give its servers and says so. The add-on's scripts (`agent/sqf/addon`) need no build step: Ideal packs them into a PBO itself when it provisions a server.

`build:all` cross-compiles Ideal without the add-on for the systems it is not run on; release binaries come from the CI workflow, which builds the library for Linux and Windows first.

### A stand-in for the game server

`cmd/fakearma` builds a small program that takes the dedicated server's arguments, holds the game port and writes an RPT file, so that starting, stopping, restarting and crashing a server can be tried on a machine without Arma 3. Copy it into a branch's folder under the server binary's name (`arma3server_x64.exe` or `arma3server_x64`) and Ideal starts it like the real thing. A file `fakearma.ctl` in its profiles folder steers it: `exit 3`, `crash`, `log some text`. It is not part of a release.

When Ideal has put its add-on into the server folder, the stand-in also plays the add-on's part, through the same code the real library is built from: it reports a mission, a frame rate and players, and answers Ideal's commands. More verbs steer that: `players 5`, `endmission`, `mission name.Altis`, `freeze` (the game loop goes quiet while the process stays) and `thaw`. It writes messages to the players into its RPT and obeys the server commands Ideal sends (`#kick`, `#exec ban` into a `ban.txt` of its own, `#lock`, `#unlock`, `#restart`, `#missions`, `#mission`, `#shutdown`), given the `serverCommandPassword` of its config. Code from the console is not run: it comes back as a string, and `nil` comes back as no value. This exercises Ideal's side and the library, not the add-on's scripts, which only the game can run.

### Production-like local run

```bash
task run
```

Opens Ideal with the embedded UI on the port from `config.json` (all interfaces unless `IDEAL_LISTEN` is set).

Do **not** use bare `go build` without building the SPA first — the binary embeds `web/dist`, which is produced by `task web:build` / `task build`.

### Making a release

The version is stamped into the binary at build time (`-X arma3modmanager/internal/version.Version=vX.Y.Z`). Running installations compare it with the latest GitHub release to decide whether to show the update banner, so:

1. Tag the commit `vX.Y.Z` (three numbers, with the `v`) and push the tag.
2. Take the build artifacts from the CI run that the **tag** started. A run started by a push to `master` builds the same commit as version `dev`, and a `dev` binary never checks for updates.
3. Create the GitHub release on that same tag, upload the artifacts, and publish it as a normal release. Drafts and pre-releases are not announced to running installations.

---

## Troubleshooting

**The site shows "Welcome to IDEAL" and asks for a password**  
No admin password has been set yet: this is a new install, or `ideal reset-password` was run. Set one. If you did not expect this on a running install, someone with access to the machine reset it.

**"Too many wrong passwords"**  
Sign-in from your address, or for everyone, is paused after repeated wrong passwords; the message says for how long. Restarting Ideal clears the counters. See [Admin password](#admin-password).

**"This request was made by another site and was refused"**  
Your browser said the request did not come from Ideal's own page. If you reach Ideal through a reverse proxy over plain HTTP, forward `Host` or `X-Forwarded-Host`, or list the address under **Settings → Site address**.

**Downloader / Steam login issues**  
- Built-in: complete Steam login in Settings (Guard/QR supported)  
- Built-in, "ServiceUnavailable" or "Error reading from the connection": the Steam server Ideal got did not accept the login. Ideal tries several others by itself; a sign-in that Steam approved is kept meanwhile. If it still fails, wait a few minutes and log in again. Ideal's log (Settings) names each server it tried. Outgoing connections to `api.steampowered.com` (443) and `*.steamserver.net` (TCP, port 443 at least) must be allowed  
- DepotDownloader / SteamCMD: ensure the binary is on `PATH` or set the path in Settings  

**Branch install fails**  
- Built-in: log in to Steam from Settings; the account must own / be entitled to the dedicated server  
- SteamCMD / DepotDownloader: SteamCMD must be on `PATH` (or set in Settings); username/password in Settings must be valid

**Server stuck or `unknown` after reboot**  
Ideal reconciles statuses on startup. If a process is gone, status should settle to `stopped` / `unknown`. Use Stop/Start from the UI if needed. If Ideal couldn't verify that a live process belongs to the server, it leaves that process alone and says so in the server's History; Stop then reports this rather than killing it.

**Game port not available**
A server only counts as running if its own process holds the port. The Start error names whatever is holding it, so you can close it or change the server's ports.

**A server came back on its own, or won't**
Check the server's **History** on its Automation tab, which records what Ideal did and why. To keep a server down, use **Stop** rather than closing it another way, as anything else counts as an unexpected exit.

**Empty or broken UI after `go build`**  
Build the frontend first (`task web:build` or `task build`).

**CGO / sqlite build errors**  
Install a C toolchain (e.g. gcc) and ensure `CGO_ENABLED=1`.
