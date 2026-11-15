package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"arma3modmanager/internal/agentproto"
	"arma3modmanager/internal/database"
	"arma3modmanager/internal/problems"
	"arma3modmanager/internal/server"
)

// Start brings the add-on's side of Ideal up: the listener the add-on reports
// to, the watch over servers that have gone quiet, and the hooks through
// which servers get their add-on at launch and their status shows it. Call it
// once, after the servers still running from before have been taken up again.
func (h *Hub) Start() error {
	server.Default.SetAddon(h)
	server.Default.AddStatusDecorator(h.decorate)
	server.Default.SetPlayerCounter(h.PlayerCount)
	h.closeStaleStays()
	go h.watch()

	ln, err := h.listen()
	if err != nil {
		return err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	h.mu.Lock()
	h.url = "http://127.0.0.1:" + strconv.Itoa(port)
	h.mu.Unlock()

	srv := &http.Server{
		Handler:           h.Handler(port),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// Longer than a held poll, which is an answer that takes its time.
		WriteTimeout: (pollSeconds + 30) * time.Second,
		IdleTimeout:  2 * time.Minute,
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[AGENT] the add-on's listener stopped: %v", err)
		}
	}()
	log.Printf("[AGENT] listening for server add-ons on 127.0.0.1:%d", port)
	return nil
}

// listen binds the loopback port the add-ons were told. The port is picked
// once and kept, because a server that outlives a restart of Ideal goes on
// reporting to the address it was started with. Only when that port is taken
// by something else is a new one picked; servers started before then cannot
// report until they are restarted.
func (h *Hub) listen() (net.Listener, error) {
	settings, err := database.GetAgentSettings()
	if err != nil {
		return nil, err
	}
	if settings.ListenPort > 0 {
		ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(settings.ListenPort))
		if err == nil {
			return ln, nil
		}
		log.Printf("[AGENT] port %d, which the add-ons were told, is in use (%v); picking another. Servers started earlier will not report until they are restarted.", settings.ListenPort, err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	if err := database.SetAgentListenPort(ln.Addr().(*net.TCPAddr).Port); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// Handler serves the add-on's requests. port is the port it is reached on,
// for the check of the Host header.
func (h *Hub) Handler(port int) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+agentproto.PathHello, h.guarded(port, h.serveHello))
	mux.HandleFunc("POST "+agentproto.PathUp, h.guarded(port, h.serveUp))
	mux.HandleFunc("POST "+agentproto.PathDown, h.guarded(port, h.serveDown))
	return mux
}

func refuse(w http.ResponseWriter, status int, msg, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(agentproto.ErrorReply{Error: msg, Code: code})
}

