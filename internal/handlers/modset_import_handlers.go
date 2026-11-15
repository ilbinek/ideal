package handlers

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/parser"
)

// maxPresetBytes bounds an uploaded launcher preset. A row is a few hundred
// bytes, so even a preset of a thousand mods stays under half of this.
const maxPresetBytes = 2 << 20

type presetMod struct {
	ID         int    `json:"id,omitempty"`
	WorkshopID string `json:"workshopId"`
	Name       string `json:"name"`
	// Known is true when the catalogue has the mod already.
	Known      bool `json:"known"`
	Downloaded bool `json:"downloaded"`
}

// presetImport describes what importing a preset does, or did, to a modset.
type presetImport struct {
	// Name is the name the preset carries (or its file name).
	Name string `json:"name"`
	// ModsetID is the modset that is changed; 0 before a new one is created.
	ModsetID   int    `json:"modsetId"`
	ModsetName string `json:"modsetName"`
	// Add and Remove are the difference between the preset and the modset.
	Add       []presetMod `json:"add"`
	Remove    []presetMod `json:"remove"`
	Unchanged int         `json:"unchanged"`
	// Total is how many Workshop mods the preset lists. Count is the same
	// number under the name the first version of this route used.
	Total int `json:"total"`
	Count int `json:"count"`
	// SkippedLocal counts the preset's local mods, which cannot be imported.
	SkippedLocal int `json:"skippedLocal"`
	// ToDownload counts the preset's mods that are not downloaded yet.
	ToDownload int  `json:"toDownload"`
	Applied    bool `json:"applied"`
	Enqueued   int  `json:"enqueued"`
}

func queryFlag(r *http.Request, name string) bool {
	v := r.URL.Query().Get(name)
	return v == "1" || v == "true"
}

// readPreset takes the uploaded preset out of the request and parses it.
func readPreset(w http.ResponseWriter, r *http.Request) (preset *parser.Preset, fileName string, ok bool) {
	// ParseMultipartForm's argument is only what it keeps in memory; without
	// this the rest would go to temporary files with no end.
	r.Body = http.MaxBytesReader(w, r.Body, maxPresetBytes+64<<10)
	if err := r.ParseMultipartForm(maxPresetBytes); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "the file is too large for a launcher preset (limit 2 MB)")
			return nil, "", false
		}
		writeError(w, http.StatusBadRequest, "failed to parse form")
		return nil, "", false
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("modset")
	if err != nil {
		writeError(w, http.StatusBadRequest, "failed to read file")
		return nil, "", false
	}
	defer file.Close()

	preset, err = parser.ParsePreset(file)
	if err != nil {
		writeError(w, http.StatusBadRequest, "failed to read the preset: "+err.Error())
		return nil, "", false
	}
	if len(preset.Mods) == 0 {
		msg := "No Workshop mods found in this file. Is it a preset exported from the Arma 3 Launcher?"
		if preset.Local > 0 {
			msg = fmt.Sprintf("This preset lists only local mods (%d), which cannot be imported.", preset.Local)
		}
		writeError(w, http.StatusBadRequest, msg)
		return nil, "", false
	}
	return preset, header.Filename, true
}

