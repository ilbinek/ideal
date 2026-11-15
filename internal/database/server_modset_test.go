package database

import (
	"strings"
	"testing"
)

func testServer(t *testing.T, modsetID *int) int {
	t.Helper()
	branches, err := GetBranches()
	if err != nil || len(branches) == 0 {
		t.Fatalf("branches: %v", err)
	}
	id, err := CreateServer("Main", "main", branches[0].ID, modsetID, 42302, 42303, "Server", "")
	if err != nil {
		t.Fatal(err)
	}
	return int(id)
}

func sourcesOf(t *testing.T, serverID int) string {
	t.Helper()
	mods, err := GetServerMods(serverID)
	if err != nil {
		t.Fatal(err)
	}
	parts := make([]string, len(mods))
	for i, m := range mods {
		parts[i] = m.Label + "=" + m.Source
	}
	return strings.Join(parts, " ")
}

// Lists written before sources existed carry none; the first start with this
// version tags them by what the server's modset holds.
func TestServerModSourcesAreTaggedOnce(t *testing.T) {
	openTestDB(t)
	setID, _ := CreateModsetWithMods("Friday", []ModRef{{WorkshopID: "11", Name: "in"}, {WorkshopID: "22", Name: "in too"}})
	if err := CreateMod("33", "by hand"); err != nil {
		t.Fatal(err)
	}
	known, _ := GetModsByWorkshopIDs([]string{"11", "22", "33"})
	serverID := testServer(t, &setID)
	other := testServer2(t)

	id11, id22, id33 := known["11"].ID, known["22"].ID, known["33"].ID
	list := []ServerMod{
		{ModID: &id11, Label: "in", Enabled: true},
		{ModID: &id33, Label: "by hand", Enabled: true},
		{CustomPath: "/srv/mods/@x", Label: "path", Enabled: true},
		{ModID: &id22, Label: "in too", Enabled: true},
	}
	for _, id := range []int{serverID, other} {
		if err := ReplaceServerMods(id, list); err != nil {
			t.Fatal(err)
		}
	}
	// As an older version left them.
	if _, err := db.Exec(`UPDATE server_mods SET source = '' WHERE mod_id IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE server_mods SET source = 'local_root' WHERE mod_id = ? AND server_id = ?`, id22, serverID); err != nil {
		t.Fatal(err)
	}

	if err := tagServerModSources(); err != nil {
		t.Fatal(err)
	}
	if got := sourcesOf(t, serverID); got != "in=modset by hand=manual path=custom in too=modset" {
		t.Errorf("server with the modset: %s", got)
	}
	// A server without a modset has only mods added by hand.
	if got := sourcesOf(t, other); got != "in=manual by hand=manual path=custom in too=manual" {
		t.Errorf("server without a modset: %s", got)
	}

	// Tags that exist are left alone, whatever the modset holds by now.
	if err := ApplyModsetDiff(setID, nil, []int{id11}); err != nil {
		t.Fatal(err)
	}
	if err := tagServerModSources(); err != nil {
		t.Fatal(err)
	}
	if got := sourcesOf(t, serverID); got != "in=modset by hand=manual path=custom in too=modset" {
		t.Errorf("a second run changed tags: %s", got)
	}
}

func testServer2(t *testing.T) int {
	t.Helper()
	branches, _ := GetBranches()
	id, err := CreateServer("Second", "second", branches[0].ID, nil, 42402, 42403, "Server", "")
	if err != nil {
		t.Fatal(err)
	}
	return int(id)
}

func TestReplaceServerModsStoresASourceForEveryEntry(t *testing.T) {
	openTestDB(t)
	if err := CreateMod("11", "one"); err != nil {
		t.Fatal(err)
	}
	if err := CreateMod("22", "two"); err != nil {
		t.Fatal(err)
	}
	known, _ := GetModsByWorkshopIDs([]string{"11", "22"})
	id11, id22 := known["11"].ID, known["22"].ID
	serverID := testServer(t, nil)

	if err := ReplaceServerMods(serverID, []ServerMod{
		{ModID: &id11, Label: "one", Source: ServerModSourceModset},
		{ModID: &id22, Label: "two", Source: "something else"},
		{CustomPath: "/srv/mods/@x", Label: "path", Source: ServerModSourceModset},
	}); err != nil {
		t.Fatal(err)
	}
	if got := sourcesOf(t, serverID); got != "one=modset two=manual path=custom" {
		t.Errorf("stored sources: %s", got)
	}
}

func TestServersPinning(t *testing.T) {
	openTestDB(t)
	serverID := testServer(t, nil)
	if err := ReplaceServerPins(serverID, []ServerContentPin{
		{ServerID: serverID, Kind: ContentKindMod, RefID: 7, Generation: 2},
		{ServerID: serverID, Kind: ContentKindBranch, RefID: 7, Generation: 1},
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := ServersPinning(ContentKindMod, 7); len(got) != 1 || got[0].Name != "Main" {
		t.Errorf("mod 7: %+v", got)
	}
	if got, _ := ServersPinning(ContentKindMod, 8); len(got) != 0 {
		t.Errorf("mod 8: %+v", got)
	}
	if _, err := ClearServerPins(serverID); err != nil {
		t.Fatal(err)
	}
	if got, _ := ServersPinning(ContentKindBranch, 7); len(got) != 0 {
		t.Errorf("after the server stopped: %+v", got)
	}
}
