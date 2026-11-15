package handlers

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/server"
)

// modsetDiffEntry is one mod in the difference between a server and its modset.
type modsetDiffEntry struct {
	ModID      int    `json:"modId"`
	WorkshopID string `json:"workshopId"`
	Name       string `json:"name"`
	Downloaded bool   `json:"downloaded"`
}

// modsetDiff says how a server's mod list differs from its modset.
//
// A server copies its modset's mods when the modset is chosen and is on its
// own from then on, so the modset can change (a preset re-imported, a mod
// added) without the server following. This is what following would mean.
type modsetDiff struct {
	// ModsetID is 0 when the server has no modset; the rest is then empty.
	ModsetID   int    `json:"modsetId"`
	ModsetName string `json:"modsetName"`
	// Add are mods of the modset the server does not have.
	Add []modsetDiffEntry `json:"add"`
	// Remove are mods the server got from the modset that have left it.
	Remove []modsetDiffEntry `json:"remove"`
	// Extra are mods someone added to the server by hand that the modset
	// does not hold. Following the modset does not require removing them.
	Extra []modsetDiffEntry `json:"extra"`
	// Unchanged counts the mods both have.
	Unchanged int `json:"unchanged"`
}

// computeModsetDiff compares a server's list with its modset's mods. lookup
// describes mods that are on the server but not in the modset.
func computeModsetDiff(serverMods []database.ServerMod, modsetMods []database.Mod, lookup map[int]database.Mod) modsetDiff {
	diff := modsetDiff{Add: []modsetDiffEntry{}, Remove: []modsetDiffEntry{}, Extra: []modsetDiffEntry{}}

	inModset := make(map[int]bool, len(modsetMods))
	for _, m := range modsetMods {
		inModset[m.ID] = true
	}
	onServer := make(map[int]bool, len(serverMods))
	for _, sm := range serverMods {
		if sm.ModID == nil || onServer[*sm.ModID] {
			continue
		}
		onServer[*sm.ModID] = true
		if inModset[*sm.ModID] {
			diff.Unchanged++
			continue
		}
		entry := modsetDiffEntry{ModID: *sm.ModID, Name: sm.Label}
		if m, ok := lookup[*sm.ModID]; ok {
			entry.WorkshopID, entry.Name, entry.Downloaded = m.WorkshopID, m.Name, m.Downloaded
		}
		if sm.Source == database.ServerModSourceModset {
			diff.Remove = append(diff.Remove, entry)
		} else {
			diff.Extra = append(diff.Extra, entry)
		}
	}
	for _, m := range modsetMods {
		if !onServer[m.ID] {
			diff.Add = append(diff.Add, modsetDiffEntry{ModID: m.ID, WorkshopID: m.WorkshopID, Name: m.Name, Downloaded: m.Downloaded})
		}
	}
	return diff
}

// loadModsetDiff reads what computeModsetDiff needs for one server.
func loadModsetDiff(serverID int) (modsetDiff, []database.ServerMod, error) {
	srv, err := database.GetServer(serverID)
	if err != nil {
		return modsetDiff{}, nil, err
	}
	serverMods, err := database.GetServerMods(serverID)
	if err != nil {
		return modsetDiff{}, nil, err
	}
	if srv.ModsetID == nil {
		return computeModsetDiff(nil, nil, nil), serverMods, nil
	}
	modset, err := database.GetModset(*srv.ModsetID)
	if err != nil {
		if errors.Is(err, database.ErrModsetNotFound) {
			return computeModsetDiff(nil, nil, nil), serverMods, nil
		}
		return modsetDiff{}, nil, err
	}
	modsetMods, err := database.GetMods(modset.ID)
	if err != nil {
		return modsetDiff{}, nil, err
	}

	inModset := make(map[int]bool, len(modsetMods))
	for _, m := range modsetMods {
		inModset[m.ID] = true
	}
	var others []int
	for _, sm := range serverMods {
		if sm.ModID != nil && !inModset[*sm.ModID] {
			others = append(others, *sm.ModID)
		}
	}
	lookup := map[int]database.Mod{}
	if len(others) > 0 {
		mods, err := database.GetModsByIDs(others)
		if err != nil {
			return modsetDiff{}, nil, err
		}
		for _, m := range mods {
			lookup[m.ID] = m
		}
	}

	diff := computeModsetDiff(serverMods, modsetMods, lookup)
	diff.ModsetID, diff.ModsetName = modset.ID, modset.Name
	return diff, serverMods, nil
}

