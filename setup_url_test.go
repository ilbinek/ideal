package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestSetupURLs(t *testing.T) {
	lan := []string{"192.168.1.20", "10.0.0.5", "172.16.0.9", "172.16.0.10"}
	for _, c := range []struct {
		what, addr string
		sites, lan []string
		want       []string
	}{
		{"every interface", ":8080", nil, lan[:2],
			[]string{"http://localhost:8080/setup", "http://192.168.1.20:8080/setup", "http://10.0.0.5:8080/setup"}},
		{"every interface, spelled out", "0.0.0.0:8080", nil, lan[:1],
			[]string{"http://localhost:8080/setup", "http://192.168.1.20:8080/setup"}},
		{"every interface, IPv6", "[::]:8080", nil, nil, []string{"http://localhost:8080/setup"}},
		{"only a few of many addresses", ":8080", nil, lan,
			[]string{"http://localhost:8080/setup", "http://192.168.1.20:8080/setup", "http://10.0.0.5:8080/setup", "http://172.16.0.9:8080/setup"}},
		// Bound to one address, the page is nowhere else.
		{"loopback only", "127.0.0.1:18080", nil, lan, []string{"http://127.0.0.1:18080/setup"}},
		{"one IPv6 address", "[::1]:8080", nil, lan, []string{"http://[::1]:8080/setup"}},
		{"a host name", "ideal.lan:8080", nil, lan, []string{"http://ideal.lan:8080/setup"}},
		{"the web's own port", ":80", nil, lan[:1], []string{"http://localhost/setup", "http://192.168.1.20/setup"}},
		// A password reset on a site that has its addresses set.
		{"site addresses first", ":8080", []string{"https://ideal.example.com/", " "}, nil,
			[]string{"https://ideal.example.com/setup", "http://localhost:8080/setup"}},
		{"an address that is none", "nonsense", []string{"https://ideal.example.com"}, lan,
			[]string{"https://ideal.example.com/setup"}},
	} {
		if got := setupURLs(c.addr, c.sites, c.lan); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %v\nwant %v", c.what, got, c.want)
		}
	}
}

func TestSetupNotice(t *testing.T) {
	got := setupNotice([]string{"http://localhost:8080/setup", "http://192.168.1.20:8080/setup"})
	for _, want := range []string{"Open the setup page", "\n    http://localhost:8080/setup\n", "\n    http://192.168.1.20:8080/setup\n", "whoever opens it first"} {
		if !strings.Contains(got, want) {
			t.Errorf("the notice should hold %q:\n%s", want, got)
		}
	}
	// Without an address to name, it still says what to do.
	if got := setupNotice(nil); !strings.Contains(got, "Open the web UI") || !strings.Contains(got, "whoever opens it first") {
		t.Errorf("notice without addresses:\n%s", got)
	}
}
