package utils

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocalModsMirrorPathStaysInsideLocalmods(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("IDEAL_DATA_DIR", dir)
	localmods := LocalModsDir("alpha")

	got, err := LocalModsMirrorPath("alpha", filepath.Join("some", "where", "@ACE"))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(localmods, "@ace"); got != want {
		t.Fatalf("LocalModsMirrorPath() = %q, want %q", got, want)
	}

	// filepath.Base of each of these is not a folder name of its own.
	for _, bad := range []string{
		"..",
		".",
		"",
		// Built by hand: filepath.Join would clean the ".." away.
		dir + string(filepath.Separator) + "addons" + string(filepath.Separator) + "..",
		string(filepath.Separator),
	} {
		if p, err := LocalModsMirrorPath("alpha", bad); err == nil {
			t.Errorf("LocalModsMirrorPath(%q) = %q, want an error", bad, p)
		}
	}
}

func TestSyncModMirrorRefusesOverlap(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "data")
	inside := filepath.Join(src, "servers", "alpha")
	if err := os.MkdirAll(inside, 0755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(src, "config.json")
	if err := os.WriteFile(secret, []byte("secret"), 0644); err != nil {
		t.Fatal(err)
	}

	cases := []struct{ name, src, dest string }{
		{"destination inside source", src, inside},
		{"source inside destination", inside, src},
		{"same folder", src, src},
		{"same folder, spelled with ..", src, filepath.Join(src, "servers", "..")},
	}
	for _, c := range cases {
		if err := SyncModMirror(c.src, c.dest); err == nil {
			t.Errorf("%s: SyncModMirror succeeded, want a refusal", c.name)
		}
	}

	// Nothing was linked into the instance and nothing was removed from the source.
	if _, err := os.Lstat(filepath.Join(inside, "config.json")); err == nil {
		t.Error("config.json was linked into the instance folder")
	}
	if got, err := os.ReadFile(secret); err != nil || string(got) != "secret" {
		t.Errorf("source file changed: %q, %v", got, err)
	}
}
