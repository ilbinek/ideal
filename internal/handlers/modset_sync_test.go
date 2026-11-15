package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"arma3modmanager/internal/database"
)

// serverOnModset is a server whose modset holds the given Workshop ids, seeded
// the way choosing a modset on the server page seeds it.
func serverOnModset(t *testing.T, workshopIDs ...string) (serverID, modsetID int, modID map[string]int) {
	t.Helper()
	serverID = newAutomationServer(t)
	refs := make([]database.ModRef, len(workshopIDs))
	for i, id := range workshopIDs {
		refs[i] = database.ModRef{WorkshopID: id, Name: "Mod " + id}
	}
	modsetID, err := database.CreateModsetWithMods("Friday", refs)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := database.GetServer(serverID)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateServer(serverID, srv.Name, srv.BranchID, &modsetID, srv.GamePort, srv.SteamPort,
		srv.ProfileName, srv.ServerBinary, srv.ExtraLaunchParams, srv.EnabledCdlcs); err != nil {
		t.Fatal(err)
	}
	if err := database.SeedServerModsFromModset(serverID, modsetID); err != nil {
		t.Fatal(err)
	}
	return serverID, modsetID, modIDs(t, workshopIDs...)
}

func modIDs(t *testing.T, workshopIDs ...string) map[string]int {
	t.Helper()
	known, err := database.GetModsByWorkshopIDs(workshopIDs)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]int, len(known))
	for id, m := range known {
		out[id] = m.ID
	}
	return out
}

// listOf describes a server's mod list as "workshopId:source[:flags]" in order.
func listOf(t *testing.T, serverID int) string {
	t.Helper()
	mods, err := database.GetServerMods(serverID)
	if err != nil {
		t.Fatal(err)
	}
	var parts []string
	for _, sm := range mods {
		if sm.ModID == nil {
			parts = append(parts, "path:"+sm.Source)
			continue
		}
		mod, err := database.GetMod(*sm.ModID)
		if err != nil {
			t.Fatal(err)
		}
		entry := mod.WorkshopID + ":" + sm.Source
		if sm.IsServerMod {
			entry += ":server"
		}
		if !sm.Enabled {
			entry += ":off"
		}
		parts = append(parts, entry)
	}
	return strings.Join(parts, " ")
}

func diffOf(t *testing.T, serverID int) modsetDiff {
	t.Helper()
	rec := callAs(t, fullAdmin(), GetServerModsetDiffHandler, "GET", serverID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("diff: %d %s", rec.Code, rec.Body)
	}
	return decode[modsetDiff](t, rec)
}

func diffIDs(entries []modsetDiffEntry) string {
	ids := make([]string, len(entries))
	for i, e := range entries {
		ids[i] = e.WorkshopID
	}
	return strings.Join(ids, ",")
}

func syncBody(add, remove []int) string {
	raw, _ := json.Marshal(map[string]any{"add": add, "remove": remove})
	return string(raw)
}

