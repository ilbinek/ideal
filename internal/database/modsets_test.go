package database

import (
	"errors"
	"fmt"
	"testing"
)

func openTestDB(t *testing.T) {
	t.Helper()
	t.Setenv("IDEAL_DATA_DIR", t.TempDir())
	if err := Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Close() })
}

func TestAddModToAMissingModsetLeavesNothingBehind(t *testing.T) {
	openTestDB(t)

	if err := AddMod(42, "11", "Alpha"); !errors.Is(err, ErrModsetNotFound) {
		t.Fatalf("AddMod into a missing modset: %v", err)
	}
	if all, _ := GetAllMods(); len(all) != 0 {
		t.Fatalf("the mod was stored although adding it failed: %+v", all)
	}
}

func TestAddModsBulk(t *testing.T) {
	openTestDB(t)
	setID, err := CreateModsetWithMods("Friday", []ModRef{{WorkshopID: "11", Name: "Alpha"}})
	if err != nil {
		t.Fatal(err)
	}

	added, err := AddModsBulk(&setID, []ModRef{
		{WorkshopID: "11", Name: "A new name that must not win"},
		{WorkshopID: "22", Name: "Bravo"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 2 || added[0].Created || added[0].Linked || !added[1].Created || !added[1].Linked {
		t.Errorf("added = %+v", added)
	}
	mods, _ := GetMods(setID)
	if len(mods) != 2 || mods[0].Name != "Alpha" {
		t.Errorf("modset mods: %+v", mods)
	}

	// Without a modset the mods only enter the catalogue.
	alone, err := AddModsBulk(nil, []ModRef{{WorkshopID: "33", Name: "Charlie"}})
	if err != nil || len(alone) != 1 || !alone[0].Created || alone[0].Linked {
		t.Errorf("standalone: %+v, %v", alone, err)
	}
	if mods, _ := GetMods(setID); len(mods) != 2 {
		t.Errorf("the standalone mod ended up in the modset")
	}
}

func TestCreateModsetWithModsIsAllOrNothing(t *testing.T) {
	openTestDB(t)
	if _, err := CreateModsetWithMods("Friday", []ModRef{{WorkshopID: "11", Name: "Alpha"}}); err != nil {
		t.Fatal(err)
	}
	_, err := CreateModsetWithMods("Friday", []ModRef{{WorkshopID: "22", Name: "Bravo"}})
	if !errors.Is(err, ErrModsetNameTaken) {
		t.Fatalf("second modset of the same name: %v", err)
	}
	if all, _ := GetAllMods(); len(all) != 1 {
		t.Errorf("the refused modset's mod was stored: %+v", all)
	}
	if sets, _ := GetModsets(); len(sets) != 1 {
		t.Errorf("modsets: %+v", sets)
	}
}

func TestApplyModsetDiff(t *testing.T) {
	openTestDB(t)
	setID, _ := CreateModsetWithMods("Friday", []ModRef{{WorkshopID: "11", Name: "Alpha"}, {WorkshopID: "22", Name: "Bravo"}})
	other, _ := CreateModsetWithMods("Saturday", []ModRef{{WorkshopID: "22", Name: "Bravo"}})
	known, _ := GetModsByWorkshopIDs([]string{"11", "22", "99"})
	if len(known) != 2 {
		t.Fatalf("known = %+v", known)
	}

	if err := ApplyModsetDiff(setID, []ModRef{{WorkshopID: "33", Name: "Charlie"}}, []int{known["22"].ID}); err != nil {
		t.Fatal(err)
	}
	mods, _ := GetMods(setID)
	if len(mods) != 2 || mods[0].WorkshopID != "11" || mods[1].WorkshopID != "33" {
		t.Errorf("modset mods: %+v", mods)
	}
	// Leaving one modset touches neither the mod nor its place in another.
	if mods, _ := GetMods(other); len(mods) != 1 {
		t.Errorf("the other modset lost its mod")
	}
	if all, _ := GetAllMods(); len(all) != 3 {
		t.Errorf("catalogue: %d mods, want 3", len(all))
	}

	if err := ApplyModsetDiff(999, []ModRef{{WorkshopID: "44", Name: "Delta"}}, nil); !errors.Is(err, ErrModsetNotFound) {
		t.Errorf("diff against a missing modset: %v", err)
	}
	if all, _ := GetAllMods(); len(all) != 3 {
		t.Errorf("a refused diff stored a mod")
	}
}

func TestGetModsByWorkshopIDsInParts(t *testing.T) {
	openTestDB(t)
	refs := make([]ModRef, 1200)
	ids := make([]string, len(refs))
	for i := range refs {
		ids[i] = fmt.Sprint(5000 + i)
		refs[i] = ModRef{WorkshopID: ids[i], Name: "Mod " + ids[i]}
	}
	if _, err := AddModsBulk(nil, refs); err != nil {
		t.Fatal(err)
	}
	got, err := GetModsByWorkshopIDs(append(ids, "1", "2"))
	if err != nil || len(got) != 1200 {
		t.Fatalf("got %d mods, %v", len(got), err)
	}
}
