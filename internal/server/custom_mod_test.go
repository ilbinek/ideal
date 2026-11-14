package server

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"arma3modmanager/internal/database"
)

// newModLayout builds a data root that looks like a real one (it has addons/,
// as IDEAL always creates) and a genuine mod folder outside it.
func newModLayout(t *testing.T) (dataRoot, modDir string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dataRoot = filepath.Join(base, "ideal")
	modDir = filepath.Join(base, "localmods", "@ACE")
	for _, d := range []string{
		filepath.Join(dataRoot, "addons"),
		filepath.Join(dataRoot, ".gosteam", "addons"),
		filepath.Join(dataRoot, "servers", "alpha"),
		filepath.Join(dataRoot, "servers", "bravo", "addons"),
		filepath.Join(modDir, "addons"),
	} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"config.json", "arma3mods.db"} {
		if err := os.WriteFile(filepath.Join(dataRoot, f), []byte("secret"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("IDEAL_DATA_DIR", dataRoot)
	return dataRoot, modDir
}

func TestValidateNewCustomModPath(t *testing.T) {
	dataRoot, modDir := newModLayout(t)
	sep := string(filepath.Separator)

	got, err := ValidateNewCustomModPath(modDir + sep)
	if err != nil || got != modDir {
		t.Fatalf("ValidateNewCustomModPath(mod) = %q, %v; want %q", got, err, modDir)
	}
	// A folder that does not exist yet is fine as long as it is somewhere allowed.
	if _, err := ValidateNewCustomModPath(filepath.Join(filepath.Dir(modDir), "@later")); err != nil {
		t.Errorf("a not yet existing mod folder was refused: %v", err)
	}

	volumeRoot := filepath.VolumeName(dataRoot) + sep
	bad := map[string]string{
		"the data root":                dataRoot,
		"the data root via addons/..":  dataRoot + sep + "addons" + sep + "..",
		"the data root via ../ideal":   modDir + sep + ".." + sep + ".." + sep + "ideal",
		"a parent of the data root":    filepath.Dir(dataRoot),
		"another server's folder":      filepath.Join(dataRoot, "servers", "bravo"),
		"a folder inside an instance":  filepath.Join(dataRoot, "servers", "alpha", "x"),
		"the Steam token store":        filepath.Join(dataRoot, ".gosteam"),
		"a drive or filesystem root":   volumeRoot,
		"a relative path":              filepath.Join("localmods", "@ACE"),
		"an empty path":                "   ",
		"a device path":                `\\?\C:\ideal\localmods\@ACE`,
		"a path with .. in the middle": filepath.Dir(modDir) + sep + "x" + sep + ".." + sep + "@ACE",
	}
	for what, path := range bad {
		if cleaned, err := ValidateNewCustomModPath(path); !errors.Is(err, ErrCustomModPath) {
			t.Errorf("%s (%q): got %q, %v; want ErrCustomModPath", what, path, cleaned, err)
		}
	}
}

func TestResolveCustomModPath(t *testing.T) {
	dataRoot, modDir := newModLayout(t)
	sep := string(filepath.Separator)

	got, err := ResolveCustomModPath(modDir + sep)
	if err != nil {
		t.Fatal(err)
	}
	if got.LinkName != "@ace" || got.RealPath != modDir {
		t.Fatalf("ResolveCustomModPath(mod) = %+v, want @ace at %q", got, modDir)
	}

	// Values an older version would have stored are refused where they are used.
	for what, path := range map[string]string{
		"the data root":               dataRoot,
		"the data root via addons/..": dataRoot + sep + "addons" + sep + "..",
		"another server's folder":     filepath.Join(dataRoot, "servers", "bravo"),
		"the Steam token store":       filepath.Join(dataRoot, ".gosteam"),
	} {
		if cm, err := ResolveCustomModPath(path); !errors.Is(err, ErrCustomModPath) {
			t.Errorf("%s (%q): got %+v, %v; want ErrCustomModPath", what, path, cm, err)
		}
	}

	if _, err := ResolveCustomModPath(filepath.Join(filepath.Dir(modDir), "@missing")); err == nil {
		t.Error("a missing folder must not resolve")
	}
	notMod := filepath.Join(filepath.Dir(modDir), "notamod")
	if err := os.MkdirAll(notMod, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveCustomModPath(notMod); err == nil {
		t.Error("a folder without addons/ or mod.cpp must not resolve")
	}
}

func TestResolveCustomModPathFollowsLinksBeforeDeciding(t *testing.T) {
	dataRoot, modDir := newModLayout(t)
	links := filepath.Join(filepath.Dir(modDir), "links")
	if err := os.MkdirAll(links, 0755); err != nil {
		t.Fatal(err)
	}
	toRoot := filepath.Join(links, "@innocent")
	if err := os.Symlink(dataRoot, toRoot); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	if cm, err := ResolveCustomModPath(toRoot); !errors.Is(err, ErrCustomModPath) {
		t.Errorf("a link to the data root resolved to %+v, %v; want ErrCustomModPath", cm, err)
	}
	if _, err := ValidateNewCustomModPath(toRoot); !errors.Is(err, ErrCustomModPath) {
		t.Errorf("a link to the data root was accepted as new input: %v", err)
	}

	// A mod folder that is itself a link keeps its own name and is read through the link.
	toMod := filepath.Join(links, "@Linked")
	if err := os.Symlink(modDir, toMod); err != nil {
		t.Fatal(err)
	}
	cm, err := ResolveCustomModPath(toMod + string(filepath.Separator))
	if err != nil {
		t.Fatal(err)
	}
	if cm.LinkName != "@linked" || cm.RealPath != modDir {
		t.Errorf("linked mod resolved to %+v, want @linked at %q", cm, modDir)
	}
}

// TestCustomModCannotMirrorDataRootIntoInstance is the takeover from the audit:
// a custom path ending in /.. used to make the mirror land in the instance
// folder itself, linking config.json and the database to where the log
// endpoints would serve them.
func TestCustomModCannotMirrorDataRootIntoInstance(t *testing.T) {
	dataRoot, _ := newModLayout(t)
	sep := string(filepath.Separator)
	instance := InstanceDir("alpha")

	for _, path := range []string{
		dataRoot + sep + "addons" + sep + "..",
		dataRoot,
		filepath.Join(dataRoot, "servers", "bravo"),
	} {
		sm := database.ServerMod{CustomPath: path, Enabled: true}
		if link, src, ok := ModLinkNameForServer(0, "alpha", sm); ok {
			t.Errorf("%q was accepted as a mod (link %q, source %q)", path, link, src)
		}
	}
	entries, err := os.ReadDir(instance)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("the instance folder gained entries: %v", names)
	}
}

func TestCustomModMirrorUsesTheResolvedFolder(t *testing.T) {
	_, modDir := newModLayout(t)
	pbo := filepath.Join(modDir, "addons", "Main.pbo")
	if err := os.WriteFile(pbo, []byte("pbo"), 0644); err != nil {
		t.Fatal(err)
	}
	sm := database.ServerMod{CustomPath: modDir, Enabled: true}
	link, src, ok := ModLinkNameForServer(0, "alpha", sm)
	if !ok {
		if runtime.GOOS == "windows" {
			t.Skip("mirroring needs the symlink privilege on Windows")
		}
		t.Fatal("a genuine mod folder was refused")
	}
	if link != "@ace" {
		t.Errorf("link name = %q, want @ace", link)
	}
	if want := filepath.Join(InstanceDir("alpha"), "localmods", "@ace"); src != want {
		t.Errorf("mirror = %q, want %q", src, want)
	}
	if _, err := os.Stat(filepath.Join(src, "addons", "main.pbo")); err != nil {
		t.Errorf("mirror is missing the lowercased file: %v", err)
	}
}
