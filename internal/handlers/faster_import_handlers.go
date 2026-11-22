package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/depot"
	"arma3modmanager/internal/faster"
	"arma3modmanager/internal/server"
	"arma3modmanager/internal/updatecheck"
)

// maxFasterConfigBytes bounds an uploaded FASTER user.config. FASTER repeats
// its whole mod library in every profile, twice, so the file grows with
// profiles times mods: eleven profiles and a hundred mods are 2 MB already.
const maxFasterConfigBytes = 32 << 20

// fasterImportMu lets one import run at a time, so two of them cannot pick the
// same folder name for a server.
var fasterImportMu sync.Mutex

type fasterModCounts struct {
	// Client mods are loaded by everyone, Server mods by the server only, and
	// Optional ones only lend their key.
	Client   int `json:"client"`
	Server   int `json:"server"`
	Optional int `json:"optional"`
}

type fasterDownload struct {
	WorkshopID string `json:"workshopId"`
	// SizeBytes is the mod's size as FASTER last saw it; 0 when unknown.
	SizeBytes int64 `json:"sizeBytes"`
}

// fasterProfileView is one FASTER profile as the preview shows it.
type fasterProfileView struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Hostname     string          `json:"hostname"`
	Port         int             `json:"port"`
	MaxPlayers   int             `json:"maxPlayers"`
	Headless     int             `json:"headless"`
	Mods         fasterModCounts `json:"mods"`
	Cdlcs        []string        `json:"cdlcs"`
	LaunchParams string          `json:"launchParams"`
	// Missions are the missions in the profile's rotation, whose files have to
	// be brought along by hand.
	Missions []string `json:"missions"`
	// Exists is true when a server of this name is in Ideal already.
	Exists bool `json:"exists"`
	// ToDownload are the profile's Workshop mods Ideal has no files of yet.
	ToDownload []fasterDownload `json:"toDownload"`
	Notes      []string         `json:"notes"`
}

type fasterBranchView struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
}

// fasterPreview says what a FASTER user.config holds and what importing it
// would create.
type fasterPreview struct {
	Profiles        []fasterProfileView `json:"profiles"`
	Branches        []fasterBranchView  `json:"branches"`
	DefaultBranchID int                 `json:"defaultBranchId"`
	// APIKey says what happens to FASTER's Steam Web API key: "set" when Ideal
	// has none and takes it, "kept" when Ideal has its own, "none" when
	// FASTER has none.
	APIKey string   `json:"apiKey"`
	Notes  []string `json:"notes"`
}

type fasterServerResult struct {
	ProfileID string `json:"profileId"`
	Name      string `json:"name"`
	// ServerID is 0 when the profile could not be imported; Error says why.
	ServerID   int      `json:"serverId"`
	Slug       string   `json:"slug,omitempty"`
	ModsetID   int      `json:"modsetId,omitempty"`
	ModsetName string   `json:"modsetName,omitempty"`
	Mods       int      `json:"mods"`
	Error      string   `json:"error,omitempty"`
	Notes      []string `json:"notes"`
}

type fasterImportResult struct {
	Servers   []fasterServerResult `json:"servers"`
	Created   int                  `json:"created"`
	Failed    int                  `json:"failed"`
	Enqueued  int                  `json:"enqueued"`
	APIKeySet bool                 `json:"apiKeySet"`
}

// readFasterConfig takes the uploaded user.config out of the request and
// parses it.
func readFasterConfig(w http.ResponseWriter, r *http.Request) (cfg *faster.Config, ok bool) {
	// ParseMultipartForm's argument is only what it keeps in memory; without
	// this the rest would go to temporary files with no end.
	r.Body = http.MaxBytesReader(w, r.Body, maxFasterConfigBytes+64<<10)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "the file is too large for a FASTER user.config (limit 32 MB)")
			return nil, false
		}
		writeError(w, http.StatusBadRequest, "failed to parse form")
		return nil, false
	}
	file, _, err := r.FormFile("config")
	if err != nil {
		writeError(w, http.StatusBadRequest, "failed to read file")
		return nil, false
	}
	defer file.Close()

	cfg, err = faster.Parse(file)
	if err != nil {
		if errors.Is(err, faster.ErrNotFaster) {
			writeError(w, http.StatusBadRequest, "This is not a FASTER user.config: it has no FASTER settings in it.")
			return nil, false
		}
		writeError(w, http.StatusBadRequest, "The file could not be read as a FASTER user.config: "+err.Error())
		return nil, false
	}
	if len(cfg.Profiles) == 0 {
		writeError(w, http.StatusBadRequest, "This FASTER settings file has no server profiles in it.")
		return nil, false
	}
	return cfg, true
}

