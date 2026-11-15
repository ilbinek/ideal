package contentver

import (
	"os"
	"path/filepath"
	"testing"
)

// staleStagingFolder leaves what an external download tool leaves behind when
// it fails: a real folder with files where the staging link should be.
func staleStagingFolder(t *testing.T, workshopID string) string {
	t.Helper()
	dir := filepath.Join(StagingRoot(), workshopID)
	if err := os.MkdirAll(filepath.Join(dir, "addons"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "addons", "half.pbo"), []byte("partial"), 0644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestClearStagingRemovesAFolderToo(t *testing.T) {
	t.Setenv("IDEAL_DATA_DIR", t.TempDir())
	dir := staleStagingFolder(t, "450814997")

	ClearStaging("450814997")
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatalf("the stale staging folder is still there: %v", err)
	}
	// An id that is not a number is never joined into a path to remove.
	ClearStaging("..")
	if _, err := os.Stat(StagingRoot()); err != nil {
		t.Fatalf("the staging root went with it: %v", err)
	}
}

func TestClearAllStaging(t *testing.T) {
	t.Setenv("IDEAL_DATA_DIR", t.TempDir())
	staleStagingFolder(t, "11")
	staleStagingFolder(t, "22")

	ClearAllStaging()
	left, err := os.ReadDir(StagingRoot())
	if err != nil || len(left) != 0 {
		t.Fatalf("left in staging: %v, %v", left, err)
	}
	// With no staging folder at all there is nothing to do.
	if err := os.RemoveAll(StagingRoot()); err != nil {
		t.Fatal(err)
	}
	ClearAllStaging()
}

// A folder left in staging used to make every later download of that mod fail:
// it could not be replaced by the link, and removing it failed silently.
func TestLinkStagingTargetReplacesAStaleFolder(t *testing.T) {
	t.Setenv("IDEAL_DATA_DIR", t.TempDir())
	dir := staleStagingFolder(t, "450814997")
	gen := ModGenerationDir("450814997", 2)

	if err := LinkStagingTarget("450814997", gen); err != nil {
		if os.IsPermission(err) || isPrivilegeError(err) {
			t.Skipf("this account may not create symbolic links: %v", err)
		}
		t.Fatal(err)
	}
	info, err := os.Lstat(dir)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("staging entry is not a link: %v %v", info, err)
	}
	// Writing through the link lands in the generation folder.
	if err := os.WriteFile(filepath.Join(dir, "mod.cpp"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(gen, "mod.cpp")); err != nil {
		t.Fatalf("the file did not arrive in the generation folder: %v", err)
	}
	// Clearing the link leaves the generation alone.
	ClearStaging("450814997")
	if _, err := os.Stat(filepath.Join(gen, "mod.cpp")); err != nil {
		t.Fatalf("clearing the staging link removed the download: %v", err)
	}
}

// isPrivilegeError recognises Windows refusing to create a symbolic link for an
// account without that right.
func isPrivilegeError(err error) bool {
	var linkErr *os.LinkError
	if !asLinkError(err, &linkErr) {
		return false
	}
	return linkErr.Err != nil && linkErr.Err.Error() == "A required privilege is not held by the client."
}

func asLinkError(err error, target **os.LinkError) bool {
	for err != nil {
		if le, ok := err.(*os.LinkError); ok {
			*target = le
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}