// GetServerModsetDiffHandler reports how a server's mods differ from its modset.
func GetServerModsetDiffHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	diff, _, err := loadModsetDiff(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to compare the server with its modset")
		return
	}
	writeJSON(w, http.StatusOK, diff)
}

// applyModsetSync returns the server's list after taking the chosen changes:
// mods to add go to the end, in the modset's order; everything that stays
// keeps its place, its load mode and whether it is switched on. ok is false
// when a chosen mod is not part of the difference (any more).
func applyModsetSync(serverID int, serverMods []database.ServerMod, diff modsetDiff, add, remove []int) (next []database.ServerMod, added, removed int, ok bool) {
	addable := make(map[int]modsetDiffEntry, len(diff.Add))
	for _, e := range diff.Add {
		addable[e.ModID] = e
	}
	removable := make(map[int]bool, len(diff.Remove)+len(diff.Extra))
	for _, e := range diff.Remove {
		removable[e.ModID] = true
	}
	for _, e := range diff.Extra {
		removable[e.ModID] = true
	}

	wantAdd := make(map[int]bool, len(add))
	for _, id := range add {
		if _, known := addable[id]; !known {
			return nil, 0, 0, false
		}
		wantAdd[id] = true
	}
	wantRemove := make(map[int]bool, len(remove))
	for _, id := range remove {
		if !removable[id] {
			return nil, 0, 0, false
		}
		wantRemove[id] = true
	}

	for _, sm := range serverMods {
		if sm.ModID != nil && wantRemove[*sm.ModID] {
			removed++
			continue
		}
		next = append(next, sm)
	}
	for _, e := range diff.Add {
		if !wantAdd[e.ModID] {
			continue
		}
		modID := e.ModID
		next = append(next, database.ServerMod{
			ServerID: serverID,
			ModID:    &modID,
			Label:    e.Name,
			Enabled:  true,
			Source:   database.ServerModSourceModset,
		})
		added++
	}
	return next, added, removed, true
}

// SyncServerModsetHandler brings a server's mods in line with its modset, as
// far as the request chooses: {"add": [modId…], "remove": [modId…]}. Both
// lists are checked against the difference as it is now, so a choice made on
// an outdated preview is refused instead of half applied.
func SyncServerModsetHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	var body struct {
		Add    []int `json:"add"`
		Remove []int `json:"remove"`
	}
	if !decodeSmallJSON(w, r, &body) {
		return
	}
	if len(body.Add) == 0 && len(body.Remove) == 0 {
		writeError(w, http.StatusBadRequest, "nothing chosen to add or remove")
		return
	}

	diff, serverMods, err := loadModsetDiff(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to compare the server with its modset")
		return
	}
	if diff.ModsetID == 0 {
		writeError(w, http.StatusConflict, "this server has no modset to follow")
		return
	}
	next, added, removed, ok := applyModsetSync(id, serverMods, diff, body.Add, body.Remove)
	if !ok {
		writeError(w, http.StatusConflict, "The modset or the server's mods changed in the meantime. Look at the changes again.")
		return
	}
	if err := database.ReplaceServerMods(id, next); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update server mods")
		return
	}
	log.Printf("[SERVER] server %d synced with modset %q: %d added, %d removed", id, diff.ModsetName, added, removed)
	server.RefreshDrift()
	if err := server.ProvisionServer(id); err != nil {
		log.Printf("[SERVER] provision after modset sync: %v", err)
	}

	after, _, err := loadModsetDiff(id)
	if err != nil {
		after = modsetDiff{ModsetID: diff.ModsetID, ModsetName: diff.ModsetName}
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added, "removed": removed, "diff": after})
}
