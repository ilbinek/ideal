package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"arma3modmanager/internal/auth"
	"arma3modmanager/internal/contentver"
	"arma3modmanager/internal/database"
	"arma3modmanager/internal/depot"
	"arma3modmanager/internal/problems"
	"arma3modmanager/internal/queue"
	"arma3modmanager/internal/server"
	"arma3modmanager/internal/updatecheck"
	"arma3modmanager/internal/utils"
	"arma3modmanager/internal/version"
	"arma3modmanager/internal/workshop"
)

// --- Auth ---

// tooManyAttempts answers a password attempt that has to wait.
func tooManyAttempts(w http.ResponseWriter, wait time.Duration) {
	seconds := int(wait.Round(time.Second) / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	writeError(w, http.StatusTooManyRequests,
		fmt.Sprintf("Too many wrong passwords. Try again in %s.", (time.Duration(seconds) * time.Second).String()))
}

func LoginAPIHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if !decodeSmallJSON(w, r, &body) {
		return
	}
	if !auth.PasswordIsSet() {
		writeError(w, http.StatusConflict, "No admin password has been set yet. Open this site's setup page to set one.")
		return
	}
	client := auth.ClientAddress(r)
	if ok, wait := auth.Logins.Allow(client); !ok {
		tooManyAttempts(w, wait)
		return
	}
	if !auth.ValidatePassword(body.Password) {
		failures := auth.Logins.Fail(client)
		log.Printf("[auth] wrong admin password from %s (%d in a row)", client, failures)
		writeError(w, http.StatusUnauthorized, "Invalid password")
		return
	}
	auth.Logins.Succeed(client)
	if err := auth.CreatePasswordAdminSession(w, r); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// SetupAPIHandler sets the admin password of an install that has none yet and
// signs the caller in. It is open to anyone who can reach the site, and only
// until a password exists: whoever gets here first becomes the admin. That is
// the owner's choice for first-time setup; the README says to finish setup
// before the port is reachable by others.
func SetupAPIHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if !decodeSmallJSON(w, r, &body) {
		return
	}
	err := auth.SetInitialPassword(body.Password)
	var rule *auth.PasswordRuleError
	switch {
	case errors.As(err, &rule):
		writeError(w, http.StatusBadRequest, rule.Error())
		return
	case errors.Is(err, auth.ErrPasswordAlreadySet):
		writeError(w, http.StatusConflict, "An admin password has already been set. Sign in with it.")
		return
	case err != nil:
		log.Printf("[auth] first-time setup failed: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to set the password")
		return
	}
	log.Printf("[auth] first-time setup completed from %s", auth.ClientAddress(r))
	RefreshLogSecrets()
	if err := auth.CreatePasswordAdminSession(w, r); err != nil {
		writeError(w, http.StatusInternalServerError, "The password was set, but signing in failed. Sign in with it.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ChangePasswordAPIHandler replaces the admin password. It asks for the
// current one even from a signed-in full admin, so an unattended browser or a
// Steam admin who never knew it cannot take it over.
func ChangePasswordAPIHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !decodeSmallJSON(w, r, &body) {
		return
	}
	client := auth.ClientAddress(r)
	if ok, wait := auth.Logins.Allow(client); !ok {
		tooManyAttempts(w, wait)
		return
	}
	// Only a session that was itself made with the password survives the change.
	keep := ""
	if p := auth.FromContext(r.Context()); p != nil && p.SubjectType == database.SubjectPasswordAdmin {
		keep = auth.SessionToken(r)
	}
	err := auth.ChangePassword(body.Current, body.New, keep)
	var rule *auth.PasswordRuleError
	switch {
	case errors.Is(err, auth.ErrWrongPassword):
		failures := auth.Logins.Fail(client)
		log.Printf("[auth] wrong current password on a password change from %s (%d in a row)", client, failures)
		writeError(w, http.StatusForbidden, "The current password is not correct.")
		return
	case errors.As(err, &rule):
		writeError(w, http.StatusBadRequest, rule.Error())
		return
	case err != nil:
		log.Printf("[auth] changing the password failed: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to change the password")
		return
	}
	auth.Logins.Succeed(client)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func LogoutAPIHandler(w http.ResponseWriter, r *http.Request) {
	auth.DestroySession(w, r)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func SessionHandler(w http.ResponseWriter, r *http.Request) {
	p := auth.LoadPrincipal(r)
	resp := map[string]interface{}{
		"authenticated": p != nil,
		// The login page needs this before anyone is signed in.
		"steamLoginEnabled": auth.SteamLoginEnabled(),
		// True until the admin password has been set: the site then shows its
		// setup page instead of the sign-in page.
		"setupRequired": !auth.PasswordIsSet(),
	}
	if p == nil {
		writeJSON(w, http.StatusOK, resp)
		return
	}

	serverIDs := p.ServerIDs
	if serverIDs == nil {
		serverIDs = []int{}
	}
	// Signed-in users only: the login page must not tell visitors which
	// version is running.
	resp["version"] = version.Version
	resp["subjectType"] = p.SubjectType
	resp["permissions"] = map[string]interface{}{
		"isFullAdmin":       p.IsFullAdmin,
		"canManageMods":     p.CanManageMods,
		"canManageBranches": p.CanManageBranches,
		"serverIds":         serverIDs,
		"canAccessServers":  p.CanAccessServers(),
		"hasAnyAccess":      p.HasAnyAccess(),
	}
	if p.SubjectType == database.SubjectUser {
		resp["user"] = map[string]interface{}{
			"id":          p.UserID,
			"steamId":     p.SteamID,
			"displayName": p.DisplayName,
			"avatarUrl":   p.AvatarURL,
		}
	} else {
		resp["user"] = map[string]interface{}{
			"id":          0,
			"steamId":     "",
			"displayName": p.DisplayName,
			"avatarUrl":   "",
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// --- Settings ---

func GetSettingsHandler(w http.ResponseWriter, r *http.Request) {
	config, err := database.GetConfig()
	if err != nil {
		// Answering with defaults here would let the page save them over the
		// real settings.
		log.Printf("Error loading config: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to load settings")
		return
	}
	resp := map[string]interface{}{
		"username":                   "",
		"apiKey":                     "",
		"hasPassword":                false,
		"downloader":                 depot.DownloaderGoSteam,
		"steamCmdPath":               "",
		"depotDownloaderPath":        "",
		"maxConcurrentDownloads":     4,
		"updateCheckIntervalMinutes": 0,
		"discordWebhookUrl":          "",
		"autoDownloadUpdates":        false,
		"useDocker":                  false,
		"platform":                   runtime.GOOS,
		"dockerAvailable":            server.DockerAvailable(),
	}
	if config != nil {
		resp["username"] = config.Username
		resp["apiKey"] = config.ApiKey
		resp["hasPassword"] = config.Password != ""
		if config.Downloader != "" {
			resp["downloader"] = config.Downloader
		}
		resp["steamCmdPath"] = config.SteamCmdPath
		resp["depotDownloaderPath"] = config.DepotDownloaderPath
		if config.MaxConcurrentDownloads > 0 {
			resp["maxConcurrentDownloads"] = config.MaxConcurrentDownloads
		}
		resp["updateCheckIntervalMinutes"] = config.UpdateCheckIntervalMinutes
		resp["discordWebhookUrl"] = config.DiscordWebhookURL
		resp["autoDownloadUpdates"] = config.AutoDownloadUpdates
		resp["useDocker"] = config.UseDocker
	}
	writeJSON(w, http.StatusOK, resp)
}

func SaveSettingsAPIHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username                   string `json:"username"`
		Password                   string `json:"password"`
		ApiKey                     string `json:"apiKey"`
		Downloader                 string `json:"downloader"`
		SteamCmdPath               string `json:"steamCmdPath"`
		DepotDownloaderPath        string `json:"depotDownloaderPath"`
		MaxConcurrentDownloads     int    `json:"maxConcurrentDownloads"`
		UpdateCheckIntervalMinutes int    `json:"updateCheckIntervalMinutes"`
		DiscordWebhookURL          string `json:"discordWebhookUrl"`
		AutoDownloadUpdates        bool   `json:"autoDownloadUpdates"`
		UseDocker                  bool   `json:"useDocker"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}

	if body.UseDocker && runtime.GOOS != "linux" {
		writeError(w, http.StatusBadRequest, "Docker isolation is only supported on Linux")
		return
	}
	if body.UseDocker && !server.DockerAvailable() {
		existing, _ := database.GetConfig()
		if existing == nil || !existing.UseDocker {
			writeError(w, http.StatusBadRequest, "Docker is not available (is the docker CLI installed and the daemon running?)")
			return
		}
	}

	// An empty password means "keep the existing one".
	password := body.Password
	if password == "" {
		if existing, _ := database.GetConfig(); existing != nil {
			password = existing.Password
		}
	}

	// Coerce the downloader to a known value (default to the built-in gosteam).
	downloader := body.Downloader
	switch downloader {
	case depot.DownloaderSteamCmd, depot.DownloaderDepot, depot.DownloaderGoSteam:
	default:
		downloader = depot.DownloaderGoSteam
	}

	if err := database.SaveConfig(
		body.Username, password, body.ApiKey, downloader, body.SteamCmdPath, body.DepotDownloaderPath,
		body.MaxConcurrentDownloads, body.UpdateCheckIntervalMinutes, body.DiscordWebhookURL,
		body.AutoDownloadUpdates, body.UseDocker,
	); err != nil {
		log.Printf("Error saving config: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to save settings")
		return
	}
	if body.UseDocker {
		if err := server.EnsureDockerRuntimeImage(); err != nil {
			log.Printf("[DOCKER] ensure runtime image: %v", err)
			// Setting is saved; start will fail clearly if image is still missing.
		}
	}
	updatecheck.Default.Reload()
	// The password, API key or webhook may have changed.
	RefreshLogSecrets()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Modsets ---

func GetModsetsHandler(w http.ResponseWriter, r *http.Request) {
	modsets, err := database.GetModsets()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch modsets")
		return
	}
	if modsets == nil {
		modsets = []database.Modset{}
	}
	writeJSON(w, http.StatusOK, modsets)
}


func GetExclusiveModsHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid modset id")
		return
	}
	mods, err := database.GetExclusiveMods(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch exclusive mods")
		return
	}
	if mods == nil {
		mods = []database.Mod{}
	}
	writeJSON(w, http.StatusOK, mods)
}

func DeleteModsetAPIHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid modset id")
		return
	}

	var body struct {
		DeleteModIDs []int `json:"deleteModIds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}

	if len(body.DeleteModIDs) > 0 {
		exclusive, err := database.GetExclusiveMods(id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to validate exclusive mods")
			return
		}
		allowed := make(map[int]bool, len(exclusive))
		for _, m := range exclusive {
			allowed[m.ID] = true
		}
		for _, modID := range body.DeleteModIDs {
			if !allowed[modID] {
				writeError(w, http.StatusBadRequest, fmt.Sprintf("mod %d is not exclusive to this modset", modID))
				return
			}
		}
		// Look at all of them before deleting any: one mod in use must not
		// leave the others deleted and the modset still there.
		for _, modID := range body.DeleteModIDs {
			mod, err := database.GetMod(modID)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "failed to read the selected mods")
				return
			}
			if err := modDeleteBlocker(mod); err != nil {
				writeDeleteError(w, err, "mod")
				return
			}
		}
		for _, modID := range body.DeleteModIDs {
			if err := deleteModFilesAndRecord(modID); err != nil {
				log.Printf("[ERROR] Failed to delete exclusive mod %d: %v", modID, err)
				writeDeleteError(w, err, "mod")
				return
			}
		}
	}

	if err := database.DeleteModset(id); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete modset")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func UpdateModsetAPIHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid modset id")
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name required")
		return
	}
	if err := database.UpdateModset(id, name); err != nil {
		if err == sql.ErrNoRows {
			writeError(w, http.StatusNotFound, "modset not found")
			return
		}
		if strings.Contains(err.Error(), "UNIQUE") {
			writeError(w, http.StatusConflict, "a modset with this name already exists")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to update modset")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Mods ---

func GetModsHandler(w http.ResponseWriter, r *http.Request) {
	modsetIDStr := r.URL.Query().Get("modset")
	var mods []database.Mod
	var err error

	if modsetIDStr != "" {
		modsetID, _ := strconv.Atoi(modsetIDStr)
		mods, err = database.GetMods(modsetID)
	} else {
		mods, err = database.GetAllMods()
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch mods")
		return
	}
	if mods == nil {
		mods = []database.Mod{}
	}
	writeJSON(w, http.StatusOK, mods)
}

func GetModHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid mod id")
		return
	}

	mod, err := database.GetMod(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "mod not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to fetch mod")
		return
	}

	modsets, err := database.GetModsetsForMod(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch modsets")
		return
	}

	servers, err := database.GetServersUsingMod(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch servers")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":              mod.ID,
		"workshopId":      mod.WorkshopID,
		"name":            mod.Name,
		"downloaded":      mod.Downloaded,
		"localPath":       mod.LocalPath,
		"lastUpdated":     mod.LastUpdated,
		"lastChecked":     mod.LastChecked,
		"updateAvailable": mod.UpdateAvailable,
		"signature":       mod.Signature,
		"modsets":         modsets,
		"servers":         servers,
	})
}

func AddModAPIHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		WorkshopID string `json:"workshopId"`
		ModsetID   *int   `json:"modsetId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if body.WorkshopID == "" {
		writeError(w, http.StatusBadRequest, "workshop id required")
		return
	}
	// The id becomes a folder name and a tool argument: digits only, and
	// stored in one form so the same item cannot be added twice.
	canonical, ok := workshop.CanonicalID(body.WorkshopID)
	if !ok {
		writeError(w, http.StatusBadRequest, "a Workshop id is a number, like 450814997")
		return
	}
	body.WorkshopID = canonical

	config, err := database.GetConfig()
	if err != nil || config == nil {
		writeError(w, http.StatusBadRequest, "Steam API key not configured")
		return
	}

	modName, err := workshop.GetModName(body.WorkshopID, config.ApiKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch mod info: "+err.Error())
		return
	}

	if body.ModsetID != nil {
		if err := database.AddMod(*body.ModsetID, body.WorkshopID, modName); err != nil {
			if errors.Is(err, database.ErrModsetNotFound) {
				writeError(w, http.StatusNotFound, "modset not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "failed to add mod")
			return
		}
	} else {
		if err := database.CreateMod(body.WorkshopID, modName); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to create mod")
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]string{"workshopId": body.WorkshopID, "name": modName})
}

// busyError says why something cannot be deleted right now. Its text is meant
// for the person who asked.
type busyError struct{ msg string }

func (e *busyError) Error() string { return e.msg }

func serverNames(servers []database.ServerRef) string {
	names := make([]string, len(servers))
	for i, s := range servers {
		names[i] = s.Name
	}
	return strings.Join(names, ", ")
}

// modDeleteBlocker returns a busyError when a mod's files are in use: a
// running server was started from them, or the queue is writing them.
func modDeleteBlocker(mod *database.Mod) error {
	running, err := database.ServersPinning(database.ContentKindMod, mod.ID)
	if err != nil {
		return err
	}
	if len(running) > 0 {
		return &busyError{fmt.Sprintf("%s is loaded by a running server (%s). Stop it first.", mod.Name, serverNames(running))}
	}
	if queue.Default.IsPending(mod.ID) {
		return &busyError{fmt.Sprintf("%s is in the download queue. Cancel its download first.", mod.Name)}
	}
	return nil
}

// deleteModFilesAndRecord removes a mod's files and then its records. It
// refuses while the files are in use, and keeps the records when the files
// could not be removed, so the mod stays visible and can be deleted again.
func deleteModFilesAndRecord(id int) error {
	mod, err := database.GetMod(id)
	if err != nil {
		return err
	}
	if err := modDeleteBlocker(mod); err != nil {
		return err
	}

	if mod.WorkshopID != "" {
		if err := contentver.RemoveAllModContent(id, mod.WorkshopID); err != nil {
			log.Printf("[ERROR] Failed to remove the files of mod %d: %v", id, err)
			return fmt.Errorf("the files of %s could not be removed, so it was kept: %w", mod.Name, err)
		}
	} else if mod.LocalPath != "" {
		if err := utils.RemoveModFromAddons(mod.LocalPath); err != nil {
			log.Printf("[ERROR] Failed to remove mod from addons: %v", err)
		}
		if err := os.RemoveAll(mod.LocalPath); err != nil {
			log.Printf("[ERROR] Failed to delete mod files: %v", err)
		}
	}

	if err := database.DeleteMod(id); err != nil {
		return err
	}
	problems.Forget(problems.SubjectMod, id)
	return nil
}

func DeleteModAPIHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid mod id")
		return
	}

	if err := deleteModFilesAndRecord(id); err != nil {
		writeDeleteError(w, err, "mod")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// writeDeleteError answers a failed delete: 409 with the reason when the thing
// is in use, 404 when it is gone already, else 500 with what went wrong.
func writeDeleteError(w http.ResponseWriter, err error, what string) {
	var busy *busyError
	switch {
	case errors.As(err, &busy):
		writeError(w, http.StatusConflict, busy.msg)
	case errors.Is(err, sql.ErrNoRows):
		writeError(w, http.StatusNotFound, what+" not found")
	default:
		writeError(w, http.StatusInternalServerError, "failed to delete "+what+": "+err.Error())
	}
}

func BulkDeleteModsHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []int `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if len(body.IDs) == 0 {
		writeError(w, http.StatusBadRequest, "ids required")
		return
	}

	deleted := 0
	failed := []int{}
	// Why each one failed, by mod id, in words for the person who asked.
	reasons := map[string]string{}
	for _, id := range body.IDs {
		if err := deleteModFilesAndRecord(id); err != nil {
			var busy *busyError
			if !errors.As(err, &busy) {
				log.Printf("[ERROR] Bulk delete failed for mod %d: %v", id, err)
			}
			failed = append(failed, id)
			reasons[strconv.Itoa(id)] = err.Error()
			continue
		}
		deleted++
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted, "failed": failed, "reasons": reasons})
}

