package server

import "testing"

func TestAddonIsTheLastServerMod(t *testing.T) {
	for _, tt := range []struct{ mods, addon, want string }{
		{"", "", ""},
		{"servermods/@a", "", "servermods/@a"},
		{"", "ideal_agent", "ideal_agent"},
		{"servermods/@a;servermods/@b", "ideal_agent", "servermods/@a;servermods/@b;ideal_agent"},
	} {
		if got := withAddon(tt.mods, tt.addon); got != tt.want {
			t.Errorf("withAddon(%q, %q) = %q, want %q", tt.mods, tt.addon, got, tt.want)
		}
	}
}
