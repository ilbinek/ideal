package handlers

import (
	"log"
	"net/http"
	"net/url"
	"strings"

	"arma3modmanager/internal/database"
)

// sameOriginOnly refuses requests that change something when a browser says
// they were made by another site.
//
// The session cookie is SameSite=Lax, which already keeps it off most requests
// from other sites, but not off those from a site that shares the host: another
// port on the same machine, or a sibling sub-domain. A page there could
// otherwise act with a signed-in admin's session. This check does not rely on
// the cookie at all, so it also covers the routes that need no session, such as
// sign-in and first-time setup.
func sameOriginOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if changesState(r.Method) && !fromThisSite(r) {
			log.Printf("[auth] refused %s %s made by another site (origin %q)", r.Method, r.URL.Path, r.Header.Get("Origin"))
			writeError(w, http.StatusForbidden, "This request was made by another site and was refused.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func changesState(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

// fromThisSite reports whether a request may be taken as made by Ideal's own
// pages or by a program that is not a browser.
func fromThisSite(r *http.Request) bool {
	// Browsers state the relation themselves on HTTPS and on localhost, and a
	// page cannot forge the header. When it is there, it decides.
	switch strings.ToLower(r.Header.Get("Sec-Fetch-Site")) {
	case "same-origin", "none":
		return true
	case "cross-site", "same-site":
		return false
	}

	// Otherwise (plain HTTP on a LAN address, older browsers) go by Origin,
	// which browsers send with every request that changes something. A request
	// without it does not come from a page: curl, a script, a monitoring tool.
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	from, err := url.Parse(origin)
	if err != nil || from.Host == "" {
		return false // "null": a sandboxed frame or a local file
	}
	if sameHost(from.Host, r.Host) || sameHost(from.Host, r.Header.Get("X-Forwarded-Host")) {
		return true
	}

	// The origin is not the host this request was addressed to. That is another
	// site, or Ideal's own page behind a reverse proxy that rewrites Host and
	// does not pass the original on. The addresses the admin declared in
	// Settings tell the two apart; with none declared there is no telling, and
	// refusing would lock an admin behind such a proxy out of their own site.
	sites, err := database.GetSiteURLs()
	if err != nil || len(sites) == 0 {
		return true
	}
	for _, site := range sites {
		if declared, err := url.Parse(site); err == nil &&
			strings.EqualFold(declared.Scheme, from.Scheme) && sameHost(declared.Host, from.Host) {
			return true
		}
	}
	return false
}

func sameHost(a, b string) bool {
	return a != "" && strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}
