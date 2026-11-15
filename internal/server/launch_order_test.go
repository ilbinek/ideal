package server

import (
	"os"
	"path/filepath"
	"testing"

	"arma3modmanager/internal/database"
)

// The order of a server's mod list is the order the mods are loaded in: the web
// UI lets the admin arrange the list, and that only means something if the
// launch line follows it.
func TestLaunchLineFollowsTheSavedModOrder(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("IDEAL_DATA_DIR", filepath.Join(base, "ideal"))
	if err := os.MkdirAll(filepath.Join(base, "ideal"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := database.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	branches, err := database.GetBranches()
	if err != nil || len(branches) == 0 {
		t.Fatalf("branches: %v", err)
	}
	id64, err := database.CreateServer("Main", "main", branches[0].ID, nil, 42302, 42303, "Server", "")
	if err != nil {
		t.Fatal(err)
	}
	serverID := int(id64)

	custom := func(name string, serverMod bool) database.ServerMod {
		dir := filepath.Join(base, "localmods", name)
		if err := os.MkdirAll(filepath.Join(dir, "addons"), 0755); err != nil {
			t.Fatal(err)
		}
		return database.ServerMod{CustomPath: dir, Label: name, IsServerMod: serverMod, Enabled: true, Source: "custom"}
	}
	zulu, alpha, mike := custom("@zulu", false), custom("@alpha", false), custom("@mike", false)
	srvOnly := custom("@srv", true)
	off := custom("@off", false)
	off.Enabled = false

	launchOrder := func(list ...database.ServerMod) (string, string) {
		t.Helper()
		if err := database.ReplaceServerMods(serverID, list); err != nil {
			t.Fatal(err)
		}
		return buildModParams(InstanceDir("main"), serverID, "main")
	}

	// Deliberately not alphabetical, with a server-only and a disabled mod in between.
	mods, serverMods := launchOrder(zulu, srvOnly, alpha, off, mike)
	if mods != "mods/@zulu;mods/@alpha;mods/@mike" {
		t.Fatalf("-mod order: got %q", mods)
	}
	if serverMods != "servermods/@srv" {
		t.Fatalf("-serverMod: got %q", serverMods)
	}

	mods, _ = launchOrder(mike, alpha, zulu)
	if mods != "mods/@mike;mods/@alpha;mods/@zulu" {
		t.Fatalf("after reordering: got %q", mods)
	}
}
