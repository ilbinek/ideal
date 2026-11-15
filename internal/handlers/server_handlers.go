package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"arma3modmanager/internal/auth"
	"arma3modmanager/internal/contentver"
	"arma3modmanager/internal/database"
	"arma3modmanager/internal/problems"
	"arma3modmanager/internal/server"
	"arma3modmanager/internal/utils"
)

// --- Branches ---

func GetBranchesHandler(w http.ResponseWriter, r *http.Request) {
	branches, err := database.GetBranches()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch branches")
		return
	}
	if branches == nil {
		branches = []database.ArmaBranch{}
	}
	for i := range branches {
		installed := server.BranchIsInstalled(&branches[i])
		branches[i].Installed = installed
		if installed {
			_ = database.SetBranchInstalled(branches[i].ID, true, "")
		}
	}
	writeJSON(w, http.StatusOK, branches)
}

func GetCdlcsHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, server.ListAvailableCdlcs())
}

func CreateBranchHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string `json:"name"`
		SteamBranch string `json:"steamBranch"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if body.Name == "" {
		writeError(w, http.StatusBadRequest, "name required")
		return
	}
	slug := server.SlugFromName(body.Name)
	installPath := server.BranchInstallDir(slug)
	id, err := database.CreateBranch(body.Name, body.SteamBranch, installPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create branch")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"id": id})
}

func DeleteBranchHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid branch id")
		return
	}
	branch, err := database.GetBranch(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "branch not found")
		return
	}
	// Everything that can refuse is asked before anything is removed.
	if n, err := database.CountServersOnBranch(id); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete branch")
		return
	} else if n > 0 {
		writeError(w, http.StatusConflict, fmt.Sprintf("branch is used by %d server(s)", n))
		return
	}
	// A server moved to another branch while running still runs from this one.
	running, err := database.ServersPinning(database.ContentKindBranch, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete branch")
		return
	}
	if len(running) > 0 {
		writeError(w, http.StatusConflict, fmt.Sprintf("%s is still run by a server that was started from it (%s). Stop it first.", branch.Name, serverNames(running)))
		return
	}
	if snap := server.BranchInstallerDefault.Snapshot(); snap.Installing && snap.BranchID == id {
		writeError(w, http.StatusConflict, branch.Name+" is being installed. Wait until that has finished.")
		return
	}
	// Files first: when they cannot be removed the branch stays listed, instead
	// of leaving a folder that nothing knows about any more.
	if err := os.RemoveAll(branch.InstallPath); err != nil {
		log.Printf("[BRANCH] failed to remove install dir %s: %v", branch.InstallPath, err)
		writeError(w, http.StatusInternalServerError, "the branch's files could not be removed, so it was kept: "+err.Error())
		return
	}
	_ = contentver.RemoveAllBranchContent(id)
	if err := database.DeleteBranch(id); err != nil {
		if strings.Contains(err.Error(), "used by") {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to delete branch")
		return
	}
	problems.Forget(problems.SubjectBranch, id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func InstallBranchHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid branch id")
		return
	}
	if err := server.BranchInstallerDefault.Install(id); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func ListBranchBinariesHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid branch id")
		return
	}
	branch, err := database.GetBranch(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "branch not found")
		return
	}
	contentDir, err := server.ResolveBranchContentDir(branch)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to resolve branch path")
		return
	}
	bins := server.ListServerBinaries(contentDir)
	if bins == nil {
		bins = []string{}
	}
	preferred := ""
	if rel, ok := server.FindServerBinary(contentDir); ok {
		preferred = filepath.Base(filepath.FromSlash(rel))
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"binaries":  bins,
		"preferred": preferred,
	})
}

func BranchInstallStreamHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	ch := server.BranchInstallerDefault.Subscribe()
	defer server.BranchInstallerDefault.Unsubscribe(ch)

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

// --- Servers ---

func GetServersHandler(w http.ResponseWriter, r *http.Request) {
	servers, err := database.GetServers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch servers")
		return
	}
	if servers == nil {
		servers = []database.Server{}
	}
	p := auth.FromContext(r.Context())
	servers = filterServersForPrincipal(servers, p)
	writeJSON(w, http.StatusOK, servers)
}

func ReorderServersHandler(w http.ResponseWriter, r *http.Request) {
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
	if err := database.ReorderServers(body.IDs); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func filterServersForPrincipal(servers []database.Server, p *auth.Principal) []database.Server {
	if p == nil {
		return []database.Server{}
	}
	if p.IsFullAdmin {
		return servers
	}
	allowed := make(map[int]struct{}, len(p.ServerIDs))
	for _, id := range p.ServerIDs {
		allowed[id] = struct{}{}
	}
	out := make([]database.Server, 0, len(p.ServerIDs))
	for _, s := range servers {
		if _, ok := allowed[s.ID]; ok {
			out = append(out, s)
		}
	}
	return out
}

func CreateServerHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name          string `json:"name"`
		BranchID      int    `json:"branchId"`
		ModsetID      *int   `json:"modsetId"`
		GamePort      int    `json:"gamePort"`
		SteamPort     int    `json:"steamPort"`
		ProfileName   string `json:"profileName"`
		ServerBinary  string `json:"serverBinary"`
		CPUAffinity   []int  `json:"cpuAffinity"`
		MemoryLimitMB int    `json:"memoryLimitMB"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if body.Name == "" || body.BranchID == 0 {
		writeError(w, http.StatusBadRequest, "name and branchId required")
		return
	}
	body.ProfileName = strings.TrimSpace(body.ProfileName)
	if err := server.ValidateNewProfileName(body.ProfileName); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.GamePort == 0 {
		body.GamePort = 2302
	}
	if body.SteamPort == 0 {
		body.SteamPort = body.GamePort + 1
	}

	affinityCSV, err := normalizeAndCheckAffinity(0, body.CPUAffinity)
	if err != nil {
		writeAffinityError(w, err)
		return
	}
	memMB, err := server.ValidateMemoryLimitMB(body.MemoryLimitMB)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	baseSlug := server.SlugFromName(body.Name)
	slug := server.EnsureUniqueSlug(baseSlug, func(s string) bool {
		servers, _ := database.GetServers()
		for _, srv := range servers {
			if srv.Slug == s {
				return true
			}
		}
		return false
	})

	id, err := database.CreateServer(body.Name, slug, body.BranchID, body.ModsetID, body.GamePort, body.SteamPort, body.ProfileName, body.ServerBinary)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create server: "+err.Error())
		return
	}

	if affinityCSV != "" {
		if err := database.UpdateServerCPUAffinity(int(id), affinityCSV); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to set CPU affinity")
			return
		}
	}
	if memMB > 0 {
		if err := database.UpdateServerMemoryLimitMB(int(id), memMB); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to set memory limit")
			return
		}
	}

	if body.ModsetID != nil {
		if err := database.SeedServerModsFromModset(int(id), *body.ModsetID); err != nil {
			log.Printf("[SERVER] failed to seed mods from modset: %v", err)
		}
	}

	if err := server.ProvisionServer(int(id)); err != nil {
		log.Printf("[SERVER] provision warning on create: %v", err)
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{"id": id, "slug": slug})
}

func GetServerHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	writeJSON(w, http.StatusOK, srv)
}

func UpdateServerHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	var body struct {
		Name              string   `json:"name"`
		BranchID          int      `json:"branchId"`
		ModsetID          *int     `json:"modsetId"`
		GamePort          int      `json:"gamePort"`
		SteamPort         int      `json:"steamPort"`
		ProfileName       string   `json:"profileName"`
		ServerBinary      string   `json:"serverBinary"`
		ExtraLaunchParams string   `json:"extraLaunchParams"`
		EnabledCdlcs      []string `json:"enabledCdlcs"`
		CPUAffinity       *[]int   `json:"cpuAffinity"`
		MemoryLimitMB     *int     `json:"memoryLimitMB"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	existing, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	body.ProfileName = strings.TrimSpace(body.ProfileName)
	if err := server.ValidateProfileNameChange(existing.ProfileName, body.ProfileName); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Extra launch parameters are appended to the ones IDEAL builds and can name
	// any path on the host, so a per-server admin may only leave them as they are
	// or use the parameters that name none.
	p := auth.FromContext(r.Context())
	isFullAdmin := p != nil && p.IsFullAdmin
	if strings.TrimSpace(body.ExtraLaunchParams) != strings.TrimSpace(existing.ExtraLaunchParams) {
		if !isFullAdmin {
			if err := server.CheckRestrictedLaunchParams(body.ExtraLaunchParams); err != nil {
				writeError(w, http.StatusForbidden, err.Error())
				return
			}
		}
		if err := server.ValidateLaunchParamPaths(existing.Slug, body.ExtraLaunchParams); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := server.CheckOwnLaunchParams(body.ExtraLaunchParams); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	modsetChanged := !modsetIDsEqual(existing.ModsetID, body.ModsetID)
	cdlcsChanged := !stringSlicesEqual(existing.EnabledCdlcs, database.DecodeCdlcs(database.EncodeCdlcs(body.EnabledCdlcs)))
	if err := database.UpdateServer(id, body.Name, body.BranchID, body.ModsetID, body.GamePort, body.SteamPort, body.ProfileName, body.ServerBinary, body.ExtraLaunchParams, body.EnabledCdlcs); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update server")
		return
	}

	if isFullAdmin {
		if body.CPUAffinity != nil {
			affinityCSV, err := normalizeAndCheckAffinity(id, *body.CPUAffinity)
			if err != nil {
				writeAffinityError(w, err)
				return
			}
			if err := database.UpdateServerCPUAffinity(id, affinityCSV); err != nil {
				writeError(w, http.StatusInternalServerError, "failed to set CPU affinity")
				return
			}
		}
		if body.MemoryLimitMB != nil {
			memMB, err := server.ValidateMemoryLimitMB(*body.MemoryLimitMB)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			if err := database.UpdateServerMemoryLimitMB(id, memMB); err != nil {
				writeError(w, http.StatusInternalServerError, "failed to set memory limit")
				return
			}
		}
	}

	if modsetChanged {
		if body.ModsetID != nil {
			if err := database.SeedServerModsFromModset(id, *body.ModsetID); err != nil {
				log.Printf("[SERVER] failed to seed mods from modset: %v", err)
			}
		} else {
			// Clear workshop assignments but keep path-based custom mods.
			existingMods, _ := database.GetServerMods(id)
			var preserved []database.ServerMod
			for _, m := range existingMods {
				if m.ModID == nil && m.CustomPath != "" {
					preserved = append(preserved, m)
				}
			}
			if err := database.ReplaceServerMods(id, preserved); err != nil {
				log.Printf("[SERVER] failed to clear mods after modset removal: %v", err)
			}
		}
		if err := server.ProvisionServer(id); err != nil {
			log.Printf("[SERVER] provision after modset update: %v", err)
		}
	} else if cdlcsChanged {
		if err := server.ProvisionServer(id); err != nil {
			log.Printf("[SERVER] provision after cDLC update: %v", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func HostCPUTopologyHandler(w http.ResponseWriter, r *http.Request) {
	topo, err := server.GetCPUTopology()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to read CPU topology")
		return
	}
	writeJSON(w, http.StatusOK, topo)
}

func normalizeAndCheckAffinity(excludeServerID int, cpus []int) (string, error) {
	if cpus == nil {
		cpus = []int{}
	}
	topo, err := server.GetCPUTopology()
	if err != nil {
		return "", err
	}
	normalized, err := server.NormalizeAffinity(cpus, topo)
	if err != nil {
		return "", err
	}
	if err := server.FindAffinityConflict(excludeServerID, normalized); err != nil {
		return "", err
	}
	return server.FormatAffinity(normalized), nil
}

func writeAffinityError(w http.ResponseWriter, err error) {
	var conflict *server.AffinityConflictError
	if errors.As(err, &conflict) {
		writeError(w, http.StatusConflict, conflict.Error())
		return
	}
	writeError(w, http.StatusBadRequest, err.Error())
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func modsetIDsEqual(a, b *int) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func DeleteServerHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	end, err := server.Default.BeginExclusive(id, server.OpDelete, requestActor(r))
	if err != nil {
		writeLifecycleError(w, err)
		return
	}
	defer end()
	// Re-read now that no lifecycle operation can be changing the status.
	if srv, err = database.GetServer(id); err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	if srv.Status == database.ServerStatusRunning || srv.Status == database.ServerStatusStarting ||
		srv.Status == database.ServerStatusStopping {
		writeError(w, http.StatusConflict, "stop the server before deleting")
		return
	}
	server.Default.StopAllHeadless(id)
	instanceDir := server.InstanceDir(srv.Slug)
	if err := database.DeleteServer(id); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete server")
		return
	}
	if err := os.RemoveAll(instanceDir); err != nil {
		log.Printf("[SERVER] failed to remove instance dir: %v", err)
	}
	problems.Forget(problems.SubjectServer, id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// DuplicateServerHandler creates an independent copy of a server under a new name.
func DuplicateServerHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		writeError(w, http.StatusBadRequest, "name required")
		return
	}
	if _, err := database.GetServer(id); err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	res, err := server.DuplicateServer(id, body.Name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to duplicate server: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func ProvisionServerHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	if err := server.ProvisionServer(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func StartServerHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	if err := server.Default.Start(id, requestActor(r)); err != nil {
		writeLifecycleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// requestActor names the logged-in user for lifecycle events.
func requestActor(r *http.Request) server.Actor {
	if p := auth.FromContext(r.Context()); p != nil {
		if p.DisplayName != "" {
			return server.Actor(p.DisplayName)
		}
		if p.SubjectType == database.SubjectPasswordAdmin {
			return "admin"
		}
	}
	return "user"
}

// writeLifecycleError maps start/stop/restart failures to HTTP responses. Busy
// responses carry the running operation so the UI can say what's happening.
func writeLifecycleError(w http.ResponseWriter, err error) {
	var busy *server.BusyError
	if errors.As(err, &busy) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": busy.Error(), "op": string(busy.Op)})
		return
	}
	var conflict *server.AffinityConflictError
	if errors.As(err, &conflict) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeError(w, http.StatusInternalServerError, err.Error())
}

func StopServerHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	if err := server.Default.Stop(id, requestActor(r)); err != nil {
		writeLifecycleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ForceStopServerHandler kills a server now, overriding any graceful stop underway.
func ForceStopServerHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	if err := server.Default.ForceStop(id, requestActor(r)); err != nil {
		writeLifecycleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func RestartServerHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	if err := server.Default.Restart(id, requestActor(r)); err != nil {
		writeLifecycleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func ServerStatusHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	snap := server.Default.Snapshot()
	for _, s := range snap.Servers {
		if s.ID == id {
			writeJSON(w, http.StatusOK, s)
			return
		}
	}
	writeError(w, http.StatusNotFound, "server not found")
}

func ServersStreamHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	p := auth.FromContext(r.Context())
	ch := server.Default.Subscribe()
	defer server.Default.Unsubscribe(ch)

	for {
		select {
		case <-r.Context().Done():
			return
		case snap, ok := <-ch:
			if !ok {
				return
			}
			filtered := filterStatusSnapshot(snap, p)
			data, err := json.Marshal(filtered)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
		}
	}
}

func filterStatusSnapshot(snap server.AllStatusSnapshot, p *auth.Principal) server.AllStatusSnapshot {
	if p == nil {
		return server.AllStatusSnapshot{Servers: []server.StatusSnapshot{}}
	}
	if p.IsFullAdmin {
		return snap
	}
	allowed := make(map[int]struct{}, len(p.ServerIDs))
	for _, id := range p.ServerIDs {
		allowed[id] = struct{}{}
	}
	out := make([]server.StatusSnapshot, 0)
	for _, s := range snap.Servers {
		if _, ok := allowed[s.ID]; ok {
			out = append(out, s)
		}
	}
	return server.AllStatusSnapshot{Servers: out}
}

func ServerLaunchPreviewHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	args, err := server.BuildLaunchArgs(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, args)
}

// --- Server mods ---

func GetServerModsHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	mods, err := database.GetServerMods(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch server mods")
		return
	}
	if mods == nil {
		mods = []database.ServerMod{}
	}
	// Say why a custom mod is not loading, instead of leaving it to the log.
	for i := range mods {
		if mods[i].ModID == nil && mods[i].CustomPath != "" {
			if _, err := server.ResolveCustomModPath(mods[i].CustomPath); err != nil {
				mods[i].PathError = err.Error()
			}
		}
	}
	writeJSON(w, http.StatusOK, mods)
}

// PutServerModsHandler replaces a server's mod list. A custom mod path names a
// folder on the host, so only a full admin may add or change one; a per-server
// admin may keep, toggle, reorder and remove the paths already on the server.
func PutServerModsHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	var body []struct {
		ModID       *int   `json:"modId"`
		CustomPath  string `json:"customPath"`
		Label       string `json:"label"`
		IsServerMod bool   `json:"isServerMod"`
		Optional    bool   `json:"optional"`
		Enabled     *bool  `json:"enabled"`
		Source      string `json:"source"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}

	existing, err := database.GetServerMods(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch server mods")
		return
	}
	storedPaths := make(map[string]bool, len(existing))
	// Where each Workshop mod on the list came from. The page does not decide
	// that: a mod keeps the source it has, and one that is new was added by hand.
	storedSource := make(map[int]string, len(existing))
	for _, m := range existing {
		if m.CustomPath != "" {
			storedPaths[m.CustomPath] = true
		}
		if m.ModID != nil {
			storedSource[*m.ModID] = m.Source
		}
	}
	p := auth.FromContext(r.Context())
	isFullAdmin := p != nil && p.IsFullAdmin

	var mods []database.ServerMod
	for _, item := range body {
		if item.ModID == nil && item.CustomPath == "" {
			continue
		}
		if item.ModID != nil && item.CustomPath != "" {
			writeError(w, http.StatusBadRequest, "a mod entry is either a Workshop mod or a custom path, not both")
			return
		}
		enabled := true
		if item.Enabled != nil {
			enabled = *item.Enabled
		}
		source := database.ServerModSourceCustom
		if item.ModID != nil {
			source = database.ServerModSourceManual
			if storedSource[*item.ModID] == database.ServerModSourceModset {
				source = database.ServerModSourceModset
			}
		}
		// A path already on this server is kept exactly as stored and is not
		// checked here: it is checked wherever it is used, and one entry that no
		// longer passes must not stop the rest of the list from being saved.
		if item.CustomPath != "" && !storedPaths[item.CustomPath] {
			if !isFullAdmin {
				writeError(w, http.StatusForbidden, "only a full admin can add or change a custom mod path")
				return
			}
			cleaned, err := server.ValidateNewCustomModPath(item.CustomPath)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			if enabled {
				if err := server.ValidateCustomModPath(cleaned); err != nil {
					writeError(w, http.StatusBadRequest, err.Error())
					return
				}
			}
			item.CustomPath = cleaned
		}
		mods = append(mods, database.ServerMod{
			ServerID:    id,
			ModID:       item.ModID,
			CustomPath:  item.CustomPath,
			Label:       item.Label,
			IsServerMod: item.IsServerMod && !item.Optional,
			Optional:    item.Optional,
			Enabled:     enabled,
			Source:      source,
		})
	}

	if err := database.ReplaceServerMods(id, mods); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update server mods")
		return
	}
	server.RefreshDrift()
	if err := server.ProvisionServer(id); err != nil {
		log.Printf("[SERVER] provision after mod update: %v", err)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// GetServerModSignaturesHandler returns the signature/key check per server mod entry id.
func GetServerModSignaturesHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	reports, err := server.ServerModSignatures(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to check mod signatures")
		return
	}
	writeJSON(w, http.StatusOK, reports)
}

func DiscoverLocalModsHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	folders, err := utils.ListLocalModFolders(body.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	type item struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	out := make([]item, 0, len(folders))
	for _, f := range folders {
		out = append(out, item{Name: f.Name, Path: f.Path})
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"mods": out})
}

// --- Server keys ---

func GetServerKeysHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	baseKeys, modKeys, customKeys, err := server.ServerKeysPreview(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list keys")
		return
	}
	if baseKeys == nil {
		baseKeys = []string{}
	}
	if modKeys == nil {
		modKeys = []string{}
	}
	if customKeys == nil {
		customKeys = []database.ServerKey{}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"base":   baseKeys,
		"auto":   modKeys,
		"custom": customKeys,
	})
}

func RescanServerKeysHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	if _, err := database.GetServer(id); err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	if err := server.RescanKeys(id); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to rescan keys: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func UploadServerKeyHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}

	if err := r.ParseMultipartForm(10 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "failed to parse form")
		return
	}
	file, header, err := r.FormFile("key")
	if err != nil {
		writeError(w, http.StatusBadRequest, "failed to read key file")
		return
	}
	defer file.Close()

	if !strings.HasSuffix(strings.ToLower(header.Filename), ".bikey") {
		writeError(w, http.StatusBadRequest, "file must be a .bikey")
		return
	}

	keysStore := filepath.Join(server.InstanceDir(srv.Slug), "custom_keys")
	if err := os.MkdirAll(keysStore, 0755); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create keys store")
		return
	}
	destPath := filepath.Join(keysStore, header.Filename)
	out, err := os.Create(destPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save key")
		return
	}
	if _, err := io.Copy(out, file); err != nil {
		out.Close()
		writeError(w, http.StatusInternalServerError, "failed to write key")
		return
	}
	out.Close()

	keyID, err := database.AddServerKey(id, header.Filename, destPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to record key")
		return
	}
	_ = server.ProvisionServer(id)
	writeJSON(w, http.StatusOK, map[string]int64{"id": keyID})
}

