package client

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	steam "github.com/0xAozora/go-steam"
)

// This file is an addition to the upstream module. Upstream takes any server
// from an old list that says nothing about load, and many of those servers
// refuse the logon or drop the connection.

const (
	connectTimeout = 10 * time.Second // per server, and per request for the list
	connectTries   = 3                // servers to try for one connection
	avoidFor       = 15 * time.Minute // a server that failed
	leastLoaded    = 5                // choose among this many
)

// serversURL deliberately has no cellid: Steam then lists servers near the
// caller. With cellid=0 it lists servers in Asia, whoever asks. It lists
// WebSocket servers only. There is a list of TCP servers too (cmtype=netfilter),
// but in December 2026 none of those tried answered.
var serversURL = "https://api.steampowered.com/ISteamDirectory/GetCMListForConnect/v1/?format=json"

// connectBuiltIn is go-steam's own choice, for when the list cannot be used.
// Tests replace it.
var connectBuiltIn = func(sc *steam.Client) (string, error) {
	addr, err := sc.Connect()
	if err != nil {
		return "", err
	}
	return addr.String(), nil
}

type cmServer struct {
	Endpoint string  `json:"endpoint"`
	Type     string  `json:"type"`
	Realm    string  `json:"realm"`
	Load     float64 `json:"wtd_load"`
}

var failed = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

// markFailed makes the next attempts use other servers.
func markFailed(server string) {
	failed.Lock()
	defer failed.Unlock()
	for s, t := range failed.at {
		if time.Since(t) > avoidFor {
			delete(failed.at, s)
		}
	}
	failed.at[server] = time.Now()
}

// connect returns a client connected to one of the least loaded servers, and
// the server's name. The last try is for networks that only let the usual web
// port through.
func connect(ctx context.Context) (*steam.Client, string, error) {
	list, err := listServers(ctx)
	if err != nil || len(list) == 0 {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		log.Printf("[STEAM] Steam's server list cannot be used (%v), using the built-in choice", err)
		sc := steam.NewClient()
		sc.Proxy = ctxDialer{ctx}
		name, err := connectBuiltIn(sc)
		if err != nil {
			return nil, "", err
		}
		return sc, name, nil
	}

	var lastErr error
	for try := 1; try <= connectTries && ctx.Err() == nil; try++ {
		server := pickServer(list, try == connectTries)
		sc := steam.NewClient()
		dialCtx, cancel := context.WithTimeout(ctx, connectTimeout)
		lastErr = sc.ConnectWebSocket(dialCtx, server)
		cancel()
		if lastErr == nil {
			return sc, server, nil
		}
		markFailed(server)
		log.Printf("[STEAM] server %s: %v", server, lastErr)
	}
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	return nil, "", lastErr
}

// ctxDialer gives go-steam's TCP dialing the end it does not have itself.
type ctxDialer struct{ ctx context.Context }

func (d ctxDialer) Dial(network, addr string) (net.Conn, error) {
	return (&net.Dialer{Timeout: connectTimeout}).DialContext(d.ctx, network, addr)
}

// listServers returns the usable servers of Steam's list.
func listServers(ctx context.Context) ([]cmServer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, serversURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Timeout: connectTimeout}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var body struct {
		Response struct {
			Servers []cmServer `json:"serverlist"`
		} `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	var usable []cmServer
	for _, s := range body.Response.Servers {
		if s.Realm == "steamglobal" && s.Type == "websockets" {
			usable = append(usable, s)
		}
	}
	return usable, nil
}

// pickServer chooses among the least loaded servers of a list that is not
// empty. Servers that failed lately are only taken when there are no others.
// With webPort it keeps to servers on port 443, if there are any.
func pickServer(list []cmServer, webPort bool) string {
	if webPort {
		var web []cmServer
		for _, s := range list {
			if strings.HasSuffix(s.Endpoint, ":443") {
				web = append(web, s)
			}
		}
		if len(web) > 0 {
			list = web
		}
	}
	failed.Lock()
	defer failed.Unlock()
	var fresh []cmServer
	for _, s := range list {
		if at, bad := failed.at[s.Endpoint]; !bad || time.Since(at) > avoidFor {
			fresh = append(fresh, s)
		}
	}
	if len(fresh) == 0 {
		fresh = append(fresh, list...)
	}
	sort.SliceStable(fresh, func(i, j int) bool { return fresh[i].Load < fresh[j].Load })
	return fresh[rand.Intn(min(leastLoaded, len(fresh)))].Endpoint
}
