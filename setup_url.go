package main

import (
	"net"
	"strings"
)

// maxLANSetupURLs bounds how many of the machine's own addresses are printed:
// a host with many interfaces would bury the message under them.
const maxLANSetupURLs = 3

// setupURLs returns the addresses of the setup page to print while no admin
// password has been set, most useful first: the site's configured addresses,
// then where this process listens.
//
// addr is the listen address as http.ListenAndServe takes it. When it names
// no host, Ideal listens on every interface, so the page is at localhost and
// at each of the machine's own addresses (lanIPs); a server without a screen
// is set up from another machine, which needs one of the latter.
func setupURLs(addr string, siteURLs []string, lanIPs []string) []string {
	var out []string
	seen := make(map[string]bool)
	add := func(url string) {
		if !seen[url] {
			seen[url] = true
			out = append(out, url)
		}
	}
	for _, site := range siteURLs {
		if site = strings.TrimRight(strings.TrimSpace(site), "/"); site != "" {
			add(site + "/setup")
		}
	}

	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return out
	}
	at := func(host string) string {
		if port == "80" || port == "http" {
			if strings.Contains(host, ":") {
				host = "[" + host + "]"
			}
			return "http://" + host + "/setup"
		}
		return "http://" + net.JoinHostPort(host, port) + "/setup"
	}
	if ip := net.ParseIP(host); host != "" && (ip == nil || !ip.IsUnspecified()) {
		add(at(host))
		return out
	}
	add(at("localhost"))
	for i, ip := range lanIPs {
		if i == maxLANSetupURLs {
			break
		}
		add(at(ip))
	}
	return out
}

// lanIPv4s lists the machine's own IPv4 addresses that another machine could
// reach it under: no loopback and no link-local ones.
func lanIPv4s() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipNet.IP.To4()
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
			continue
		}
		out = append(out, ip.String())
	}
	return out
}

// setupNotice is what Ideal prints at start while no admin password is set.
func setupNotice(urls []string) string {
	var b strings.Builder
	if len(urls) == 0 {
		b.WriteString("[IDEAL] No admin password has been set. Open the web UI to set one.\n")
	} else {
		b.WriteString("[IDEAL] No admin password has been set. Open the setup page to set one:\n")
		for _, u := range urls {
			b.WriteString("    " + u + "\n")
		}
	}
	b.WriteString("  Until then, whoever opens it first sets the password and becomes the admin,\n" +
		"  so do this before the port can be reached by anyone else.")
	return b.String()
}
