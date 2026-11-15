package sync

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tbdevent/gosteam/pkg/manifest"
)

func TestEstimateWrite(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("addons/same.pbo")
	write("addons/changed.pbo")
	write("addons/unknown.pbo")

	sha := func(b byte) []byte { return []byte{b, b, b, b} }
	oldM := &manifest.Manifest{Files: []manifest.File{
		{Name: "addons/same.pbo", Size: 100, SHA: sha(1)},
		{Name: "addons/changed.pbo", Size: 200, SHA: sha(2)},
		{Name: "addons/gone-from-disk.pbo", Size: 400, SHA: sha(4)},
	}}
	newM := &manifest.Manifest{Files: []manifest.File{
		{Name: "addons", Flags: manifest.FlagDirectory},
		{Name: "addons/same.pbo", Size: 100, SHA: sha(1)},           // there, unchanged: free
		{Name: "addons/changed.pbo", Size: 250, SHA: sha(9)},        // rewritten
		{Name: "addons/unknown.pbo", Size: 300, SHA: sha(3)},        // on disk, but not in the old manifest
		{Name: "addons/gone-from-disk.pbo", Size: 400, SHA: sha(4)}, // unchanged by hash, but missing
		{Name: "addons/new.pbo", Size: 1000, SHA: sha(5)},           // new
	}}

	need, total := EstimateWrite(dir, newM, oldM)
	if total != 100+250+300+400+1000 {
		t.Errorf("total = %d", total)
	}
	if need != 250+300+400+1000 {
		t.Errorf("need = %d, want %d", need, 250+300+400+1000)
	}

	// A first install writes everything, whatever happens to lie in the folder.
	if need, total := EstimateWrite(t.TempDir(), newM, nil); need != total {
		t.Errorf("first install: need %d of %d", need, total)
	}
	// Nothing changed: nothing to write.
	if need, _ := EstimateWrite(dir, &manifest.Manifest{Files: oldM.Files[:1]}, oldM); need != 0 {
		t.Errorf("unchanged content: need %d", need)
	}
}
