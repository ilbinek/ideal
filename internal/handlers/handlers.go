package handlers

import (
	"encoding/json"
	"net/http"
	"strconv"

	"arma3modmanager/internal/auth"
)

const (
	ModsDirectory = "./mods"
	KeysDirectory = "./keys"
)

// APIHandler builds the JSON REST router mounted at /api.
func APIHandler() http.Handler {
	mux := http.NewServeMux()

	// Public (no session required)
	mux.HandleFunc("POST /api/login", LoginAPIHandler)
	mux.HandleFunc("POST /api/setup", SetupAPIHandler)
	mux.HandleFunc("POST /api/logout", LogoutAPIHandler)
	mux.HandleFunc("GET /api/session", SessionHandler)
	mux.HandleFunc("GET /api/auth/steam", auth.SteamOpenIDStartHandler)
	mux.HandleFunc("GET /api/auth/steam/callback", auth.SteamOpenIDCallbackHandler)

	// The admin password (full admin, and the current password)
	mux.HandleFunc("POST /api/account/password", apiFullAdmin(ChangePasswordAPIHandler))

	// Users (full admin)
	mux.HandleFunc("GET /api/users", apiFullAdmin(ListUsersHandler))
	mux.HandleFunc("POST /api/users", apiFullAdmin(CreateUserHandler))
	mux.HandleFunc("PATCH /api/users/{id}", apiFullAdmin(UpdateUserHandler))
	mux.HandleFunc("DELETE /api/users/{id}", apiFullAdmin(DeleteUserHandler))

	// Host topology (full admin)
	mux.HandleFunc("GET /api/host/cpu-topology", apiFullAdmin(HostCPUTopologyHandler))

	// Settings (full admin)
	mux.HandleFunc("GET /api/settings", apiFullAdmin(GetSettingsHandler))
	mux.HandleFunc("POST /api/settings", apiFullAdmin(SaveSettingsAPIHandler))
	mux.HandleFunc("GET /api/settings/site", apiFullAdmin(GetSiteSettingsHandler))
	mux.HandleFunc("PUT /api/settings/site", apiFullAdmin(PutSiteSettingsHandler))

	// Problems inbox: every signed-in user, each seeing only the problems about
	// things they may manage.
	mux.HandleFunc("GET /api/problems", apiAuth(ListProblemsHandler))
	mux.HandleFunc("POST /api/problems/ack-all", apiAuth(AckAllProblemsHandler))
	mux.HandleFunc("POST /api/problems/{id}/ack", apiAuth(AckProblemHandler))
	mux.HandleFunc("POST /api/problems/{id}/dismiss", apiAuth(DismissProblemHandler))
	// Free space and what the downloaded content takes; no paths.
	mux.HandleFunc("GET /api/disk", apiAuth(GetDiskHandler))
	mux.HandleFunc("GET /api/settings/monitor", apiFullAdmin(GetMonitorSettingsHandler))
	mux.HandleFunc("PUT /api/settings/monitor", apiFullAdmin(PutMonitorSettingsHandler))

	// The one live stream a page keeps open (servers, downloads, problems).
	mux.HandleFunc("GET /api/events/stream", apiAuth(EventsStreamHandler))

	// Ideal's own log (full admin)
	mux.HandleFunc("GET /api/app-log", apiFullAdmin(GetAppLogHandler))
	mux.HandleFunc("GET /api/app-log/download", apiFullAdmin(DownloadAppLogHandler))

	// Ideal's own version and release check (full admin)
	mux.HandleFunc("GET /api/app-update", apiFullAdmin(GetAppUpdateHandler))
	mux.HandleFunc("POST /api/app-update/check", apiFullAdmin(CheckAppUpdateHandler))
	mux.HandleFunc("PUT /api/settings/app-update", apiFullAdmin(PutAppUpdateSettingsHandler))

	// Steam login (built-in gosteam downloader) — full admin
	mux.HandleFunc("GET /api/steam/status", apiFullAdmin(SteamStatusHandler))
	mux.HandleFunc("GET /api/steam/login/stream", apiFullAdmin(SteamLoginStreamHandler))
	mux.HandleFunc("POST /api/steam/login", apiFullAdmin(SteamLoginHandler))
	mux.HandleFunc("POST /api/steam/login/guard", apiFullAdmin(SteamGuardHandler))
	mux.HandleFunc("POST /api/steam/logout", apiFullAdmin(SteamLogoutHandler))

	// Modsets — read for server admins (pickers); write for mods role
	mux.HandleFunc("GET /api/modsets", apiModsRead(GetModsetsHandler))
	mux.HandleFunc("GET /api/modsets/{id}/exclusive-mods", apiModsRead(GetExclusiveModsHandler))
	mux.HandleFunc("POST /api/modsets/import", apiMods(ImportModsetHandler))
	mux.HandleFunc("POST /api/modsets/{id}/import", apiMods(ImportModsetHandler))
	// The route's first name; it imports without a preview and without downloading.
	mux.HandleFunc("POST /api/modsets/upload", apiMods(ImportModsetHandler))
	mux.HandleFunc("PUT /api/modsets/{id}", apiMods(UpdateModsetAPIHandler))
	mux.HandleFunc("DELETE /api/modsets/{id}", apiMods(DeleteModsetAPIHandler))
	mux.HandleFunc("DELETE /api/modsets/{id}/mods/{modId}", apiMods(RemoveModFromModsetAPIHandler))

	// Mods — read for server admins; write for mods role
	mux.HandleFunc("GET /api/mods", apiModsRead(GetModsHandler))
	mux.HandleFunc("GET /api/mods/{id}", apiModsRead(GetModHandler))
	mux.HandleFunc("POST /api/mods", apiMods(AddModAPIHandler))
	mux.HandleFunc("POST /api/mods/bulk", apiMods(BulkAddModsHandler))
	mux.HandleFunc("POST /api/mods/bulk-delete", apiMods(BulkDeleteModsHandler))
	mux.HandleFunc("DELETE /api/mods/{id}", apiMods(DeleteModAPIHandler))
	mux.HandleFunc("POST /api/mods/check-updates", apiMods(CheckUpdatesAPIHandler))
	mux.HandleFunc("POST /api/mods/{id}/download", apiMods(DownloadModAPIHandler))

	// Download queue — mods role
	mux.HandleFunc("POST /api/downloads/enqueue", apiMods(EnqueueDownloadsHandler))
	mux.HandleFunc("POST /api/downloads/cancel-all", apiMods(CancelAllDownloadsHandler))
	mux.HandleFunc("POST /api/downloads/retry-failed", apiMods(RetryFailedDownloadsHandler))
	mux.HandleFunc("POST /api/downloads/dismiss-failed", apiMods(DismissFailedDownloadsHandler))
	mux.HandleFunc("POST /api/downloads/{modId}/cancel", apiMods(CancelDownloadHandler))
	mux.HandleFunc("POST /api/downloads/{modId}/retry", apiMods(RetryDownloadHandler))
	mux.HandleFunc("POST /api/downloads/{modId}/dismiss", apiMods(DismissDownloadHandler))
	mux.HandleFunc("GET /api/downloads/status", apiMods(DownloadStatusHandler))
	mux.HandleFunc("GET /api/downloads/stream", apiMods(DownloadStreamHandler))

	// A3Sync + startup command — mods role
	mux.HandleFunc("POST /api/a3sync/generate", apiMods(GenerateA3SyncAPIHandler))
	mux.HandleFunc("GET /api/startup-command", apiMods(StartupCommandAPIHandler))

	// Branches — read for server admins (name/binary pickers); write for branches role
	mux.HandleFunc("GET /api/branches", apiBranchesRead(GetBranchesHandler))
	mux.HandleFunc("POST /api/branches", apiBranches(CreateBranchHandler))
	mux.HandleFunc("DELETE /api/branches/{id}", apiBranches(DeleteBranchHandler))
	mux.HandleFunc("POST /api/branches/{id}/install", apiBranches(InstallBranchHandler))
	mux.HandleFunc("GET /api/branches/{id}/binaries", apiBranchesRead(ListBranchBinariesHandler))
	mux.HandleFunc("GET /api/branches/install/stream", apiBranches(BranchInstallStreamHandler))
	mux.HandleFunc("GET /api/cdlcs", apiBranchesRead(GetCdlcsHandler))

	// Servers
	mux.HandleFunc("GET /api/servers", apiAuth(GetServersHandler))
	mux.HandleFunc("POST /api/servers", apiFullAdmin(CreateServerHandler))
	// Servers from another manager's settings file. It creates servers, mod paths
	// and free launch parameters, so it is a full admin's.
	mux.HandleFunc("POST /api/import/faster", apiFullAdmin(ImportFasterHandler))
	mux.HandleFunc("PUT /api/servers/reorder", apiFullAdmin(ReorderServersHandler))
	mux.HandleFunc("GET /api/servers/stream", apiAuth(ServersStreamHandler))
	mux.HandleFunc("GET /api/servers/{id}", apiServerAdmin(GetServerHandler))
	mux.HandleFunc("PUT /api/servers/{id}", apiServerAdmin(UpdateServerHandler))
	mux.HandleFunc("DELETE /api/servers/{id}", apiFullAdmin(DeleteServerHandler))
	mux.HandleFunc("POST /api/servers/{id}/duplicate", apiFullAdmin(DuplicateServerHandler))
	mux.HandleFunc("POST /api/servers/{id}/provision", apiServerAdmin(ProvisionServerHandler))
	mux.HandleFunc("POST /api/servers/{id}/start", apiServerAdmin(StartServerHandler))
	mux.HandleFunc("POST /api/servers/{id}/stop", apiServerAdmin(StopServerHandler))
	mux.HandleFunc("POST /api/servers/{id}/restart", apiServerAdmin(RestartServerHandler))
	mux.HandleFunc("POST /api/servers/{id}/force-stop", apiServerAdmin(ForceStopServerHandler))
	// A restart later: at a time with warnings, or once the server is empty.
	mux.HandleFunc("POST /api/servers/{id}/restart-warned", apiServerAdmin(RequestRestartHandler))
	mux.HandleFunc("DELETE /api/servers/{id}/restart-warned", apiServerAdmin(CancelRequestedRestartHandler))
	mux.HandleFunc("POST /api/servers/{id}/restart-when-empty", apiServerAdmin(RequestRestartWhenEmptyHandler))
	mux.HandleFunc("DELETE /api/servers/{id}/restart-when-empty", apiServerAdmin(CancelRequestedRestartHandler))
	mux.HandleFunc("GET /api/servers/{id}/automation", apiServerAdmin(GetServerAutomationHandler))
	mux.HandleFunc("PUT /api/servers/{id}/automation", apiServerAdmin(PutServerAutomationHandler))
	mux.HandleFunc("POST /api/servers/{id}/automation/rcon/generate", apiServerAdmin(GenerateRConHandler))
	mux.HandleFunc("GET /api/servers/{id}/events", apiServerAdmin(ListServerEventsHandler))
	mux.HandleFunc("GET /api/settings/automation", apiFullAdmin(GetAutomationSettingsHandler))
	mux.HandleFunc("PUT /api/settings/automation", apiFullAdmin(PutAutomationSettingsHandler))
	mux.HandleFunc("GET /api/servers/{id}/status", apiServerAdmin(ServerStatusHandler))
	mux.HandleFunc("GET /api/servers/{id}/launch", apiServerAdmin(ServerLaunchPreviewHandler))
	mux.HandleFunc("GET /api/servers/{id}/disk", apiServerAdmin(GetServerDiskHandler))
	mux.HandleFunc("GET /api/servers/{id}/metrics", apiServerAdmin(GetServerMetricsHandler))
	// The server add-on: its switch for this server and who is connected.
	mux.HandleFunc("GET /api/servers/{id}/agent", apiServerAdmin(GetServerAgentHandler))
	mux.HandleFunc("PUT /api/servers/{id}/agent", apiServerAdmin(PutServerAgentHandler))
	// Who is connected, and who was: the player log.
	mux.HandleFunc("GET /api/servers/{id}/players", apiServerAdmin(GetServerPlayersHandler))
	mux.HandleFunc("GET /api/servers/{id}/player-log", apiServerAdmin(GetServerPlayerLogHandler))
	// What the add-on can be asked to do on a running server.
	mux.HandleFunc("POST /api/servers/{id}/agent/say", apiServerAdmin(AgentSayHandler))
	mux.HandleFunc("POST /api/servers/{id}/agent/kick", apiServerAdmin(AgentKickHandler))
	mux.HandleFunc("POST /api/servers/{id}/agent/ban", apiServerAdmin(AgentBanHandler))
	mux.HandleFunc("POST /api/servers/{id}/agent/lock", apiServerAdmin(AgentLockHandler))
	mux.HandleFunc("POST /api/servers/{id}/agent/unlock", apiServerAdmin(AgentUnlockHandler))
	mux.HandleFunc("POST /api/servers/{id}/agent/mission", apiServerAdmin(AgentMissionHandler))
	// Running code on a server is for full admins: it can do there whatever
	// a script can, which is more than any other route gives a server's admin.
	mux.HandleFunc("POST /api/servers/{id}/agent/sqf", apiFullAdmin(AgentSQFHandler))
	mux.HandleFunc("POST /api/servers/{id}/admin-password/generate", apiServerAdmin(GenerateAdminPasswordHandler))

	// Server mods
	mux.HandleFunc("GET /api/servers/{id}/mods", apiServerAdmin(GetServerModsHandler))
	mux.HandleFunc("PUT /api/servers/{id}/mods", apiServerAdmin(PutServerModsHandler))
	mux.HandleFunc("GET /api/servers/{id}/mods/signatures", apiServerAdmin(GetServerModSignaturesHandler))
	mux.HandleFunc("GET /api/servers/{id}/mods/modset-diff", apiServerAdmin(GetServerModsetDiffHandler))
	mux.HandleFunc("POST /api/servers/{id}/mods/sync-modset", apiServerAdmin(SyncServerModsetHandler))
	// Scanning a host folder for mods lists what is on the host, and its results
	// are custom mod paths, which only a full admin may add.
	mux.HandleFunc("POST /api/localmods/discover", apiFullAdmin(DiscoverLocalModsHandler))

	// Server keys
	mux.HandleFunc("GET /api/servers/{id}/keys", apiServerAdmin(GetServerKeysHandler))
	mux.HandleFunc("POST /api/servers/{id}/keys/rescan", apiServerAdmin(RescanServerKeysHandler))
	mux.HandleFunc("POST /api/servers/{id}/keys", apiServerAdmin(UploadServerKeyHandler))
	mux.HandleFunc("DELETE /api/servers/{id}/keys/{keyId}", apiServerAdmin(DeleteServerKeyHandler))

	// Server config
	mux.HandleFunc("GET /api/servers/{id}/config/{name}", apiServerAdmin(GetServerConfigHandler))
	mux.HandleFunc("PUT /api/servers/{id}/config/{name}", apiServerAdmin(PutServerConfigHandler))
	mux.HandleFunc("GET /api/servers/{id}/profile/files", apiServerAdmin(ListProfileFilesHandler))
	mux.HandleFunc("GET /api/servers/{id}/profile/{filename}", apiServerAdmin(GetProfileFileHandler))
	mux.HandleFunc("PUT /api/servers/{id}/profile/{filename}", apiServerAdmin(PutProfileFileHandler))

	// Server logs
	mux.HandleFunc("GET /api/servers/{id}/logs", apiServerAdmin(ListServerLogsHandler))
	mux.HandleFunc("GET /api/servers/{id}/logs/stream", apiServerAdmin(ServerLogStreamHandler))
	mux.HandleFunc("POST /api/servers/{id}/logs/delete", apiServerAdmin(DeleteServerLogsHandler))
	mux.HandleFunc("GET /api/servers/{id}/logs/{filename}/download", apiServerAdmin(DownloadServerLogHandler))
	mux.HandleFunc("GET /api/servers/{id}/logs/{filename}/search", apiServerAdmin(SearchServerLogHandler))
	mux.HandleFunc("GET /api/servers/{id}/logs/{filename}", apiServerAdmin(GetServerLogHandler))
	mux.HandleFunc("DELETE /api/servers/{id}/logs/{filename}", apiServerAdmin(DeleteServerLogHandler))

	// Headless clients
	mux.HandleFunc("GET /api/servers/{id}/headless", apiServerAdmin(GetHeadlessHandler))
	mux.HandleFunc("PUT /api/servers/{id}/headless", apiServerAdmin(PutHeadlessHandler))
	mux.HandleFunc("POST /api/servers/{id}/headless/{slot}/start", apiServerAdmin(StartHeadlessHandler))
	mux.HandleFunc("POST /api/servers/{id}/headless/{slot}/stop", apiServerAdmin(StopHeadlessHandler))
	mux.HandleFunc("POST /api/servers/{id}/headless/{slot}/restart", apiServerAdmin(RestartHeadlessHandler))
	mux.HandleFunc("GET /api/servers/{id}/headless/{slot}/logs", apiServerAdmin(ListHeadlessLogsHandler))
	mux.HandleFunc("GET /api/servers/{id}/headless/{slot}/logs/stream", apiServerAdmin(HeadlessLogStreamHandler))
	mux.HandleFunc("GET /api/servers/{id}/headless/{slot}/logs/{filename}/download", apiServerAdmin(DownloadHeadlessLogHandler))
	mux.HandleFunc("GET /api/servers/{id}/headless/{slot}/logs/{filename}/search", apiServerAdmin(SearchHeadlessLogHandler))
	mux.HandleFunc("GET /api/servers/{id}/headless/{slot}/logs/{filename}", apiServerAdmin(GetHeadlessLogHandler))
	mux.HandleFunc("DELETE /api/servers/{id}/headless/{slot}/logs/{filename}", apiServerAdmin(DeleteHeadlessLogHandler))

	// Missions
	mux.HandleFunc("GET /api/servers/{id}/missions", apiServerAdmin(ListMissionsHandler))
	mux.HandleFunc("POST /api/servers/{id}/missions/upload", apiServerAdmin(UploadMissionHandler))
	mux.HandleFunc("POST /api/servers/{id}/missions/delete", apiServerAdmin(DeleteMissionsHandler))
	mux.HandleFunc("PUT /api/servers/{id}/missions/http-serve", apiServerAdmin(PutMissionHttpServeHandler))
	mux.HandleFunc("GET /api/servers/{id}/missions/{name}/download", apiServerAdmin(DownloadMissionHandler))
	mux.HandleFunc("DELETE /api/servers/{id}/missions/{name}", apiServerAdmin(DeleteMissionHandler))

	return sameOriginOnly(mux)
}