func TestSyncServerWithItsModset(t *testing.T) {
	serverID, modsetID, ids := serverOnModset(t, "11", "22", "33")
	if got := listOf(t, serverID); got != "11:modset 22:modset 33:modset" {
		t.Fatalf("seeded list: %s", got)
	}
	if d := diffOf(t, serverID); len(d.Add)+len(d.Remove)+len(d.Extra) != 0 || d.Unchanged != 3 || d.ModsetName != "Friday" {
		t.Fatalf("a freshly seeded server should match its modset: %+v", d)
	}

	// The admin reorders, makes 22 a switched-off server mod and adds 44 by
	// hand. The page's idea of where a mod came from is not taken over.
	if err := database.CreateMod("44", "Mod 44"); err != nil {
		t.Fatal(err)
	}
	ids["44"] = modIDs(t, "44")["44"]
	off := false
	put := modsBody(t,
		map[string]any{"modId": ids["33"], "label": "Mod 33", "source": "manual"},
		map[string]any{"modId": ids["44"], "label": "Mod 44", "source": "modset"},
		map[string]any{"modId": ids["22"], "label": "Mod 22", "isServerMod": true, "enabled": off},
		map[string]any{"modId": ids["11"], "label": "Mod 11"},
	)
	if rec := callAs(t, fullAdmin(), PutServerModsHandler, "PUT", serverID, put); rec.Code != http.StatusOK {
		t.Fatalf("save list: %d %s", rec.Code, rec.Body)
	}
	if got := listOf(t, serverID); got != "33:modset 44:manual 22:modset:server:off 11:modset" {
		t.Fatalf("saved list: %s", got)
	}

	// The modset changes: 55 comes in, 33 goes out.
	if err := database.ApplyModsetDiff(modsetID, []database.ModRef{{WorkshopID: "55", Name: "Mod 55"}}, []int{ids["33"]}); err != nil {
		t.Fatal(err)
	}
	ids["55"] = modIDs(t, "55")["55"]
	d := diffOf(t, serverID)
	if diffIDs(d.Add) != "55" || diffIDs(d.Remove) != "33" || diffIDs(d.Extra) != "44" || d.Unchanged != 2 {
		t.Fatalf("diff: %+v", d)
	}
	// Looking changes nothing.
	if got := listOf(t, serverID); got != "33:modset 44:manual 22:modset:server:off 11:modset" {
		t.Fatalf("the diff changed the list: %s", got)
	}

	rec := callAs(t, serverAdmin(serverID), SyncServerModsetHandler, "POST", serverID, syncBody([]int{ids["55"]}, []int{ids["33"]}))
	if rec.Code != http.StatusOK {
		t.Fatalf("sync: %d %s", rec.Code, rec.Body)
	}
	// What stays keeps its place, load mode and switch; the new mod goes last.
	if got := listOf(t, serverID); got != "44:manual 22:modset:server:off 11:modset 55:modset" {
		t.Fatalf("synced list: %s", got)
	}
	after := decode[struct {
		Added, Removed int
		Diff           modsetDiff
	}](t, rec)
	if after.Added != 1 || after.Removed != 1 || len(after.Diff.Add)+len(after.Diff.Remove) != 0 || diffIDs(after.Diff.Extra) != "44" {
		t.Errorf("sync answer: %+v", after)
	}

	// The same choice again is no longer part of the difference.
	if rec := callAs(t, fullAdmin(), SyncServerModsetHandler, "POST", serverID, syncBody([]int{ids["55"]}, nil)); rec.Code != http.StatusConflict {
		t.Errorf("stale sync: %d %s", rec.Code, rec.Body)
	}
	// A mod of the modset cannot be "synced away".
	if rec := callAs(t, fullAdmin(), SyncServerModsetHandler, "POST", serverID, syncBody(nil, []int{ids["11"]})); rec.Code != http.StatusConflict {
		t.Errorf("removing a modset mod through sync: %d", rec.Code)
	}
	if rec := callAs(t, fullAdmin(), SyncServerModsetHandler, "POST", serverID, syncBody(nil, nil)); rec.Code != http.StatusBadRequest {
		t.Errorf("empty sync: %d", rec.Code)
	}
	if got := listOf(t, serverID); got != "44:manual 22:modset:server:off 11:modset 55:modset" {
		t.Fatalf("refused syncs changed the list: %s", got)
	}

	// The mod added by hand may be removed on request.
	if rec := callAs(t, fullAdmin(), SyncServerModsetHandler, "POST", serverID, syncBody(nil, []int{ids["44"]})); rec.Code != http.StatusOK {
		t.Fatalf("removing the extra: %d %s", rec.Code, rec.Body)
	}
	if got := listOf(t, serverID); got != "22:modset:server:off 11:modset 55:modset" {
		t.Fatalf("list without the extra: %s", got)
	}
}

func TestSyncNeedsAModset(t *testing.T) {
	serverID := newAutomationServer(t)

	if d := diffOf(t, serverID); d.ModsetID != 0 || d.Add == nil || len(d.Add) != 0 {
		t.Errorf("a server without a modset: %+v", d)
	}
	if rec := callAs(t, fullAdmin(), SyncServerModsetHandler, "POST", serverID, syncBody([]int{1}, nil)); rec.Code != http.StatusConflict {
		t.Errorf("sync without a modset: %d", rec.Code)
	}
}

