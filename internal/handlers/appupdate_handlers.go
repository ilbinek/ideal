package handlers

import (
	"encoding/json"
	"net/http"

	"arma3modmanager/internal/appupdate"
	"arma3modmanager/internal/database"
)

// GetAppUpdateHandler reports the running Ideal version and the latest release
// the checker knows about.
func GetAppUpdateHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, appupdate.Default.Status())
}

// PutAppUpdateSettingsHandler switches the release check on or off. It is its
// own endpoint, apart from the main settings form, so that saving that form can
// never change it.
func PutAppUpdateSettingsHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CheckEnabled *bool `json:"checkEnabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.CheckEnabled == nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	was := appupdate.CheckEnabled()
	if err := database.SaveAppUpdateCheckEnabled(*body.CheckEnabled); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save update settings")
		return
	}
	if was != *body.CheckEnabled {
		appupdate.Default.Reload()
	}
	writeJSON(w, http.StatusOK, appupdate.Default.Status())
}

// CheckAppUpdateHandler asks GitHub now instead of waiting for the next
// scheduled check, and returns the result.
func CheckAppUpdateHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, appupdate.Default.CheckNow(r.Context()))
}
