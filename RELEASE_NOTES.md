# Release notes

## Next release (after v1.2.0)

### Fixed

- **Steam login works again** where it failed with *ServiceUnavailable* or *Error reading from the connection: EOF*. Many servers on Steam's old server list no longer accept logins. Ideal now uses the current list, connects over WebSocket, and tries other servers when one refuses. A sign-in that Steam approved is kept, so you are not asked for a new code.
- **"Steam login needed" only when a login is needed.** Steam being unavailable for a while is no longer reported as an expired login; downloads wait and try again by themselves.
- **Logging in with a password works when the saved login has expired.** Until now the typed password was ignored in favour of the saved login, and only the QR code helped.

## v1.2.0 (after v1.1.0)

### New

- **Import from FASTER** (Servers page, full admins): upload FASTER's `user.config` and turn its profiles into Ideal servers. A preview shows what each profile becomes before anything is created. Each profile keeps its `server.cfg`, `basic.cfg`, difficulty profile, port, DLCs, headless clients, launch parameters and mods in FASTER's load order. Not carried over: the Steam sign-in, mission files and mods ticked for headless clients only. See the README for details.
- **Setup address at start**: while no admin password is set, Ideal prints the setup page's address when it starts, including the machine's own addresses for a server you set up from another PC.

## v1.1.0 (after v1.0.7)

This release is about the admin's daily work: finding out what went wrong, seeing and talking to a running server, and fewer clicks for mods.

### Before you upgrade

- **The admin password moves into the database.** At the first start, the password from `config.json` is stored as a hash and the file keeps the port only. Nothing to do. Releases no longer contain a `config.json`, so extracting one over an install no longer resets its password and port.
- **A new install has no password.** It shows a setup page where the first visitor sets one. Finish that before the port can be reached by anyone else. `ideal reset-password`, run on the machine, is the way back in if the password is lost.
- **Ideal loads a small add-on into every server it starts**, as a server mod: players do not get it or need it. It is on by default and takes effect at each server's next start; each server's Overview tab has the switch. It needs the 64-bit server binary.
- **An empty `serverCommandPassword` in a server's `server.cfg` is filled in** with a random one at that server's next start, because the add-on needs it for admin commands. One you set is left alone.
- **Servers that still have `passwordAdmin = "admin123"`** (older versions wrote it into every server) get a warning on the Problems page with a button that replaces it. New servers get a random one.
- **Extra launch parameters may no longer repeat an option Ideal sets itself** (`-port`, `-steamPort`, `-cfg`, `-config`, `-profiles`, `-name`). A server that already has one keeps it and keeps starting as before; it has to go the next time that server's extra launch parameters are edited.
- **Stop and Restart ask the game to shut down through the add-on first**, then over RCON, then through the OS. Restart warnings take the same route, so they now reach players on servers without RCON.
- **Two new files appear in the data folder:** `ideal-metrics.db` (the servers' history; safe to delete while Ideal is stopped) and `logs/ideal.log` (Ideal's own log, five files of 5 MB at most).
- **Building from source needs Go 1.26.**

### New

**Finding out what went wrong**
- **Problems**: one inbox for failed downloads and installs, servers that would not start or exited, an expired Steam login, low disk space, a frozen server. Each new problem also goes to Discord if a webhook is set.
- **Crash details**: an unexpected exit says how the process ended, how long it had been up, which dump files it left and the last lines of its log, in the server's History, on the Problems page and in Discord.
- **Log viewer** with search, marked errors and warnings, and jumping between them; it also shows Ideal's own log, linked from Settings.
- A server's output is written to its log file by the server itself, so it is no longer lost when Ideal stops.

**Seeing and talking to a running server** (through the add-on)
- Who is connected, the mission, the server's frame rate and number of units; the player count on the server list and the dashboard.
- **Frozen servers**: a server in a mission whose game loop gives no sign of life for 5 minutes (adjustable) is marked and reported. It is not restarted automatically.
- **Players tab**: kick and ban, and a log of who was on the server when, kept for 90 days (adjustable).
- From the Overview tab: a message to all players, lock and unlock, restart the mission, load another one.
- **Console** (full admins): run SQF on the server and see the result. Every run is written to the server's History first.
- **History tab**: charts of CPU, memory, frame rate and players over the last hour to the last 30 days, with starts, stops and crashes marked.

**Restarts**
- **Restart needed**: a running server whose mods or game files were updated is marked, with what changed.
- Restart **in a while with a warning** to the players, or **as soon as the server is empty**.

**Mods**
- Paste many Workshop ids or links at once; optionally add them to a modset and download them.
- **Re-import a launcher preset** into an existing modset, with a preview of what it adds and removes.
- **Sync a server's mods from its modset**, with a preview; mods added by hand are kept unless you choose otherwise.
- **Download queue**: cancel, retry, dismiss; a failed download is retried by itself; the queue survives a restart of Ideal; one mod Steam cannot find no longer fails the others.
- **Disk space**: sizes of mods and branches, a storage overview, and downloads that would fill the disk are not started.

**Server page**
- Asks before unsaved edits are lost, says when a save worked, and keeps the open tab in the address.
- Mods: pick several at once with search, and arrange the load order by dragging.

**Dashboard**
- What needs attention, every server at a glance, and the disk. It no longer loads the settings (and the secrets in them) to show a Steam tile.

**Setup and sign-in**
- Set the admin password in the browser on first run and change it in Settings. Failed sign-ins are slowed down and logged.
- Requests that change something are refused when another site made them.

### Fixed

- The Mods tab and the headless client count could be saved before they had loaded, which emptied them.
- Passwords and host names with quotes or `$` in them were altered when written to `server.cfg`.
- A first branch install could show as installed while it was still downloading.
- Deleting a mod or branch that a running server was started from is refused instead of pulling the files away.
- A download left half done by SteamCMD or DepotDownloader no longer blocks later downloads of that mod.
- A hung download tool or an unanswered Steam Guard prompt no longer blocks the queue for good: downloads can be cancelled, and a login is given up after ten minutes.
- Several pages showed nothing instead of an error when loading failed, and several actions gave no sign of success or failure.

### Known limits

- The add-on takes commands (messages, kick, ban, lock, mission changes, console, shutdown) from inside a running mission. Between missions, and on a frozen server, those fall back to RCON where there is one, or are not available.
- A ban is the game's own: it goes into `ban.txt` in the server's folder. Ideal has no button to lift one.
- Creator DLC updates do not raise "Restart needed".
