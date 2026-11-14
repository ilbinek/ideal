package server

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unsafeProfileNames must never be turned into a path or a launch argument.
var unsafeProfileNames = []string{
	"..",
	".",
	"../../bravo",
	"../../../bravo/profiles/BattlEye",
	"a/../../b",
	`a\..\b`,
	`..\..\bravo`,
	"/etc",
	`C:\Windows`,
	"a/b",
	"name:stream",
	"what?",
	"star*",
	".hidden",
	"trailing.",
	"tab\tname",
	"nul\x00byte",
}

func TestSafeProfileNameRejectsUnsafeNames(t *testing.T) {
	for _, name := range unsafeProfileNames {
		if got, err := SafeProfileName(name); !errors.Is(err, ErrInvalidProfileName) {
			t.Errorf("SafeProfileName(%q) = %q, %v; want ErrInvalidProfileName", name, got, err)
		}
	}
}

func TestSafeProfileNameKeepsExistingStyles(t *testing.T) {
	tests := map[string]string{
		"":                       "Server",
		"   ":                    "Server",
		"Server":                 "Server",
		"tbd_public":             "tbd_public",
		"  padded  ":             "padded",
		"[EU] Server #1":         "[EU] Server #1",
		"Server (2)":             "Server (2)",
		"Veřejný server":         "Veřejný server",
		"a..b":                   "a..b",
		"home":                   "home",
		strings.Repeat("x", 100): strings.Repeat("x", 100),
	}
	for in, want := range tests {
		got, err := SafeProfileName(in)
		if err != nil || got != want {
			t.Errorf("SafeProfileName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestValidateNewProfileName(t *testing.T) {
	for _, ok := range []string{"", "Server", "[EU] Server #1", strings.Repeat("x", 64)} {
		if err := ValidateNewProfileName(ok); err != nil {
			t.Errorf("ValidateNewProfileName(%q) = %v, want nil", ok, err)
		}
	}
	bad := append([]string{"home", "Users", "BattlEye", strings.Repeat("x", 65)}, unsafeProfileNames...)
	for _, name := range bad {
		if err := ValidateNewProfileName(name); !errors.Is(err, ErrInvalidProfileName) {
			t.Errorf("ValidateNewProfileName(%q) = %v, want ErrInvalidProfileName", name, err)
		}
	}
}

func TestValidateProfileNameChange(t *testing.T) {
	long := strings.Repeat("x", 100)
	// Names stored before the stricter rules can be saved again unchanged.
	for _, name := range []string{long, "home", "BattlEye"} {
		if err := ValidateProfileNameChange(name, name); err != nil {
			t.Errorf("unchanged %q: %v", name, err)
		}
	}
	// A changed name gets the full rule.
	if err := ValidateProfileNameChange("Server", "home"); err == nil {
		t.Error("changing to a reserved name must fail")
	}
	if err := ValidateProfileNameChange("Server", long); err == nil {
		t.Error("changing to an over-long name must fail")
	}
	// An unsafe stored name stays refused even when sent back unchanged.
	if err := ValidateProfileNameChange("../../bravo", "../../bravo"); err == nil {
		t.Error("an unsafe name must be refused even when unchanged")
	}
}

// TestProfileFilesStayInsideInstance plants another server's files where a
// traversing profile name would find them, then checks nothing is listed, read,
// written or created outside the caller's own instance.
func TestProfileFilesStayInsideInstance(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("IDEAL_DATA_DIR", dir)

	bravo := InstanceDir("bravo")
	bravoBE := filepath.Join(bravo, "profiles", "BattlEye")
	if err := os.MkdirAll(bravoBE, 0755); err != nil {
		t.Fatal(err)
	}
	secretCfg := filepath.Join(bravo, "server.cfg")
	if err := os.WriteFile(secretCfg, []byte(`passwordAdmin = "bravo-secret";`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bravoBE, "beserver_x64.cfg"), []byte("RConPassword bravo-rcon"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(InstanceDir("alpha"), "profiles"), 0755); err != nil {
		t.Fatal(err)
	}

	for _, name := range unsafeProfileNames {
		if files, err := ListProfileFiles("alpha", name); err == nil {
			t.Errorf("ListProfileFiles(%q) listed %v, want an error", name, files)
		}
		for _, file := range []string{"server.cfg", "beserver_x64.cfg"} {
			if content, err := ReadProfileFile("alpha", name, file); err == nil {
				t.Errorf("ReadProfileFile(%q, %q) returned %q, want an error", name, file, content)
			}
			if err := WriteProfileFile("alpha", name, file, "overwritten"); err == nil {
				t.Errorf("WriteProfileFile(%q, %q) succeeded, want an error", name, file)
			}
		}
	}

	got, err := os.ReadFile(secretCfg)
	if err != nil || !strings.Contains(string(got), "bravo-secret") {
		t.Fatalf("another server's server.cfg was changed: %q, %v", got, err)
	}
	// Nothing may have been created beside the two instances or above the data folder.
	entries, err := os.ReadDir(filepath.Join(dir, "servers"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "alpha" && e.Name() != "bravo" {
			t.Errorf("unexpected entry %q created under servers/", e.Name())
		}
	}
	top, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(top) != 1 || top[0].Name() != "servers" {
		t.Errorf("unexpected entries in the data folder: %v", top)
	}
}

func TestProfileFilesStillWorkForOrdinaryNames(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("IDEAL_DATA_DIR", dir)
	name := "[EU] Server #1"
	if err := WriteProfileFile("alpha", name, "Arma3.cfg", "language"); err != nil {
		t.Fatal(err)
	}
	got, err := ReadProfileFile("alpha", name, "Arma3.cfg")
	if err != nil || got != "language" {
		t.Fatalf("ReadProfileFile() = %q, %v", got, err)
	}
	want := filepath.Join(InstanceDir("alpha"), "profiles", "home", name, "Arma3.cfg")
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("file not written where expected: %v", err)
	}
}