func TestDeletingAModInUseIsRefused(t *testing.T) {
	serverID, modsetID, ids := serverOnModset(t, "11", "22")
	pin := []database.ServerContentPin{{ServerID: serverID, Kind: database.ContentKindMod, RefID: ids["11"], Generation: 1}}
	if err := database.ReplaceServerPins(serverID, pin); err != nil {
		t.Fatal(err)
	}

	rec := callAs(t, fullAdmin(), DeleteModAPIHandler, "DELETE", ids["11"], "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Main") {
		t.Fatalf("deleting a mod a running server loads: %d %s", rec.Code, rec.Body)
	}

	// In a batch the mod in use is reported and the rest goes.
	if err := database.CreateMod("33", "Mod 33"); err != nil {
		t.Fatal(err)
	}
	ids["33"] = modIDs(t, "33")["33"]
	rec = callAs(t, fullAdmin(), BulkDeleteModsHandler, "POST", 0, fmt.Sprintf(`{"ids":[%d,%d]}`, ids["11"], ids["33"]))
	bulk := decode[struct {
		Deleted int
		Failed  []int
		Reasons map[string]string
	}](t, rec)
	if bulk.Deleted != 1 || len(bulk.Failed) != 1 || bulk.Failed[0] != ids["11"] || !strings.Contains(bulk.Reasons[fmt.Sprint(ids["11"])], "running server") {
		t.Errorf("bulk delete: %+v", bulk)
	}

	// Deleting the modset together with its mods: nothing goes when one is in use.
	rec = callAs(t, fullAdmin(), DeleteModsetAPIHandler, "DELETE", modsetID, fmt.Sprintf(`{"deleteModIds":[%d,%d]}`, ids["22"], ids["11"]))
	if rec.Code != http.StatusConflict {
		t.Fatalf("modset delete with a mod in use: %d %s", rec.Code, rec.Body)
	}
	if left, _ := database.GetMods(modsetID); len(left) != 2 {
		t.Errorf("the refused delete removed mods: %d left", len(left))
	}
	if _, err := database.GetModset(modsetID); err != nil {
		t.Errorf("the refused delete removed the modset: %v", err)
	}

	// Once the server has stopped, the mod can go.
	if _, err := database.ClearServerPins(serverID); err != nil {
		t.Fatal(err)
	}
	if rec := callAs(t, fullAdmin(), DeleteModAPIHandler, "DELETE", ids["11"], ""); rec.Code != http.StatusOK {
		t.Fatalf("delete after the server stopped: %d %s", rec.Code, rec.Body)
	}
	if rec := callAs(t, fullAdmin(), DeleteModAPIHandler, "DELETE", ids["11"], ""); rec.Code != http.StatusNotFound {
		t.Errorf("deleting it twice: %d", rec.Code)
	}
}

func TestDeletingABranchInUseIsRefused(t *testing.T) {
	serverID := newAutomationServer(t)
	srv, _ := database.GetServer(serverID)

	// The branch the server is set to.
	if rec := callAs(t, fullAdmin(), DeleteBranchHandler, "DELETE", srv.BranchID, ""); rec.Code != http.StatusConflict {
		t.Fatalf("deleting the server's branch: %d %s", rec.Code, rec.Body)
	}

	// A branch no server is set to, but one still runs from: it was switched
	// to another branch while running.
	other, err := database.CreateBranch("Old", "legacy", "./arma3/branches/old")
	if err != nil {
		t.Fatal(err)
	}
	pin := []database.ServerContentPin{{ServerID: serverID, Kind: database.ContentKindBranch, RefID: int(other), Generation: 1}}
	if err := database.ReplaceServerPins(serverID, pin); err != nil {
		t.Fatal(err)
	}
	rec := callAs(t, fullAdmin(), DeleteBranchHandler, "DELETE", int(other), "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Main") {
		t.Fatalf("deleting a branch a server still runs from: %d %s", rec.Code, rec.Body)
	}
	if _, err := database.GetBranch(int(other)); err != nil {
		t.Fatalf("the refused delete removed the branch: %v", err)
	}

	if _, err := database.ClearServerPins(serverID); err != nil {
		t.Fatal(err)
	}
	if rec := callAs(t, fullAdmin(), DeleteBranchHandler, "DELETE", int(other), ""); rec.Code != http.StatusOK {
		t.Fatalf("delete after the server stopped: %d %s", rec.Code, rec.Body)
	}
}