func DeleteServerKeyHandler(w http.ResponseWriter, r *http.Request) {
	serverID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	keyID, err := strconv.Atoi(r.PathValue("keyId"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid key id")
		return
	}
	key, err := database.GetServerKey(keyID)
	if err != nil || key.ServerID != serverID {
		writeError(w, http.StatusNotFound, "key not found")
		return
	}
	_ = os.Remove(key.SourcePath)
	if err := database.DeleteServerKey(keyID); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete key")
		return
	}
	_ = server.ProvisionServer(serverID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Config ---

func GetServerConfigHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	name := r.PathValue("name")
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	content, err := server.ReadConfigFile(srv.Slug, name)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"content": content})
}

func PutServerConfigHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	name := r.PathValue("name")
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if err := server.WriteConfigFile(srv.Slug, name, body.Content); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if name == "server.cfg" {
		// The warning about the shared default admin password follows the file.
		server.CheckAdminPassword(srv)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// profileErrorStatus answers 400 for a profile name that is refused, so the
// caller sees it as something to fix in the server's settings.
func profileErrorStatus(err error, fallback int) int {
	if errors.Is(err, server.ErrInvalidProfileName) {
		return http.StatusBadRequest
	}
	return fallback
}

func ListProfileFilesHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	files, err := server.ListProfileFiles(srv.Slug, srv.ProfileName)
	if err != nil {
		writeError(w, profileErrorStatus(err, http.StatusInternalServerError), err.Error())
		return
	}
	if files == nil {
		files = []server.ProfileFileEntry{}
	}
	writeJSON(w, http.StatusOK, files)
}

func GetProfileFileHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	filename := r.PathValue("filename")
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	content, err := server.ReadProfileFile(srv.Slug, srv.ProfileName, filename)
	if err != nil {
		writeError(w, profileErrorStatus(err, http.StatusNotFound), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"content": content})
}

func PutProfileFileHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	filename := r.PathValue("filename")
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if err := server.WriteProfileFile(srv.Slug, srv.ProfileName, filename, body.Content); err != nil {
		writeError(w, profileErrorStatus(err, http.StatusInternalServerError), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func ListServerLogsHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	logs, err := server.ListLogs(srv.Slug)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if logs == nil {
		logs = []server.LogEntry{}
	}
	if sessionPath := server.Default.ActiveSessionLogPath(id); sessionPath != "" {
		if info, err := os.Stat(sessionPath); err == nil {
			name := filepath.Base(sessionPath)
			found := false
			for _, entry := range logs {
				if entry.Name == name {
					found = true
					break
				}
			}
			if !found {
				logs = append([]server.LogEntry{{
					Name:    name,
					Path:    sessionPath,
					Size:    info.Size(),
					ModTime: info.ModTime(),
				}}, logs...)
			}
		}
	}
	writeJSON(w, http.StatusOK, logs)
}

func GetServerLogHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	filename := r.PathValue("filename")
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	offset, limit, tail := logWindowParams(r)
	window, err := server.ReadLog(srv.Slug, filename, offset, limit, tail)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeLogWindow(w, window)
}