// fasterLocalModPath returns the path to store for a local mod of FASTER's,
// and whether its folder is on this machine and usable as a mod.
func fasterLocalModPath(path string) (string, bool) {
	if strings.TrimSpace(path) == "" {
		return "", false
	}
	cleaned, err := server.ValidateNewCustomModPath(path)
	if err != nil {
		return "", false
	}
	if err := server.ValidateCustomModPath(cleaned); err != nil {
		return "", false
	}
	return cleaned, true
}

func fasterWorkshopIDs(spec faster.ServerSpec) []string {
	var ids []string
	for _, m := range spec.Mods {
		if !m.Local {
			ids = append(ids, m.WorkshopID)
		}
	}
	return ids
}

// fasterServerMods turns a profile's mods into a server's mod list. known are
// the catalogue's mods by Workshop id. missingLocal names the local mods whose
// folders are not on this machine; they are left off the list.
func fasterServerMods(spec faster.ServerSpec, known map[string]database.Mod) (mods []database.ServerMod, missingLocal []string) {
	for _, m := range spec.Mods {
		entry := database.ServerMod{Label: m.Name, IsServerMod: m.ServerMod, Optional: m.Optional, Enabled: true}
		if m.Local {
			path, ok := fasterLocalModPath(m.Path)
			if !ok {
				missingLocal = append(missingLocal, m.Name)
				continue
			}
			entry.CustomPath = path
			entry.Source = database.ServerModSourceCustom
		} else {
			have, ok := known[m.WorkshopID]
			if !ok {
				continue
			}
			id := have.ID
			entry.ModID, entry.Label, entry.Source = &id, have.Name, database.ServerModSourceModset
		}
		mods = append(mods, entry)
	}
	return mods, missingLocal
}

func missingLocalNote(names []string) string {
	list := strings.Join(names, ", ")
	if len(names) == 1 {
		return fmt.Sprintf("The local mod %s is not imported: its folder is not on this machine.", list)
	}
	return fmt.Sprintf("The local mods %s are not imported: their folders are not on this machine.", list)
}

// defaultFasterBranch picks the branch the preview offers first: the one
// FASTER ran, unless only the other of the two plain game branches is
// installed, in which case nothing has to be downloaded to start a server.
func defaultFasterBranch(branches []fasterBranchView, steamBranches map[int]string, profiling bool) int {
	want := ""
	if profiling {
		want = "profiling"
	}
	chosen := 0
	for _, b := range branches {
		if steamBranches[b.ID] == want {
			if b.Installed {
				return b.ID
			}
			if chosen == 0 {
				chosen = b.ID
			}
		}
	}
	for _, b := range branches {
		if sb := steamBranches[b.ID]; b.Installed && (sb == "" || sb == "profiling") {
			return b.ID
		}
	}
	if chosen == 0 && len(branches) > 0 {
		chosen = branches[0].ID
	}
	return chosen
}

func previewFasterImport(cfg *faster.Config) (*fasterPreview, error) {
	specs := cfg.Servers()

	servers, err := database.GetServers()
	if err != nil {
		return nil, err
	}
	taken := make(map[string]bool, len(servers))
	for _, s := range servers {
		taken[strings.ToLower(strings.TrimSpace(s.Name))] = true
	}

	var allIDs []string
	for _, spec := range specs {
		allIDs = append(allIDs, fasterWorkshopIDs(spec)...)
	}
	known, err := database.GetModsByWorkshopIDs(allIDs)
	if err != nil {
		return nil, err
	}

	view := &fasterPreview{Profiles: make([]fasterProfileView, 0, len(specs)), Notes: []string{}}
	for _, spec := range specs {
		p := fasterProfileView{
			ID: spec.ProfileID, Name: spec.Name, Hostname: spec.Hostname, Port: spec.Port,
			MaxPlayers: spec.MaxPlayers, Headless: spec.HeadlessCount,
			Cdlcs: append([]string{}, spec.Cdlcs...), LaunchParams: spec.ExtraLaunchParams,
			Missions: append([]string{}, spec.Missions...),
			Exists:   taken[strings.ToLower(spec.Name)],
			Notes:    append([]string{}, spec.Notes...), ToDownload: []fasterDownload{},
		}
		var missingLocal []string
		for _, m := range spec.Mods {
			if m.Local {
				if _, ok := fasterLocalModPath(m.Path); !ok {
					missingLocal = append(missingLocal, m.Name)
					continue
				}
			} else if have, ok := known[m.WorkshopID]; !ok || !have.Downloaded {
				p.ToDownload = append(p.ToDownload, fasterDownload{WorkshopID: m.WorkshopID, SizeBytes: m.SizeBytes})
			}
			switch {
			case m.Optional:
				p.Mods.Optional++
			case m.ServerMod:
				p.Mods.Server++
			default:
				p.Mods.Client++
			}
		}
		if len(missingLocal) > 0 {
			p.Notes = append(p.Notes, missingLocalNote(missingLocal))
		}
		view.Profiles = append(view.Profiles, p)
	}

	branches, err := database.GetBranches()
	if err != nil {
		return nil, err
	}
	steamBranches := make(map[int]string, len(branches))
	for i := range branches {
		b := &branches[i]
		steamBranches[b.ID] = b.SteamBranch
		view.Branches = append(view.Branches, fasterBranchView{ID: b.ID, Name: b.Name, Installed: server.BranchIsInstalled(b)})
	}
	view.DefaultBranchID = defaultFasterBranch(view.Branches, steamBranches, cfg.UsesProfiling())

	view.APIKey = "none"
	if cfg.Setting("SteamAPIKey") != "" {
		view.APIKey = "set"
		if current, _ := database.GetConfig(); current != nil && strings.TrimSpace(current.ApiKey) != "" {
			view.APIKey = "kept"
		}
	}
	return view, nil
}

