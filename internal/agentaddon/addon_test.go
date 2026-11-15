package agentaddon

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestPBOLayout(t *testing.T) {
	data, err := writePBO("my_prefix", []pboFile{
		{Name: `functions\fn_b.sqf`, Data: []byte("bbb")},
		{Name: "config.cpp", Data: []byte("class CfgPatches {};")},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Byte for byte, as the format is documented.
	var want bytes.Buffer
	le := func(vs ...uint32) {
		for _, v := range vs {
			_ = binary.Write(&want, binary.LittleEndian, v)
		}
	}
	want.WriteString("\x00")
	le(0x56657273, 0, 0, 0, 0)
	want.WriteString("prefix\x00my_prefix\x00\x00")
	want.WriteString("config.cpp\x00")
	le(0, 20, 0, 0, 20)
	want.WriteString("functions\\fn_b.sqf\x00")
	le(0, 3, 0, 0, 3)
	want.WriteString("\x00")
	le(0, 0, 0, 0, 0)
	want.WriteString("class CfgPatches {};")
	want.WriteString("bbb")
	sum := sha1.Sum(want.Bytes())
	want.WriteByte(0)
	want.Write(sum[:])
	if !bytes.Equal(data, want.Bytes()) {
		t.Fatalf("PBO bytes differ from the documented layout:\n got %q\nwant %q", data, want.Bytes())
	}
	// The packing word reads "Vers" as the tools that inspect PBOs show it.
	if string(data[1:5]) != "sreV" {
		t.Errorf("packing word bytes: %q", data[1:5])
	}

	props, files, err := readPBO(data)
	if err != nil {
		t.Fatal(err)
	}
	if props["prefix"] != "my_prefix" || len(files) != 2 || files[0].Name != "config.cpp" || string(files[1].Data) != "bbb" {
		t.Errorf("read back: %v %+v", props, files)
	}

	// A damaged archive is noticed.
	data[len(data)-30] ^= 0xff
	if _, _, err := readPBO(data); err == nil {
		t.Error("a flipped byte went unnoticed")
	}
	for _, bad := range []pboFile{{Name: ""}, {Name: "a/b.sqf"}, {Name: "CONFIG.CPP"}} {
		if _, err := writePBO("p", []pboFile{{Name: "config.cpp"}, bad}); err == nil {
			t.Errorf("file name %q was accepted", bad.Name)
		}
	}
}

func TestBuildPBOHoldsTheAddon(t *testing.T) {
	data, err := BuildPBO()
	if err != nil {
		t.Fatal(err)
	}
	again, _ := BuildPBO()
	if !bytes.Equal(data, again) {
		t.Error("two builds of the same add-on differ")
	}
	props, files, err := readPBO(data)
	if err != nil {
		t.Fatal(err)
	}
	if props["prefix"] != "ideal_agent" {
		t.Errorf("prefix: %q", props["prefix"])
	}
	byName := map[string]string{}
	for _, f := range files {
		byName[f.Name] = string(f.Data)
	}
	cfg := byName["config.cpp"]
	if !strings.Contains(cfg, "class CfgPatches") || !strings.Contains(cfg, `file = "\ideal_agent\functions"`) {
		t.Errorf("config.cpp is missing or not the add-on's:\n%s", cfg)
	}
	// Every function the config declares has its file, under the name the
	// game derives from the class name, and every file is declared: a
	// function without its file stops the server at start-up with an error.
	functions := cfg[strings.Index(cfg, "class CfgFunctions"):]
	functions = functions[strings.Index(functions, `file = "\ideal_agent\functions"`):]
	declared := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s*class (\w+)\s*(?:\{\};|\{\s*$)`).FindAllStringSubmatch(functions, -1) {
		declared[`functions\fn_`+m[1]+`.sqf`] = true
	}
	if len(declared) < 7 {
		t.Fatalf("only found these declarations: %v", declared)
	}
	for name := range declared {
		if _, ok := byName[name]; !ok {
			t.Errorf("%s is declared in config.cpp but not in the PBO: %v", name, keys(byName))
		}
	}
	for name, content := range byName {
		if strings.HasPrefix(name, `functions\`) {
			if !declared[name] {
				t.Errorf("%s is in the PBO but not declared in config.cpp", name)
			}
			// Functions call each other by their full names.
			for _, m := range regexp.MustCompile(`ideal_agent_fnc_(\w+)`).FindAllStringSubmatch(content, -1) {
				if !declared[`functions\fn_`+m[1]+`.sqf`] {
					t.Errorf("%s calls ideal_agent_fnc_%s, which is not declared", name, m[1])
				}
			}
		}
	}
	for name, content := range byName {
		if strings.Contains(content, "\r") {
			t.Errorf("%s has Windows line endings; the add-on must be the same bytes on every checkout", name)
		}
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestLibraryNames(t *testing.T) {
	if LibraryName("windows") != "ideal_agent_x64.dll" || LibraryName("linux") != "ideal_agent_x64.so" {
		t.Error("the game looks for ideal_agent_x64.dll and ideal_agent_x64.so")
	}
}

func TestInstall(t *testing.T) {
	if !Available() {
		// A build without the library: installing says so and writes nothing.
		dir := filepath.Join(t.TempDir(), ModDir)
		if _, err := Install(dir); err != ErrUnavailable {
			t.Fatalf("Install without a library: %v", err)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Error("Install without a library created the folder")
		}
		if WhyUnavailable() == "" {
			t.Error("no reason given")
		}
		t.Skip("the extension library is not built into this test binary; the rest needs it")
	}

	root := t.TempDir()
	dir := filepath.Join(root, ModDir)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	changed, err := Install(dir)
	if err != nil || !changed {
		t.Fatalf("first install: changed=%v, %v", changed, err)
	}
	lib := filepath.Join(dir, LibraryName(runtime.GOOS))
	pbo := filepath.Join(dir, "addons", "ideal_agent.pbo")
	for _, p := range []string{lib, pbo, filepath.Join(dir, "mod.cpp")} {
		if info, err := os.Stat(p); err != nil || info.Size() == 0 {
			t.Errorf("%s: %v", p, err)
		}
	}
	if data, _ := os.ReadFile(pbo); len(data) > 0 {
		if _, _, err := readPBO(data); err != nil {
			t.Errorf("the installed PBO does not read back: %v", err)
		}
	}

	// Nothing to do the second time: a running server's files are not touched.
	before, _ := os.Stat(lib)
	if changed, err := Install(dir); err != nil || changed {
		t.Errorf("second install: changed=%v, %v", changed, err)
	}
	if after, _ := os.Stat(lib); !after.ModTime().Equal(before.ModTime()) {
		t.Error("an unchanged library was rewritten")
	}

	// A damaged file is put right.
	if err := os.WriteFile(pbo, []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, err := Install(dir); err != nil || !changed {
		t.Errorf("repairing install: changed=%v, %v", changed, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "addons", ".ideal-*")); len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

// The server process can write to its own folder. If it puts links where the
// add-on goes, Ideal must replace them, not write through them.
func TestInstallDoesNotFollowLinks(t *testing.T) {
	if !Available() {
		t.Skip("the extension library is not built into this test binary")
	}
	root := t.TempDir()
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(outside, "important.txt")
	if err := os.WriteFile(victim, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, ModDir)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// addons -> a folder elsewhere; the library's name -> a file elsewhere.
	if err := os.Symlink(outside, filepath.Join(dir, "addons")); err != nil {
		t.Skipf("this account may not create symbolic links: %v", err)
	}
	if err := os.Symlink(victim, filepath.Join(dir, LibraryName(runtime.GOOS))); err != nil {
		t.Fatal(err)
	}

	if _, err := Install(dir); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(victim); string(data) != "keep me" {
		t.Errorf("the file the link pointed at was overwritten: %q", data)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 1 {
		t.Errorf("files were written into the folder the link pointed at: %v", entries)
	}
	for _, p := range []string{filepath.Join(dir, "addons"), filepath.Join(dir, LibraryName(runtime.GOOS))} {
		if info, err := os.Lstat(p); err != nil || info.Mode()&os.ModeSymlink != 0 {
			t.Errorf("%s is still a link", p)
		}
	}
}
