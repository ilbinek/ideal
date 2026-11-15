package server

import (
	"strings"
	"testing"

	"arma3modmanager/internal/database"
)

func pin(kind string, id, gen int) database.ServerContentPin {
	return database.ServerContentPin{Kind: kind, RefID: id, Generation: gen}
}

func kinds(items []DriftItem) string {
	parts := make([]string, len(items))
	for i, it := range items {
		parts[i] = it.Kind + ":" + string(rune('0'+it.ID))
	}
	return strings.Join(parts, " ")
}

func TestDiffPins(t *testing.T) {
	const mod, branch = database.ContentKindMod, database.ContentKindBranch
	running := []database.ServerContentPin{pin(branch, 1, 3), pin(mod, 4, 1), pin(mod, 5, 2), pin(mod, 6, 1)}

	cases := []struct {
		name   string
		wanted []database.ServerContentPin
		want   string
	}{
		{"nothing changed", []database.ServerContentPin{pin(mod, 6, 1), pin(branch, 1, 3), pin(mod, 5, 2), pin(mod, 4, 1)}, ""},
		{"a mod was downloaded anew", []database.ServerContentPin{pin(branch, 1, 3), pin(mod, 4, 1), pin(mod, 5, 3), pin(mod, 6, 1)}, "mod_updated:5"},
		{"the game was updated", []database.ServerContentPin{pin(branch, 1, 4), pin(mod, 4, 1), pin(mod, 5, 2), pin(mod, 6, 1)}, "branch_updated:1"},
		{"a mod was added and one removed", []database.ServerContentPin{pin(branch, 1, 3), pin(mod, 4, 1), pin(mod, 5, 2), pin(mod, 7, 1)}, "mod_added:7 mod_removed:6"},
		// Said once, by the branch it would start from now.
		{"moved to another branch", []database.ServerContentPin{pin(branch, 2, 1), pin(mod, 4, 1), pin(mod, 5, 2), pin(mod, 6, 1)}, "branch_changed:2"},
		{"the branch is gone", []database.ServerContentPin{pin(mod, 4, 1), pin(mod, 5, 2), pin(mod, 6, 1)}, "branch_changed:1"},
		{"everything at once", []database.ServerContentPin{pin(branch, 1, 4), pin(mod, 4, 2), pin(mod, 8, 1)}, "branch_updated:1 mod_updated:4 mod_added:8 mod_removed:5 mod_removed:6"},
	}
	for _, c := range cases {
		if got := kinds(diffPins(running, c.wanted)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// Two passes over the same state give the same list in the same order,
	// which is what keeps an unchanged state from being broadcast again.
	a := diffPins(running, cases[6].wanted)
	b := diffPins(running, cases[6].wanted)
	if !sameDrift(driftView{1: a}, driftView{1: b}) {
		t.Error("the same difference compared unequal")
	}
	if sameDrift(driftView{1: a}, driftView{1: a[:1]}) || sameDrift(driftView{1: a}, driftView{}) {
		t.Error("different drift compared equal")
	}
}

func TestComputeDriftAgainstTheDatabase(t *testing.T) {
	t.Setenv("IDEAL_DATA_DIR", t.TempDir())
	if err := database.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	branches, _ := database.GetBranches()
	branchID := branches[0].ID
	id64, err := database.CreateServer("Main", "main", branchID, nil, 42302, 42303, "Server", "")
	if err != nil {
		t.Fatal(err)
	}
	serverID := int(id64)

	refs := []database.ModRef{{WorkshopID: "11", Name: "Alpha"}, {WorkshopID: "22", Name: "Bravo"}, {WorkshopID: "33", Name: "Charlie"}}
	if _, err := database.AddModsBulk(nil, refs); err != nil {
		t.Fatal(err)
	}
	mods, _ := database.GetModsByWorkshopIDs([]string{"11", "22", "33"})
	alpha, bravo, charlie := mods["11"].ID, mods["22"].ID, mods["33"].ID
	for _, id := range []int{alpha, bravo} {
		if err := database.FinalizeModGeneration(id, 1, "x", "y", 100); err != nil {
			t.Fatal(err)
		}
	}
	if err := database.FinalizeBranchGeneration(branchID, 1, "b/1", "100", 1); err != nil {
		t.Fatal(err)
	}
	// Charlie is on the list but not downloaded; it is not loaded and not pinned.
	if err := database.ReplaceServerMods(serverID, []database.ServerMod{
		{ModID: &alpha, Label: "Alpha", Enabled: true},
		{ModID: &bravo, Label: "Bravo", Enabled: true},
		{ModID: &charlie, Label: "Charlie", Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}

	// The server starts: it pins what a start loads.
	started, err := database.WantedServerPins(serverID)
	if err != nil || len(started) != 3 {
		t.Fatalf("pins at start: %+v, %v", started, err)
	}
	if err := database.ReplaceServerPins(serverID, started); err != nil {
		t.Fatal(err)
	}
	if view, err := computeDrift(); err != nil || len(view) != 0 {
		t.Fatalf("a server that just started needs no restart: %+v, %v", view, err)
	}

	// Alpha is updated, Charlie gets downloaded, Bravo is switched off, and
	// the game is updated.
	if err := database.FinalizeModGeneration(alpha, 2, "x2", "y", 100); err != nil {
		t.Fatal(err)
	}
	if err := database.FinalizeModGeneration(charlie, 1, "x", "y", 100); err != nil {
		t.Fatal(err)
	}
	if err := database.ReplaceServerMods(serverID, []database.ServerMod{
		{ModID: &alpha, Label: "Alpha", Enabled: true},
		{ModID: &bravo, Label: "Bravo", Enabled: false},
		{ModID: &charlie, Label: "Charlie", Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.FinalizeBranchGeneration(branchID, 2, "b/2", "101", 1); err != nil {
		t.Fatal(err)
	}
	view, err := computeDrift()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range view[serverID] {
		got = append(got, it.Kind+"="+it.Name)
	}
	want := "branch_updated=" + branches[0].Name + " mod_updated=Alpha mod_added=Charlie mod_removed=Bravo"
	if strings.Join(got, " ") != want {
		t.Errorf("drift: %q, want %q", strings.Join(got, " "), want)
	}

	// Stopped: no pins, no drift.
	if _, err := database.ClearServerPins(serverID); err != nil {
		t.Fatal(err)
	}
	if view, _ := computeDrift(); len(view) != 0 {
		t.Errorf("a stopped server needs no restart: %+v", view)
	}
}