// importFasterProfile creates one profile's modset and server. A profile that
// fails leaves no server and no new modset behind; mods it put into the
// catalogue stay there.
func importFasterProfile(spec faster.ServerSpec, branchID int) fasterServerResult {
	res := fasterServerResult{ProfileID: spec.ProfileID, Name: spec.Name, Notes: append([]string{}, spec.Notes...)}
	fail := func(what string, err error) fasterServerResult {
		log.Printf("[IMPORT] FASTER profile %q: %s: %v", spec.Name, what, err)
		res.Error = what + ": " + err.Error()
		res.ModsetID, res.ModsetName = 0, ""
		return res
	}

	var refs []database.ModRef
	for _, m := range spec.Mods {
		if !m.Local {
			refs = append(refs, database.ModRef{WorkshopID: m.WorkshopID, Name: m.Name})
		}
	}

	var modsetID *int
	createdModset := false
	if len(refs) > 0 {
		existing, err := database.GetModsetByName(spec.Name)
		if err != nil {
			return fail("could not read the modsets", err)
		}
		if existing == nil {
			id, err := database.CreateModsetWithMods(spec.Name, refs)
			if err != nil {
				return fail("could not create the modset", err)
			}
			modsetID, createdModset = &id, true
		} else {
			if err := database.ApplyModsetDiff(existing.ID, refs, nil); err != nil {
				return fail("could not add the mods to the modset", err)
			}
			id := existing.ID
			modsetID = &id
			res.Notes = append(res.Notes, fmt.Sprintf("A modset named %q existed already; this profile's mods were added to it.", spec.Name))
		}
		res.ModsetID, res.ModsetName = *modsetID, spec.Name
	}
	undoModset := func() {
		if createdModset {
			if err := database.DeleteModset(*modsetID); err != nil {
				log.Printf("[IMPORT] cleanup: delete modset %d: %v", *modsetID, err)
			}
		}
	}

	known, err := database.GetModsByWorkshopIDs(fasterWorkshopIDs(spec))
	if err != nil {
		undoModset()
		return fail("could not read the mods", err)
	}
	mods, missingLocal := fasterServerMods(spec, known)
	if len(missingLocal) > 0 {
		res.Notes = append(res.Notes, missingLocalNote(missingLocal))
	}

	created, err := server.CreateImportedServer(server.ImportSpec{
		Name: spec.Name, BranchID: branchID, ModsetID: modsetID, GamePort: spec.Port,
		Binary: spec.Binary, ExtraLaunchParams: spec.ExtraLaunchParams, EnabledCdlcs: spec.Cdlcs,
		HeadlessCount: spec.HeadlessCount,
		ServerCfg:     spec.ServerCfg, BasicCfg: spec.BasicCfg, ArmaProfile: spec.ArmaProfile,
		Mods: mods,
	})
	if err != nil {
		undoModset()
		return fail("could not create the server", err)
	}
	res.ServerID, res.Slug, res.Mods = created.ID, created.Slug, len(mods)
	res.Notes = append(res.Notes, created.Notes...)
	return res
}