// logWindowParams reads which part of a log a request asks for: ?offset= and
// ?limit= in bytes, or ?tail=1 for the last limit bytes.
func logWindowParams(r *http.Request) (offset, limit int64, tail bool) {
	q := r.URL.Query()
	offset, _ = strconv.ParseInt(q.Get("offset"), 10, 64)
	limit, _ = strconv.ParseInt(q.Get("limit"), 10, 64)
	return offset, limit, q.Get("tail") == "1"
}

func writeLogWindow(w http.ResponseWriter, window *server.LogWindow) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"content":    window.Content,
		"totalSize":  window.TotalSize,
		"offset":     window.Offset,
		"nextOffset": window.NextOffset,
		"truncated":  window.NextOffset < window.TotalSize,
	})
}

// logSearchParams reads a log search request: ?q= the text, ?regex=1 to treat
// it as a regular expression, ?max= how many matching lines to return.
func logSearchParams(r *http.Request) (query string, useRegex bool, max int) {
	q := r.URL.Query()
	max, _ = strconv.Atoi(q.Get("max"))
	return q.Get("q"), q.Get("regex") == "1", max
}

// writeLogSearch answers a log search. A bad search term is the caller's
// mistake; a file that cannot be found or read is reported as missing.
func writeLogSearch(w http.ResponseWriter, r *http.Request, result *server.LogSearchResult, err error) {
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, result)
	case r.Context().Err() != nil:
		// The page went away while the file was being scanned.
	case strings.Contains(err.Error(), "search") || strings.Contains(err.Error(), "regular expression"):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusNotFound, err.Error())
	}
}

