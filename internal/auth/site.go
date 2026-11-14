package auth

import (
	"fmt"
	"log"
	"net"
	"net/url"
	"strings"

	"arma3modmanager/internal/database"
)

// NormalizeSiteURL turns an address into the origin form site addresses are
// stored and compared in: scheme://host[:port], lower case, default port
// dropped. It refuses anything that is more than an origin.
func NormalizeSiteURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("the address is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%q is not a valid address", raw)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("%q must start with http:// or https://", raw)
	}
	if u.User != nil {
		return "", fmt.Errorf("%q must not contain a user name or password", raw)
	}
	if u.Opaque != "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("%q must be only the site address, with nothing after the host name", raw)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || strings.ContainsAny(host, " \t/\\@?#") {
		return "", fmt.Errorf("%q has no usable host name", raw)
	}
	port := u.Port()
	if port != "" {
		for _, c := range port {
			if c < '0' || c > '9' {
				return "", fmt.Errorf("%q has an invalid port", raw)
			}
		}
	}
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		return scheme + "://" + net.JoinHostPort(host, port), nil
	}
	if strings.Contains(host, ":") { // IPv6 literal
		return scheme + "://[" + host + "]", nil
	}
	return scheme + "://" + host, nil
}

// NormalizeSiteURLs normalises a list, drops duplicates and enforces the cap.
func NormalizeSiteURLs(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, r := range raw {
		if strings.TrimSpace(r) == "" {
			continue
		}
		n, err := NormalizeSiteURL(r)
		if err != nil {
			return nil, err
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	if len(out) > database.MaxSiteURLs {
		return nil, fmt.Errorf("at most %d site addresses can be set", database.MaxSiteURLs)
	}
	return out, nil
}

// SteamLoginEnabled reports whether Steam sign-in can work: it needs at least
// one site address to compare Steam's answer with.
func SteamLoginEnabled() bool {
	urls, err := database.GetSiteURLs()
	return err == nil && len(urls) > 0
}

// WarnIfSteamLoginUnconfigured tells the operator at start-up that Steam users
// exist but cannot sign in yet, which is the state right after an upgrade.
func WarnIfSteamLoginUnconfigured() {
	if SteamLoginEnabled() {
		return
	}
	users, err := database.ListUsers()
	if err != nil || len(users) == 0 {
		return
	}
	log.Printf("[auth] WARNING: %d Steam user(s) exist but no site address is set, so Steam sign-in is off. "+
		"Sign in with the admin password and set the site address in Settings.", len(users))
}