// presetName picks the modset name for a preset: its own, else its file name.
func presetName(preset *parser.Preset, fileName string) string {
	if preset.Name != "" {
		return preset.Name
	}
	base := filepath.Base(strings.ReplaceAll(fileName, `\`, "/"))
	if stem := strings.TrimSpace(strings.TrimSuffix(base, filepath.Ext(base))); stem != "" && stem != "." {
		return stem
	}
	return "Imported preset"
}

// diffPreset compares a preset with a modset (nil for a new one).
func diffPreset(preset *parser.Preset, target *database.Modset) (view presetImport, add []database.ModRef, remove []int, err error) {
	ids := make([]string, len(preset.Mods))
	for i, m := range preset.Mods {
		ids[i] = m.WorkshopID
	}
	known, err := database.GetModsByWorkshopIDs(ids)
	if err != nil {
		return view, nil, nil, err
	}

	current := map[string]database.Mod{}
	var currentList []database.Mod
	if target != nil {
		view.ModsetID, view.ModsetName = target.ID, target.Name
		if currentList, err = database.GetMods(target.ID); err != nil {
			return view, nil, nil, err
		}
		for _, m := range currentList {
			current[m.WorkshopID] = m
		}
	}

	view.Add, view.Remove = []presetMod{}, []presetMod{}
	view.Total, view.Count, view.SkippedLocal = len(preset.Mods), len(preset.Mods), preset.Local
	inPreset := make(map[string]bool, len(preset.Mods))
	for _, m := range preset.Mods {
		inPreset[m.WorkshopID] = true
		have, isKnown := known[m.WorkshopID]
		if !isKnown || !have.Downloaded {
			view.ToDownload++
		}
		if _, ok := current[m.WorkshopID]; ok {
			view.Unchanged++
			continue
		}
		entry := presetMod{WorkshopID: m.WorkshopID, Name: m.Name, Known: isKnown}
		if isKnown {
			entry.ID, entry.Name, entry.Downloaded = have.ID, have.Name, have.Downloaded
		}
		view.Add = append(view.Add, entry)
		add = append(add, database.ModRef{WorkshopID: m.WorkshopID, Name: m.Name})
	}
	for _, m := range currentList {
		// A mod without a Workshop id is not something a preset can name.
		if m.WorkshopID == "" || inPreset[m.WorkshopID] {
			continue
		}
		view.Remove = append(view.Remove, presetMod{ID: m.ID, WorkshopID: m.WorkshopID, Name: m.Name, Known: true, Downloaded: m.Downloaded})
		remove = append(remove, m.ID)
	}
	return view, add, remove, nil
}

// ImportModsetHandler imports a launcher preset.
//
//	POST /api/modsets/import        a new modset, named after the preset
//	POST /api/modsets/{id}/import   make that modset match the preset
//
// With ?dryRun=1 nothing is changed and the answer says what would be: which
// mods come in, which go out. A dry run of the first form against a name that
// is taken describes the update of that modset instead, so the page can offer
// it; the import itself then has to name the modset. With ?download=1 the
// preset's mods that are not downloaded yet are queued.
//
// A mod that leaves a modset stays in the catalogue with its files.
func ImportModsetHandler(w http.ResponseWriter, r *http.Request) {
	dryRun := queryFlag(r, "dryRun")

	var target *database.Modset
	explicit := r.PathValue("id") != ""
	if explicit {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid modset id")
			return
		}
		if target, err = database.GetModset(id); err != nil {
			if errors.Is(err, database.ErrModsetNotFound) {
				writeError(w, http.StatusNotFound, "modset not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "failed to read the modset")
			return
		}
	}

	preset, fileName, ok := readPreset(w, r)
	if !ok {
		return
	}
	name := presetName(preset, fileName)

	if !explicit {
		existing, err := database.GetModsetByName(name)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to read the modsets")
			return
		}
		if existing != nil {
			if !dryRun {
				writeError(w, http.StatusConflict, fmt.Sprintf("A modset named %q exists already. Re-import the preset into it instead.", name))
				return
			}
			target = existing
		}
	}

	view, add, remove, err := diffPreset(preset, target)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to compare the preset with the modset")
		return
	}
	view.Name = name
	if dryRun {
		writeJSON(w, http.StatusOK, view)
		return
	}

	if target == nil {
		id, err := database.CreateModsetWithMods(name, add)
		if err != nil {
			if errors.Is(err, database.ErrModsetNameTaken) {
				writeError(w, http.StatusConflict, fmt.Sprintf("A modset named %q exists already.", name))
				return
			}
			log.Printf("[MODS] preset import failed: %v", err)
			writeError(w, http.StatusInternalServerError, "failed to create the modset")
			return
		}
		view.ModsetID, view.ModsetName = id, name
		log.Printf("[MODS] imported preset %q as a new modset with %d mod(s)", name, len(add))
	} else {
		if err := database.ApplyModsetDiff(target.ID, add, remove); err != nil {
			log.Printf("[MODS] preset re-import into modset %d failed: %v", target.ID, err)
			writeError(w, http.StatusInternalServerError, "failed to update the modset")
			return
		}
		log.Printf("[MODS] re-imported preset %q into modset %q: %d added, %d removed, %d unchanged",
			name, target.Name, len(add), len(remove), view.Unchanged)
	}
	view.Applied = true

	if queryFlag(r, "download") {
		mods, err := database.GetMods(view.ModsetID)
		if err != nil {
			log.Printf("[MODS] could not queue the preset's mods: %v", err)
		}
		var missing []database.Mod
		for _, m := range mods {
			if !m.Downloaded {
				missing = append(missing, m)
			}
		}
		if len(missing) > 0 {
			view.Enqueued = enqueueDownloads(missing)
		}
	}
	writeJSON(w, http.StatusOK, view)
}
