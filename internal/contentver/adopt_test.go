package contentver

import (
	"os"
	"path/filepath"
	"testing"

	"arma3modmanager/internal/database"
)

func TestAdoptableGeneration(t *testing.T) {
	none := func(int) bool { return false }
	cases := []struct {
		name     string
		onDisk   []int
		recorded map[int]bool
		writing  func(int) bool
		want     int
	}{
		{"content from before generations were recorded", []int{1}, nil, none, 1},
		{"the newest unrecorded one", []int{1, 2, 3}, map[int]bool{3: true}, none, 2},
		{"a first install still downloading", []int{1}, map[int]bool{1: true}, none, 0},
		{"being written, record not there yet", []int{1}, nil, func(g int) bool { return g == 1 }, 0},
		{"nothing on disk", nil, nil, none, 0},
	}
	for _, c := range cases {
		if got := adoptableGeneration(c.onDisk, c.recorded, c.writing); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

// Looking at a branch while its first install is still downloading used to
// make the half-downloaded folder the branch's current, "installed" content,
// and a failed install then left it there.
func TestLookingAtABranchDoesNotAdoptAnInstallInProgress(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("IDEAL_DATA_DIR", tmp)
	if err := database.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	installPath := filepath.Join(tmp, "arma3", "branches", "fresh")
	id64, err := database.CreateBranch("Fresh", "", installPath)
	if err != nil {
		t.Fatal(err)
	}
	branchID := int(id64)

	dir, gen, err := PrepareBranchInstall(branchID, installPath)
	if err != nil {
		t.Fatal(err)
	}
	// The server binary arrives long before the download is complete.
	if err := os.WriteFile(filepath.Join(dir, "arma3server_x64.exe"), []byte("half"), 0755); err != nil {
		t.Fatal(err)
	}

	// Anything that asks where the branch's files are.
	content, current, err := CurrentBranchContentDir(branchID, installPath)
	if err != nil {
		t.Fatal(err)
	}
	if current != 0 || content == dir {
		t.Fatalf("the install in progress was taken as current: generation %d, %s", current, content)
	}
	if cur, _ := database.GetCurrentBranchGeneration(branchID); cur != nil {
		t.Fatalf("a current generation was recorded: %+v", cur)
	}

	// The install fails: nothing is left behind.
	AbortBranchInstall(branchID, installPath, gen)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the failed install's folder is still there: %v", err)
	}
}

// Content that was put there by hand, or by a version from before generations
// existed, is still taken over.
func TestLookingAtABranchAdoptsUnrecordedContent(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("IDEAL_DATA_DIR", tmp)
	if err := database.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	installPath := filepath.Join(tmp, "arma3", "branches", "legacy")
	id64, _ := database.CreateBranch("Legacy", "", installPath)
	branchID := int(id64)
	if err := os.MkdirAll(installPath, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(installPath, "arma3server_x64.exe"), []byte("flat"), 0755); err != nil {
		t.Fatal(err)
	}

	content, current, err := CurrentBranchContentDir(branchID, installPath)
	if err != nil {
		t.Fatal(err)
	}
	if current != 1 {
		t.Fatalf("flat content was not adopted: generation %d", current)
	}
	if _, err := os.Stat(filepath.Join(content, "arma3server_x64.exe")); err != nil {
		t.Fatalf("the adopted generation lacks the binary: %v", err)
	}
}