// guarded lets a request through when it is addressed to this listener by its
// loopback name and carries the token of a launched server.
//
// The Host check is against a web page in a browser on the same machine: a
// page can make the browser send requests to 127.0.0.1, and by pointing a
// name of its own at that address even read the answers, but the browser then
// sends that name as Host. The token is what really decides; this keeps such
// requests from getting as far as being compared with one.
func (h *Hub) guarded(port int, next func(http.ResponseWriter, *http.Request, int)) http.HandlerFunc {
	hosts := map[string]bool{
		"127.0.0.1:" + strconv.Itoa(port): true,
		"localhost:" + strconv.Itoa(port): true,
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if !hosts[strings.ToLower(r.Host)] || r.Header.Get("Origin") != "" {
			refuse(w, http.StatusForbidden, "not for this listener", "")
			return
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		serverID, known := h.serverForToken(token)
		if !ok || !known {
			refuse(w, http.StatusUnauthorized, "unknown token", "")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, agentproto.MaxBody)
		next(w, r, serverID)
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		refuse(w, http.StatusBadRequest, "malformed request", "")
		return false
	}
	return true
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (h *Hub) serveHello(w http.ResponseWriter, r *http.Request, serverID int) {
	var in agentproto.Hello
	if !decode(w, r, &in) {
		return
	}
	if in.Proto != agentproto.Version {
		refuse(w, http.StatusBadRequest, fmt.Sprintf("this Ideal speaks protocol %d, the add-on %d", agentproto.Version, in.Proto), "")
		return
	}
	// The token already says which server this is. An add-on that claims to
	// be another one was started with someone else's environment.
	if in.Server != serverID {
		refuse(w, http.StatusForbidden, "the token belongs to another server", "")
		return
	}
	reply(w, h.hello(serverID, in))
}

func (h *Hub) serveUp(w http.ResponseWriter, r *http.Request, serverID int) {
	var batch agentproto.UpBatch
	if !decode(w, r, &batch) {
		return
	}
	if err := h.up(serverID, batch); err != nil {
		refuse(w, http.StatusConflict, err.Error(), agentproto.ErrUnknownSession)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// serveDown answers with the commands that wait. With none, it holds the
// request open until there is one, the session ends, or the poll time is up.
func (h *Hub) serveDown(w http.ResponseWriter, r *http.Request, serverID int) {
	var poll agentproto.DownPoll
	if !decode(w, r, &poll) {
		return
	}
	deadline := time.NewTimer(pollSeconds * time.Second)
	defer deadline.Stop()
	for {
		cmds, wait, err := h.down(serverID, poll)
		if err != nil {
			refuse(w, http.StatusConflict, err.Error(), agentproto.ErrUnknownSession)
			return
		}
		if len(cmds) > 0 {
			reply(w, agentproto.DownReply{Commands: cmds})
			return
		}
		select {
		case <-wait:
		case <-deadline.C:
			reply(w, agentproto.DownReply{Commands: []agentproto.Command{}})
			return
		case <-r.Context().Done():
			return
		}
	}
}

// watch looks, every couple of seconds, for servers that have stopped, that
// never reported in, or whose game loop has gone quiet.
func (h *Hub) watch() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		h.check()
	}
}

// check is one pass of the watch.
func (h *Hub) check() {
	now := h.now()
	frozenAfter := h.frozenAfter()
	enabled := h.enabled()
	servers, err := database.GetServers()
	if err != nil {
		return
	}
	var after []func()

	if now.Sub(h.lastPrune) >= pruneEvery {
		h.lastPrune = now
		after = append(after, h.prunePlayerLog)
	}

	h.mu.Lock()
	for i := range servers {
		srv := &servers[i]
		running, startedAt := h.running(srv.ID)
		st := h.servers[srv.ID]

		// A server that has just stopped has nobody on it any more, whether
		// or not its add-on ever reported in.
		if was := h.wasRunning[srv.ID]; was && !running {
			id := srv.ID
			after = append(after, func() { everyoneLeft(id, database.LeftServerDown, now) })
		}
		h.wasRunning[srv.ID] = running

		if !running {
			// Stopped, or not started yet: a launch creates the state a
			// moment before the process exists.
			if st != nil && (st.launchedAt.IsZero() || now.Sub(st.launchedAt) > launchGrace) {
				st.endSessionLocked("the server stopped")
				delete(h.servers, srv.ID)
				id := srv.ID
				after = append(after, func() {
					h.resolve(problems.KindServerFrozen, id)
					h.resolve(problems.KindAgentMissing, id)
				})
			}
			continue
		}

		if st == nil || st.session == "" {
			usable, _ := h.usable(srv, enabled)
			since := startedAt
			if st != nil && !st.launchedAt.IsZero() {
				since = st.launchedAt
			}
			if usable && !since.IsZero() && now.Sub(since) > missingAfter {
				st = h.stateLocked(srv.ID)
				if !st.missingRaised {
					st.missingRaised = true
					hint := ""
					if strings.Contains(strings.ToLower(srv.ExtraLaunchParams), "-servermod=") {
						hint = " This server's extra launch parameters contain a -serverMod of their own, which may be taking the place of the list Ideal builds; server mods belong on the Mods tab."
					}
					report := problems.Report{
						Kind:        problems.KindAgentMissing,
						Severity:    problems.SeverityWarning,
						SubjectType: problems.SubjectServer,
						SubjectID:   srv.ID,
						SubjectName: srv.Name,
						Title:       "The server add-on has not reported in",
						Detail: fmt.Sprintf("%s has been running for %s, but its add-on has not connected to Ideal. Without it Ideal cannot see players or tell a frozen server from a quiet one. The server's RPT says whether the add-on loaded: look for lines starting with [IDEAL]. If this server cannot use the add-on, switch it off on the server's page.",
							srv.Name, now.Sub(since).Round(time.Minute)) + hint,
					}
					after = append(after, func() { h.raise(report) })
				}
			}
			continue
		}

		if st.playing && !st.frozen && !st.lastTick.IsZero() && now.Sub(st.lastTick) > frozenAfter {
			st.frozen = true
			quiet := now.Sub(st.lastTick).Round(time.Second)
			report := problems.Report{
				Kind:        problems.KindServerFrozen,
				SubjectType: problems.SubjectServer,
				SubjectID:   srv.ID,
				SubjectName: srv.Name,
				Title:       "Server looks frozen",
				Detail: fmt.Sprintf("%s is running the mission %q, but its game loop has given no sign of life for %s. The process is still there. Ideal does not restart it by itself.",
					srv.Name, st.mission, quiet),
			}
			id := srv.ID
			after = append(after, func() {
				h.raise(report)
				h.addEvent(id, EventFrozen, fmt.Sprintf("no sign of life from the game loop for %s", quiet))
			})
		}
	}
	h.mu.Unlock()

	for _, fn := range after {
		fn()
	}
	h.publish()
}