// takeFasterAPIKey saves FASTER's Steam Web API key when Ideal has none.
func takeFasterAPIKey(cfg *faster.Config) bool {
	key := cfg.Setting("SteamAPIKey")
	if key == "" {
		return false
	}
	current, err := database.GetConfig()
	if err != nil {
		log.Printf("[IMPORT] could not read the settings to save the API key: %v", err)
		return false
	}
	if current == nil {
		err = database.SaveConfig("", "", key, depot.DownloaderGoSteam, "", "", 4, 0, "", false, false)
	} else {
		if strings.TrimSpace(current.ApiKey) != "" {
			return false
		}
		err = database.SaveConfig(current.Username, current.Password, key, current.Downloader, current.SteamCmdPath,
			current.DepotDownloaderPath, current.MaxConcurrentDownloads, current.UpdateCheckIntervalMinutes,
			current.DiscordWebhookURL, current.AutoDownloadUpdates, current.UseDocker)
	}
	if err != nil {
		log.Printf("[IMPORT] could not save the API key: %v", err)
		return false
	}
	updatecheck.Default.Reload()
	// The key is a secret from now on and must not show in the log.
	RefreshLogSecrets()
	return true
}

// ImportFasterHandler imports the server profiles of a FASTER user.config.
//
//	POST /api/import/faster?dryRun=1   say what the file holds; change nothing
//	POST /api/import/faster            create the chosen profiles' servers
//
// The file is the multipart field "config". The import also takes the field
// "options": {"profiles": [profile ids], "branchId": n, "download": bool}.
//
// Each profile becomes a stopped server with FASTER's server.cfg, basic.cfg
// and difficulty profile as they were, and a modset of its name. Nothing that
// exists is changed, except that a modset of the same name gets the profile's
// mods added. One profile failing does not stop the others.
func ImportFasterHandler(w http.ResponseWriter, r *http.Request) {
	cfg, ok := readFasterConfig(w, r)
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	if !ok {
		return
	}

	if queryFlag(r, "dryRun") {
		view, err := previewFasterImport(cfg)
		if err != nil {
			log.Printf("[IMPORT] FASTER preview failed: %v", err)
			writeError(w, http.StatusInternalServerError, "failed to compare the file with what Ideal has")
			return
		}
		writeJSON(w, http.StatusOK, view)
		return
	}

	var options struct {
		Profiles []string `json:"profiles"`
		BranchID int      `json:"branchId"`
		Download bool     `json:"download"`
	}
	if err := json.Unmarshal([]byte(r.FormValue("options")), &options); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if len(options.Profiles) == 0 {
		writeError(w, http.StatusBadRequest, "choose at least one profile to import")
		return
	}
	if _, err := database.GetBranch(options.BranchID); err != nil {
		writeError(w, http.StatusBadRequest, "choose the branch the servers run on")
		return
	}
	specs := cfg.Servers()
	byID := make(map[string]faster.ServerSpec, len(specs))
	for _, s := range specs {
		byID[s.ProfileID] = s
	}
	wanted := make(map[string]bool, len(options.Profiles))
	for _, id := range options.Profiles {
		if _, ok := byID[id]; !ok {
			writeError(w, http.StatusBadRequest, "the file has no profile "+fmt.Sprintf("%q", id))
			return
		}
		wanted[id] = true
	}

	fasterImportMu.Lock()
	defer fasterImportMu.Unlock()

	out := fasterImportResult{Servers: []fasterServerResult{}}
	var importedIDs []string
	// In the file's order, which is the order FASTER shows them in.
	for _, spec := range specs {
		if !wanted[spec.ProfileID] {
			continue
		}
		res := importFasterProfile(spec, options.BranchID)
		if res.ServerID == 0 {
			out.Failed++
		} else {
			out.Created++
			importedIDs = append(importedIDs, fasterWorkshopIDs(spec)...)
		}
		out.Servers = append(out.Servers, res)
	}

	if options.Download && len(importedIDs) > 0 {
		known, err := database.GetModsByWorkshopIDs(importedIDs)
		if err != nil {
			log.Printf("[IMPORT] could not queue the imported mods: %v", err)
		}
		var missing []database.Mod
		queued := make(map[string]bool)
		// In the profiles' order, so the first server's mods come first.
		for _, id := range importedIDs {
			if m, ok := known[id]; ok && !m.Downloaded && !queued[id] {
				queued[id] = true
				missing = append(missing, m)
			}
		}
		if len(missing) > 0 {
			out.Enqueued = enqueueDownloads(missing)
		}
	}
	if out.Created > 0 {
		out.APIKeySet = takeFasterAPIKey(cfg)
	}

	log.Printf("[IMPORT] FASTER import: %d server(s) created, %d failed, %d mod(s) queued", out.Created, out.Failed, out.Enqueued)
	writeJSON(w, http.StatusOK, out)
}
