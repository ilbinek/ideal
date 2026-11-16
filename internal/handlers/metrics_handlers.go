package handlers

import (
	"net/http"
	"strconv"
	"time"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/metricsdb"
)

// metricsStore is the history file; tests replace it.
var metricsStore = func() *metricsdb.Store { return metricsdb.Default }

// maxMetricsSpan bounds the stretch of time one request may ask for. The
// history is kept for at most a year.
const maxMetricsSpan = 366 * 24 * time.Hour

// chartEvents are the History entries a chart marks: when the server came up
// and went down, by whose doing or by itself.
var chartEvents = []string{
	database.EventStarted,
	database.EventBootStart,
	database.EventRestarted,
	database.EventPlannedRestart,
	database.EventStopped,
	database.EventExited,
	database.EventStartFailed,
	"frozen",
}

// chartEvent is one mark on the time axis.
type chartEvent struct {
	T      int64  `json:"t"`
	Kind   string `json:"kind"`
	Detail string `json:"detail,omitempty"`
}

// GetServerMetricsHandler returns a server's history of CPU, memory, frame
// rate and players between ?from= and ?to= (unix seconds; the last hour when
// left out), and the starts, stops and crashes that fall into that time.
func GetServerMetricsHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	store := metricsStore()
	if store == nil {
		writeError(w, http.StatusServiceUnavailable, "The history could not be opened when Ideal started; its log says why.")
		return
	}
	now := time.Now()
	q := r.URL.Query()
	to, err := strconv.ParseInt(q.Get("to"), 10, 64)
	if err != nil || to <= 0 || to > now.Unix() {
		to = now.Unix()
	}
	from, err := strconv.ParseInt(q.Get("from"), 10, 64)
	if err != nil || from <= 0 {
		from = to - 3600
	}
	if from >= to {
		writeError(w, http.StatusBadRequest, "from must be before to")
		return
	}
	if to-from > int64(maxMetricsSpan/time.Second) {
		from = to - int64(maxMetricsSpan/time.Second)
	}

	resolution, points, err := store.Query(id, from, to, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to read the history")
		return
	}
	events := []chartEvent{}
	if list, err := database.ListServerEventsBetween(id, from, to, chartEvents, 500); err == nil {
		for _, e := range list {
			events = append(events, chartEvent{T: e.At.Unix(), Kind: e.Kind, Detail: e.Detail})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"from":       from,
		"to":         to,
		"resolution": resolution,
		"points":     points,
		"events":     events,
	})
}
