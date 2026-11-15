package handlers

import (
	"log"
	"net/http"
	"strconv"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/server"
)

// GenerateAdminPasswordHandler replaces a server's passwordAdmin with a new
// random one and returns it, once. It is the fix for a config that still has
// the password every older install shared. The server uses the new password
// from its next start; the config editor shows it at any time.
func GenerateAdminPasswordHandler(w http.ResponseWriter, r *http.Request) {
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
	password, err := server.ReplaceAdminPassword(srv.Slug)
	if err != nil {
		log.Printf("[SERVER] replacing the admin password of server %d: %v", id, err)
		writeError(w, http.StatusInternalServerError, "the server's config could not be changed")
		return
	}
	recordRequest(id, database.EventAdminPasswordChanged, r, "a new random admin password was written to server.cfg")
	server.CheckAdminPassword(srv)
	running, _ := server.Default.Running(id)
	writeJSON(w, http.StatusOK, map[string]any{"password": password, "restartNeeded": running})
}