func attachPrincipal(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := auth.LoadPrincipalAndRenew(w, r)
		if p == nil {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
	}
}

// apiAuth requires any valid session and attaches Principal to the request context.
func apiAuth(next http.HandlerFunc) http.HandlerFunc {
	return attachPrincipal(next)
}

func apiFullAdmin(next http.HandlerFunc) http.HandlerFunc {
	return attachPrincipal(func(w http.ResponseWriter, r *http.Request) {
		p := auth.FromContext(r.Context())
		if p == nil || !p.IsFullAdmin {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		next(w, r)
	})
}

func apiMods(next http.HandlerFunc) http.HandlerFunc {
	return attachPrincipal(func(w http.ResponseWriter, r *http.Request) {
		p := auth.FromContext(r.Context())
		if p == nil || !p.CanManageMods {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		next(w, r)
	})
}

// apiModsRead allows mod catalog reads for mod managers and server admins.
func apiModsRead(next http.HandlerFunc) http.HandlerFunc {
	return attachPrincipal(func(w http.ResponseWriter, r *http.Request) {
		p := auth.FromContext(r.Context())
		if p == nil || (!p.CanManageMods && !p.CanAccessServers()) {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		next(w, r)
	})
}

func apiBranches(next http.HandlerFunc) http.HandlerFunc {
	return attachPrincipal(func(w http.ResponseWriter, r *http.Request) {
		p := auth.FromContext(r.Context())
		if p == nil || !p.CanManageBranches {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		next(w, r)
	})
}

// apiBranchesRead allows branch catalog reads for branch managers and server admins.
func apiBranchesRead(next http.HandlerFunc) http.HandlerFunc {
	return attachPrincipal(func(w http.ResponseWriter, r *http.Request) {
		p := auth.FromContext(r.Context())
		if p == nil || (!p.CanManageBranches && !p.CanAccessServers()) {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		next(w, r)
	})
}

// apiServerAdmin requires access to the server identified by path {id}.
func apiServerAdmin(next http.HandlerFunc) http.HandlerFunc {
	return attachPrincipal(func(w http.ResponseWriter, r *http.Request) {
		p := auth.FromContext(r.Context())
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid server id")
			return
		}
		if p == nil || !p.HasServerAccess(id) {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		next(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