func RemoveModFromModsetAPIHandler(w http.ResponseWriter, r *http.Request) {
	modsetID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid modset id")
		return
	}
	modID, err := strconv.Atoi(r.PathValue("modId"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid mod id")
		return
	}

	if err := database.RemoveModFromModset(modsetID, modID); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to remove mod from modset")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func CheckUpdatesAPIHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Modset *int `json:"modset"`
	}
	// Empty body is fine (check all mods).
	_ = json.NewDecoder(r.Body).Decode(&body)

	var mods []database.Mod
	var err error
	if body.Modset != nil {
		mods, err = database.GetMods(*body.Modset)
	} else if q := r.URL.Query().Get("modset"); q != "" {
		modsetID, _ := strconv.Atoi(q)
		mods, err = database.GetMods(modsetID)
	} else {
		mods, err = database.GetAllMods()
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch mods")
		return
	}

	config, err := database.GetConfig()
	if err != nil || config == nil || config.ApiKey == "" {
		writeError(w, http.StatusBadRequest, "Steam API key not configured. Please set it in settings.")
		return
	}

	updates, steamTimes, err := updatecheck.CheckMods(config.ApiKey, mods)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("failed to check updates: %v", err))
		return
	}
	updatecheck.NotifyModUpdates(config.DiscordWebhookURL, mods, updates, steamTimes)

	writeJSON(w, http.StatusOK, updates)
}

