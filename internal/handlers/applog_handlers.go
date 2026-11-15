package handlers

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"arma3modmanager/internal/applog"
	"arma3modmanager/internal/config"
	"arma3modmanager/internal/database"
)

const (
	appLogDefaultLines = 1000
	appLogMaxLines     = 5000
)

// RefreshLogSecrets tells the log which settings values it must never show.
// Call it at startup and whenever those settings change.
func RefreshLogSecrets() {
	var secrets []string
	if config.AppConfig != nil {
		secrets = append(secrets, config.AppConfig.Password)
	}
	if cfg, err := database.GetConfig(); err == nil && cfg != nil {
		secrets = append(secrets, cfg.Password, cfg.ApiKey, cfg.DiscordWebhookURL)
	}
	applog.SetSecrets(secrets...)
}

// GetAppLogHandler returns recent lines of Ideal's own log. ?after= is the
// number of the last line the caller has, so a page can poll for what is new.
func GetAppLogHandler(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	after, _ := strconv.ParseInt(q.Get("after"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = appLogDefaultLines
	}
	if limit > appLogMaxLines {
		limit = appLogMaxLines
	}
	lines, latest := applog.Default.Lines(after, limit)
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines, "latest": latest})
}

// DownloadAppLogHandler sends Ideal's log files as one text file, oldest first.
// When no file could be written it sends what is held in memory.
func DownloadAppLogHandler(w http.ResponseWriter, r *http.Request) {
	name := fmt.Sprintf("ideal-%s.log", time.Now().Format("2006-01-02_150405"))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("X-Content-Type-Options", "nosniff")

	files := applog.Default.Files()
	if len(files) == 0 {
		lines, _ := applog.Default.Lines(0, 0)
		for _, line := range lines {
			fmt.Fprintln(w, line.Text)
		}
		return
	}
	for _, path := range files {
		f, err := os.Open(path)
		if err != nil {
			continue // rotated away between listing and opening
		}
		_, err = io.Copy(w, f)
		f.Close()
		if err != nil {
			return // the download was abandoned
		}
	}
}
