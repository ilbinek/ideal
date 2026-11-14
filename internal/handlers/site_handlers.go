package handlers

import (
	"encoding/json"
	"net/http"

	"arma3modmanager/internal/auth"
	"arma3modmanager/internal/database"
)

// siteSettings is the body of GET and PUT /api/settings/site.
type siteSettings struct {
	// SiteURLs are the addresses this installation is reached under. Steam
	// sign-in is only offered and accepted for these.
	SiteURLs []string `json:"siteUrls"`
}

// GetSiteSettingsHandler returns the configured site addresses.
func GetSiteSettingsHandler(w http.ResponseWriter, r *http.Request) {
	urls, err := database.GetSiteURLs()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load site settings")
		return
	}
	writeJSON(w, http.StatusOK, siteSettings{SiteURLs: urls})
}

// PutSiteSettingsHandler saves the site addresses. It is its own endpoint, apart
// from the main settings form, so that saving that form can never clear them.
func PutSiteSettingsHandler(w http.ResponseWriter, r *http.Request) {
	var body siteSettings
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	urls, err := auth.NormalizeSiteURLs(body.SiteURLs)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := database.SaveSiteURLs(urls); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save site settings")
		return
	}
	writeJSON(w, http.StatusOK, siteSettings{SiteURLs: urls})
}