// --- Downloads (queue-backed) ---

func DownloadModAPIHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid mod id")
		return
	}

	mod, err := database.GetMod(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "mod not found")
		return
	}

	queue.Default.Enqueue([]database.Mod{*mod})
	writeJSON(w, http.StatusOK, map[string]string{"status": "started"})
}

func EnqueueDownloadsHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Scope  string `json:"scope"` // "all", "outdated", "missing", "ids"
		Modset *int   `json:"modset"`
		IDs    []int  `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}

	// Explicit ID list: enqueue every matching mod (download / redownload).
	if len(body.IDs) > 0 {
		targets, err := database.GetModsByIDs(body.IDs)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to fetch mods")
			return
		}
		added := queue.Default.Enqueue(targets)
		writeJSON(w, http.StatusOK, map[string]int{"enqueued": added})
		return
	}

	var mods []database.Mod
	var err error
	if body.Modset != nil {
		mods, err = database.GetMods(*body.Modset)
	} else {
		mods, err = database.GetAllMods()
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch mods")
		return
	}

	var targets []database.Mod
	for _, m := range mods {
		switch body.Scope {
		case "missing":
			if !m.Downloaded {
				targets = append(targets, m)
			}
		case "outdated":
			if m.Downloaded && m.UpdateAvailable {
				targets = append(targets, m)
			}
		default: // "all": everything missing or outdated
			if !m.Downloaded || m.UpdateAvailable {
				targets = append(targets, m)
			}
		}
	}

	added := queue.Default.Enqueue(targets)
	writeJSON(w, http.StatusOK, map[string]int{"enqueued": added})
}

func DownloadStatusHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, queue.Default.Snapshot())
}

func DownloadStreamHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	ch := queue.Default.Subscribe()
	defer queue.Default.Unsubscribe(ch)

	for {
		select {
		case <-r.Context().Done():
			return
		case snap, ok := <-ch:
			if !ok {
				return
			}
			data, err := json.Marshal(snap)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
		}
	}
}

// --- A3Sync + startup command ---

func GenerateA3SyncAPIHandler(w http.ResponseWriter, r *http.Request) {
	allMods, err := database.GetAllMods()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch mods")
		return
	}

	var modsForSync []struct{ LocalPath, Name string }
	for _, mod := range allMods {
		if !mod.Downloaded || mod.WorkshopID == "" {
			continue
		}
		content, _, err := contentver.CurrentModContentDir(mod.ID, mod.WorkshopID)
		if err != nil || content == "" {
			continue
		}
		modsForSync = append(modsForSync, struct{ LocalPath, Name string }{
			LocalPath: content,
			Name:      mod.Name,
		})
	}

	if err := utils.GenerateA3SyncFolder(modsForSync); err != nil {
		log.Printf("Failed to generate a3sync folder: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to generate a3sync folder")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func StartupCommandAPIHandler(w http.ResponseWriter, r *http.Request) {
	modsetIDStr := r.URL.Query().Get("modset")
	if modsetIDStr == "" {
		writeError(w, http.StatusBadRequest, "modset id required")
		return
	}
	modsetID, _ := strconv.Atoi(modsetIDStr)

	mods, err := database.GetMods(modsetID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch mods")
		return
	}

	var modPaths []string
	for _, mod := range mods {
		if !mod.Downloaded || mod.WorkshopID == "" {
			continue
		}
		content, _, err := contentver.CurrentModContentDir(mod.ID, mod.WorkshopID)
		if err != nil || content == "" {
			continue
		}
		modPaths = append(modPaths, content)
	}

	if err := utils.ExtractKeys(modPaths, KeysDirectory); err != nil {
		log.Printf("Failed to extract keys: %v", err)
	}

	var modParams []string
	for _, path := range modPaths {
		modParams = append(modParams, "mods/"+filepath.Base(path))
	}
	command := fmt.Sprintf("mods=\"%s\"", strings.Join(modParams, ";"))

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"command":  command,
		"keysPath": KeysDirectory,
		"modPaths": modPaths,
	})
}
