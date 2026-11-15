package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"arma3modmanager/internal/auth"
	"arma3modmanager/internal/problems"
	"arma3modmanager/internal/queue"
	"arma3modmanager/internal/server"
)

// streamKeepAlive is how often an idle stream sends a comment line, so proxies
// that close quiet connections leave it open.
const streamKeepAlive = 25 * time.Second

// EventsStreamHandler is the one live stream a signed-in page keeps open. It
// carries what used to be separate streams as named events, each only to users
// who may see it:
//
//	servers    status and metrics of the servers the user can access
//	downloads  the mod download queue (mods role)
//	problems   the problems inbox as this user sees it
//
// One stream instead of three matters because browsers allow only about six
// connections per site over HTTP/1.1, shared by all open tabs.
func EventsStreamHandler(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	// Tell nginx-style proxies not to buffer the stream.
	w.Header().Set("X-Accel-Buffering", "no")

	p := auth.FromContext(r.Context())

	send := func(event string, v any) {
		data, err := json.Marshal(v)
		if err != nil {
			return
		}
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
		flusher.Flush()
	}
	sendProblems := func() {
		if view, err := problemsFor(p, false); err == nil {
			send("problems", view)
		}
	}

	// A nil channel is never ready, so a stream the user may not see just stays
	// out of the select below.
	var serversCh chan server.AllStatusSnapshot
	if p.CanAccessServers() {
		serversCh = server.Default.Subscribe()
		defer server.Default.Unsubscribe(serversCh)
	}
	var downloadsCh chan queue.Snapshot
	if p.CanManageMods {
		downloadsCh = queue.Default.Subscribe()
		defer queue.Default.Unsubscribe(downloadsCh)
	}
	problemsCh := problems.Subscribe()
	defer problems.Unsubscribe(problemsCh)

	sendProblems()

	keepAlive := time.NewTicker(streamKeepAlive)
	defer keepAlive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case snap, ok := <-serversCh:
			if !ok {
				return
			}
			send("servers", filterStatusSnapshot(snap, p))
		case snap, ok := <-downloadsCh:
			if !ok {
				return
			}
			send("downloads", snap)
		case _, ok := <-problemsCh:
			if !ok {
				return
			}
			sendProblems()
		case <-keepAlive.C:
			fmt.Fprint(w, ": keep-alive\n\n")
			flusher.Flush()
		}
	}
}
