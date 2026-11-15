package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/queue"
	"arma3modmanager/internal/workshop"
)

// maxBulkMods is how many Workshop items one "add mods" request may name.
const maxBulkMods = 500

// maxBulkBody bounds the pasted text: 500 Workshop links are about 40 kB.
const maxBulkBody = 256 << 10

// enqueueDownloads hands mods to the download queue. Tests replace it.
var enqueueDownloads = func(mods []database.Mod) int { return queue.Default.Enqueue(mods) }

// Outcomes of adding one Workshop item.
const (
	bulkAdded     = "added"      // new in the catalogue
	bulkExisting  = "existing"   // was in the catalogue already
	bulkNotFound  = "not_found"  // Steam knows no such item, or it is hidden
	bulkWrongGame = "wrong_game" // a Workshop item of another game
)

type bulkModResult struct {
	WorkshopID string `json:"workshopId"`
	Name       string `json:"name,omitempty"`
	ModID      int    `json:"modId,omitempty"`
	Status     string `json:"status"`
	// Linked is true when the mod was newly put into the chosen modset.
	Linked bool `json:"linked,omitempty"`
}

type bulkAddResponse struct {
	Results []bulkModResult `json:"results"`
	// Rejected are pasted entries that are neither an id nor a Workshop link
	// (the first few); RejectedCount is how many there were.
	Rejected      []string `json:"rejected"`
	RejectedCount int      `json:"rejectedCount"`
	Added         int      `json:"added"`
	Existing      int      `json:"existing"`
	Linked        int      `json:"linked"`
	Failed        int      `json:"failed"`
	Enqueued      int      `json:"enqueued"`
}

// BulkAddModsHandler adds every Workshop item named in a pasted text: bare ids
// and Workshop links, in any mix. Mods the catalogue has already need no
// lookup; the others are looked up on Steam in one go. Nothing is written
// unless the lookup worked, and then everything usable is written together.
func BulkAddModsHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text     string `json:"text"`
		ModsetID *int   `json:"modsetId"`
		Download bool   `json:"download"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBulkBody)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "that is too much text for one go")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}

	ids, rejected, rejectedCount := workshop.ParseIDs(body.Text)
	if len(ids) == 0 {
		writeError(w, http.StatusBadRequest, "no Workshop IDs or Workshop links found in the text")
		return
	}
	if len(ids) > maxBulkMods {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("%d mods at once is too many; the limit is %d", len(ids), maxBulkMods))
		return
	}
	if body.ModsetID != nil {
		if _, err := database.GetModset(*body.ModsetID); err != nil {
			if errors.Is(err, database.ErrModsetNotFound) {
				writeError(w, http.StatusNotFound, "modset not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "failed to read the modset")
			return
		}
	}

	known, err := database.GetModsByWorkshopIDs(ids)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to read the mod catalogue")
		return
	}
	var unknown []string
	for _, id := range ids {
		if _, ok := known[id]; !ok {
			unknown = append(unknown, id)
		}
	}

	// What Steam says about the ones the catalogue does not have.
	titles := make(map[string]string, len(unknown))
	refused := make(map[string]string)
	if len(unknown) > 0 {
		config, err := database.GetConfig()
		if err != nil || config == nil || config.ApiKey == "" {
			writeError(w, http.StatusBadRequest, "Steam API key not configured. Set it in Settings to add new mods.")
			return
		}
		details, err := workshop.GetModDetails(unknown, config.ApiKey)
		if err != nil {
			writeError(w, http.StatusBadGateway, "could not look the mods up on Steam: "+err.Error())
			return
		}
		byID := make(map[string]workshop.Details, len(details))
		for _, d := range details {
			byID[d.PublishedFileID] = d
		}
		for _, id := range unknown {
			d, ok := byID[id]
			switch {
			case !ok || d.Result != 1:
				refused[id] = bulkNotFound
			case d.ConsumerAppID != 0 && d.ConsumerAppID != workshop.ArmaAppID:
				refused[id] = bulkWrongGame
				titles[id] = d.Title
			case d.Title == "":
				titles[id] = "Workshop item " + id
			default:
				titles[id] = d.Title
			}
		}
	}

	refs := make([]database.ModRef, 0, len(ids))
	for _, id := range ids {
		if _, bad := refused[id]; bad {
			continue
		}
		refs = append(refs, database.ModRef{WorkshopID: id, Name: titles[id]})
	}
	added, err := database.AddModsBulk(body.ModsetID, refs)
	if err != nil {
		if errors.Is(err, database.ErrModsetNotFound) {
			writeError(w, http.StatusNotFound, "modset not found")
			return
		}
		log.Printf("[MODS] bulk add failed: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to add the mods")
		return
	}
	addedByID := make(map[string]database.AddedMod, len(added))
	for _, a := range added {
		addedByID[a.WorkshopID] = a
	}

	resp := bulkAddResponse{Results: make([]bulkModResult, 0, len(ids)), Rejected: rejected, RejectedCount: rejectedCount}
	if resp.Rejected == nil {
		resp.Rejected = []string{}
	}
	var toDownload []database.Mod
	for _, id := range ids {
		if status, bad := refused[id]; bad {
			resp.Results = append(resp.Results, bulkModResult{WorkshopID: id, Name: titles[id], Status: status})
			resp.Failed++
			continue
		}
		a := addedByID[id]
		res := bulkModResult{WorkshopID: id, ModID: a.ModID, Linked: a.Linked}
		if a.Created {
			res.Status, res.Name = bulkAdded, titles[id]
			resp.Added++
			toDownload = append(toDownload, database.Mod{ID: a.ModID, WorkshopID: id, Name: res.Name})
		} else {
			mod := known[id]
			res.Status, res.Name = bulkExisting, mod.Name
			resp.Existing++
			if !mod.Downloaded {
				toDownload = append(toDownload, mod)
			}
		}
		if a.Linked {
			resp.Linked++
		}
		resp.Results = append(resp.Results, res)
	}
	if body.Download && len(toDownload) > 0 {
		resp.Enqueued = enqueueDownloads(toDownload)
	}
	writeJSON(w, http.StatusOK, resp)
}
