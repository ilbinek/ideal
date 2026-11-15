package handlers

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/server"
)

func TestDiskOverview(t *testing.T) {
	newAutomationServer(t)
	refs := []database.ModRef{{WorkshopID: "11", Name: "A"}, {WorkshopID: "22", Name: "B"}, {WorkshopID: "33", Name: "C"}}
	if _, err := database.AddModsBulk(nil, refs); err != nil {
		t.Fatal(err)
	}
	ids := modIDs(t, "11", "22", "33")
	// 11 and 22 are downloaded; 22 from before sizes were recorded.
	if err := database.FinalizeModGeneration(ids["11"], 1, "./mods/11/1", "./mods/11", 4000); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateModDownloaded(ids["22"], true, "./mods/22"); err != nil {
		t.Fatal(err)
	}

	rec := callAs(t, serverAdmin(1), GetDiskHandler, "GET", 0, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("disk: %d %s", rec.Code, rec.Body)
	}
	got := decode[diskOverview](t, rec)
	if got.TotalBytes == 0 || got.FreeBytes > got.TotalBytes {
		t.Errorf("disk: %d free of %d", got.FreeBytes, got.TotalBytes)
	}
	if got.ModsBytes != 4000 || got.ModsCount != 2 || got.Unmeasured != 1 {
		t.Errorf("mods: %+v", got.ContentTotals)
	}
	if got.ReserveBytes != database.DefaultDiskReserveGB<<30 || got.WarnBytes != 10<<30 {
		t.Errorf("levels: reserve %d, warn %d", got.ReserveBytes, got.WarnBytes)
	}

	// The list of mods carries each mod's size.
	mods, _ := database.GetAllMods()
	sizes := map[string]int64{}
	for _, m := range mods {
		sizes[m.WorkshopID] = m.SizeBytes
	}
	if sizes["11"] != 4000 || sizes["22"] != 0 || sizes["33"] != 0 {
		t.Errorf("sizes in the list: %v", sizes)
	}
	// A mod downloaded again replaces its size, and stays one current generation.
	if err := database.FinalizeModGeneration(ids["11"], 2, "./mods/11/2", "./mods/11", 5500); err != nil {
		t.Fatal(err)
	}
	cur, err := database.GetCurrentModGeneration(ids["11"])
	if err != nil || cur == nil || cur.Generation != 2 {
		t.Fatalf("current generation: %+v, %v", cur, err)
	}
	if mod, _ := database.GetMod(ids["11"]); mod.SizeBytes != 5500 || !mod.Downloaded {
		t.Errorf("mod after the second download: %+v", mod)
	}
}

func TestBranchFinalizeRecordsSizeAndBuild(t *testing.T) {
	newAutomationServer(t)
	branches, _ := database.GetBranches()
	id := branches[0].ID

	if err := database.FinalizeBranchGeneration(id, 1, "./arma3/branches/x/1", "1234", 9000); err != nil {
		t.Fatal(err)
	}
	b, err := database.GetBranch(id)
	if err != nil || !b.Installed || b.BuildID != "1234" || b.SizeBytes != 9000 || b.UpdateAvailable {
		t.Fatalf("branch after install: %+v, %v", b, err)
	}
	// An update whose build id is not known keeps the one it had.
	if err := database.FinalizeBranchGeneration(id, 2, "./arma3/branches/x/2", "", 9500); err != nil {
		t.Fatal(err)
	}
	b, _ = database.GetBranch(id)
	if b.BuildID != "1234" || b.SizeBytes != 9500 {
		t.Errorf("branch after an update without build id: %+v", b)
	}
	cur, _ := database.GetCurrentBranchGeneration(id)
	if cur == nil || cur.Generation != 2 {
		t.Errorf("current generation: %+v", cur)
	}
	totals, _ := database.GetContentTotals()
	if totals.BranchesBytes != 9500 || totals.BranchesCount != 1 {
		t.Errorf("totals: %+v", totals)
	}
}

func TestServerDiskUsage(t *testing.T) {
	id := newAutomationServer(t)
	srv, _ := database.GetServer(id)
	root := server.InstanceDir(srv.Slug)
	write := func(name string, n int) {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("logs/a.rpt", 3000)
	write("logs/b.rpt", 2000)
	write("mpmissions/op.Altis.pbo", 700)
	write("server.cfg", 50)
	if err := os.MkdirAll(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The game and the mods are linked in; what a link points at is not counted.
	elsewhere := t.TempDir()
	if err := os.WriteFile(filepath.Join(elsewhere, "arma3server.bin"), make([]byte, 90_000), 0o644); err != nil {
		t.Fatal(err)
	}
	linked := os.Symlink(elsewhere, filepath.Join(root, "game")) == nil

	rec := callAs(t, serverAdmin(id), GetServerDiskHandler, "GET", id, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("server disk: %d %s", rec.Code, rec.Body)
	}
	got := decode[struct {
		TotalBytes int64
		Entries    []serverDiskEntry
	}](t, rec)
	if got.TotalBytes != 5750 {
		t.Errorf("total = %d, want 5750 (link created: %v)", got.TotalBytes, linked)
	}
	want := []string{"logs=5000", "mpmissions=700", "server.cfg=50"}
	if len(got.Entries) != len(want) {
		t.Fatalf("entries: %+v", got.Entries)
	}
	for i, e := range got.Entries {
		if s := e.Name + "=" + strconv.FormatInt(e.Bytes, 10); s != want[i] {
			t.Errorf("entry %d: %s, want %s", i, s, want[i])
		}
	}
	if !got.Entries[0].IsDir || got.Entries[2].IsDir {
		t.Errorf("kinds: %+v", got.Entries)
	}
}

func TestDiskReserveSetting(t *testing.T) {
	newAutomationServer(t)
	put := func(body string) int {
		return callAs(t, fullAdmin(), PutMonitorSettingsHandler, "PUT", 0, body).Code
	}
	if code := put(`{"diskReserveGb":-1}`); code != http.StatusBadRequest {
		t.Errorf("negative reserve: %d", code)
	}
	if code := put(`{"diskReserveGb":` + strconv.Itoa(database.MaxDiskReserveGB+1) + `}`); code != http.StatusBadRequest {
		t.Errorf("huge reserve: %d", code)
	}
	if code := put(`{"diskReserveGb":25}`); code != http.StatusOK {
		t.Fatalf("setting the reserve: %d", code)
	}
	// Saving one setting leaves the other as it was.
	s, _ := database.GetMonitorSettings()
	if s.DiskReserveGB != 25 || s.LowDiskWarnGB != 10 {
		t.Errorf("after setting the reserve: %+v", s)
	}
	if code := put(`{"lowDiskWarnGb":40}`); code != http.StatusOK {
		t.Fatalf("setting the warning: %d", code)
	}
	s, _ = database.GetMonitorSettings()
	if s.DiskReserveGB != 25 || s.LowDiskWarnGB != 40 {
		t.Errorf("after setting the warning: %+v", s)
	}
}
