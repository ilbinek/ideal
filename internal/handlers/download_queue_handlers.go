package handlers

import (
	"net/http"
	"strconv"

	"arma3modmanager/internal/queue"
)

// queueAction runs one of the queue's per-mod actions for the mod in the path.
// The answer says whether there was anything to act on: a mod that finished in
// the meantime is no reason for an error.
func queueAction(w http.ResponseWriter, r *http.Request, act func(modID int) bool) {
	modID, err := strconv.Atoi(r.PathValue("modId"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid mod id")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": act(modID)})
}

// CancelDownloadHandler takes a mod out of the queue; a running download is stopped.
func CancelDownloadHandler(w http.ResponseWriter, r *http.Request) {
	queueAction(w, r, queue.Default.Cancel)
}

// RetryDownloadHandler queues a failed mod again, or ends the wait of one that
// is due another try.
func RetryDownloadHandler(w http.ResponseWriter, r *http.Request) {
	queueAction(w, r, queue.Default.Retry)
}

// DismissDownloadHandler removes a failed or finished mod from the queue's list.
func DismissDownloadHandler(w http.ResponseWriter, r *http.Request) {
	queueAction(w, r, queue.Default.Dismiss)
}

// CancelAllDownloadsHandler empties the queue of everything that has not ended.
func CancelAllDownloadsHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]int{"cancelled": queue.Default.CancelAll()})
}

// RetryFailedDownloadsHandler queues every failed mod again.
func RetryFailedDownloadsHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]int{"retried": queue.Default.RetryFailed()})
}

// DismissFailedDownloadsHandler removes every failed mod from the queue's list.
func DismissFailedDownloadsHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]int{"dismissed": queue.Default.DismissFailed()})
}