// SearchServerLogHandler looks for text in every line of one of a server's logs.
func SearchServerLogHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	query, useRegex, max := logSearchParams(r)
	result, err := server.SearchLog(r.Context(), srv.Slug, r.PathValue("filename"), query, useRegex, max)
	writeLogSearch(w, r, result, err)
}

func DownloadServerLogHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	filename := r.PathValue("filename")
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	f, name, err := server.OpenLogForDownload(srv.Slug, filename)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	http.ServeContent(w, r, name, info.ModTime(), f)
}

func DeleteServerLogHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	filename := r.PathValue("filename")
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	if err := server.DeleteLog(id, srv.Slug, filename); err != nil {
		msg := err.Error()
		status := http.StatusInternalServerError
		if strings.Contains(msg, "not found") {
			status = http.StatusNotFound
		} else if strings.Contains(msg, "cannot delete") || strings.Contains(msg, "invalid") {
			status = http.StatusConflict
		}
		writeError(w, status, msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func DeleteServerLogsHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	var body struct {
		Names []string `json:"names"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if len(body.Names) == 0 {
		writeError(w, http.StatusBadRequest, "names required")
		return
	}
	writeJSON(w, http.StatusOK, server.DeleteLogs(id, srv.Slug, body.Names))
}

func ServerLogStreamHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	const liveSeedBytes = 256 * 1024

	var rptOffset int64
	var sessionOffset int64
	rptLocked := false
	sessionSeeded := false
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}

	send := func(chunk, source string) {
		if chunk == "" {
			return
		}
		data, _ := json.Marshal(map[string]string{"chunk": chunk, "path": source})
		fmt.Fprintf(w, "data: %s\n\n", data)
		flusher.Flush()
	}

	rptFinder := server.NewRPTFinder(srv.Slug)
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			rptPath := rptFinder.Find(server.Default.ActiveRPTPath(id))
			if rptPath != "" {
				if !rptLocked {
					// Seed with recent history, then live-tail from EOF.
					chunk, size, err := server.ReadLogTail(rptPath, liveSeedBytes)
					if err == nil {
						rptOffset = size
						rptLocked = true
						send(chunk, rptPath)
					}
					continue
				}
				c, newOffset, err := server.TailLog(rptPath, rptOffset)
				if err == nil {
					rptOffset = newOffset
					if c != "" {
						send(c, rptPath)
					}
				}
				// Never fall back to session after locking — same lines often
				// appear in both and would show up as duplicates.
				continue
			}

			sessionPath := server.Default.ActiveSessionLogPath(id)
			if sessionPath == "" {
				continue
			}
			if !sessionSeeded {
				chunk, size, err := server.ReadLogTail(sessionPath, liveSeedBytes)
				if err == nil {
					sessionOffset = size
					sessionSeeded = true
					send(chunk, sessionPath)
				}
				continue
			}
			c, newOffset, err := server.TailLog(sessionPath, sessionOffset)
			if err == nil {
				sessionOffset = newOffset
				if c != "" {
					send(c, sessionPath)
				}
			}
		}
	}
}

// --- Missions ---

func ListMissionsHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	missions, err := server.ListMissions(srv.Slug)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if missions == nil {
		missions = []server.LogEntry{}
	}
	writeJSON(w, http.StatusOK, missions)
}

func UploadMissionHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}

	if err := r.ParseMultipartForm(server.MissionUploadMaxBytes); err != nil {
		writeError(w, http.StatusBadRequest, "file too large or invalid form")
		return
	}
	file, header, err := r.FormFile("mission")
	if err != nil {
		writeError(w, http.StatusBadRequest, "failed to read mission file")
		return
	}
	defer file.Close()

	if !strings.HasSuffix(strings.ToLower(header.Filename), ".pbo") {
		writeError(w, http.StatusBadRequest, "file must be a .pbo")
		return
	}
	if strings.Contains(header.Filename, "..") || strings.Contains(header.Filename, "/") {
		writeError(w, http.StatusBadRequest, "invalid filename")
		return
	}

	missionsDir := filepath.Join(server.InstanceDir(srv.Slug), "mpmissions")
	if err := os.MkdirAll(missionsDir, 0755); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create missions dir")
		return
	}
	destPath := filepath.Join(missionsDir, header.Filename)
	out, err := os.Create(destPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save mission")
		return
	}
	if _, err := io.Copy(out, file); err != nil {
		out.Close()
		writeError(w, http.StatusInternalServerError, "failed to write mission")
		return
	}
	out.Close()
	writeJSON(w, http.StatusOK, map[string]string{"name": header.Filename})
}

func DeleteMissionHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	name := r.PathValue("name")
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	if err := server.DeleteMission(srv.Slug, name); err != nil {
		msg := err.Error()
		status := http.StatusInternalServerError
		if strings.Contains(msg, "not found") {
			status = http.StatusNotFound
		} else if strings.Contains(msg, "invalid") || strings.Contains(msg, "must be") {
			status = http.StatusBadRequest
		}
		writeError(w, status, msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func DownloadMissionHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	name := r.PathValue("name")
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	f, filename, err := server.OpenMissionForDownload(srv.Slug, name)
	if err != nil {
		msg := err.Error()
		status := http.StatusNotFound
		if strings.Contains(msg, "invalid") || strings.Contains(msg, "must be") {
			status = http.StatusBadRequest
		}
		writeError(w, status, msg)
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	http.ServeContent(w, r, filename, info.ModTime(), f)
}

func DeleteMissionsHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	var body struct {
		Names []string `json:"names"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if len(body.Names) == 0 {
		writeError(w, http.StatusBadRequest, "names required")
		return
	}
	writeJSON(w, http.StatusOK, server.DeleteMissions(srv.Slug, body.Names))
}

// PutMissionHttpServeHandler toggles public HTTP mission serving for a server.
func PutMissionHttpServeHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	if _, err := database.GetServer(id); err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := database.SetMissionHttpServe(id, body.Enabled); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update setting")
		return
	}
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to reload server")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok":               true,
		"missionHttpServe": srv.MissionHttpServe,
		"missionHttpPath":  srv.MissionHttpPath,
	})
}

// PublicMissionDownloadHandler serves a mission PBO for Arma HTTP mission download.
// Unauthenticated; only responds when mission_http_serve is enabled for the slug.
func PublicMissionDownloadHandler(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	name := r.PathValue("name")
	if slug == "" || name == "" {
		http.NotFound(w, r)
		return
	}

	srv, err := database.GetServerBySlug(slug)
	if err != nil || !srv.MissionHttpServe {
		http.NotFound(w, r)
		return
	}

	f, filename, err := server.OpenMissionForDownload(srv.Slug, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	http.ServeContent(w, r, filename, info.ModTime(), f)
}
