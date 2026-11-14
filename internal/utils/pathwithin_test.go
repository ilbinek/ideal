package utils

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestPathWithin(t *testing.T) {
	root := filepath.Join(t.TempDir(), "servers", "alpha")
	tests := []struct {
		path         string
		within       bool
		strictWithin bool
	}{
		{root, true, false},
		{filepath.Join(root, "profiles"), true, true},
		{filepath.Join(root, "profiles", "home", "Server"), true, true},
		{filepath.Join(root, "..name"), true, true},
		{filepath.Join(root, "profiles", "..", "..", "alpha", "logs"), true, true},
		{filepath.Join(root, ".."), false, false},
		{filepath.Join(root, "..", "bravo"), false, false},
		{root + "-2", false, false},
		{filepath.Join(root, "profiles", "..", "..", "bravo", "server.cfg"), false, false},
		{filepath.Dir(filepath.Dir(root)), false, false},
	}
	for _, tt := range tests {
		if got := PathWithin(root, tt.path); got != tt.within {
			t.Errorf("PathWithin(%q) = %v, want %v", tt.path, got, tt.within)
		}
		if got := PathStrictlyWithin(root, tt.path); got != tt.strictWithin {
			t.Errorf("PathStrictlyWithin(%q) = %v, want %v", tt.path, got, tt.strictWithin)
		}
	}
}

func TestPathWithinWindowsCaseAndVolumes(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows path rules")
	}
	if !PathWithin(`C:\Ideal\Servers\alpha`, `c:\ideal\servers\ALPHA\logs`) {
		t.Error("case differences must not put a path outside its root")
	}
	if PathWithin(`C:\ideal\servers\alpha`, `D:\ideal\servers\alpha\logs`) {
		t.Error("another volume is outside")
	}
	if PathWithin(`C:\ideal\servers\alpha`, `\\?\C:\ideal\servers\alpha\logs`) {
		t.Error("a device path must not be reported as inside")
	}
}
