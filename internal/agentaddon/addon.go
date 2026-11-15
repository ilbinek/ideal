// Package agentaddon carries the server add-on inside Ideal's own binary and
// puts it into a server's folder: the script half, packed into a PBO on the
// spot, and the extension library the scripts talk through.
//
// The library is native code and is built separately, for each system, before
// Ideal is (see the Taskfile's agent:ext and the release workflow). It is
// picked up from dist/<os>/ at build time. A build made without it still
// works; it only has no add-on to give its servers, and says so.
package agentaddon

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"arma3modmanager/agent/sqf"
)

//go:embed all:dist
var dist embed.FS

const (
	// ModDir is the add-on's folder inside a server's folder, and what goes
	// into -serverMod.
	ModDir = "ideal_agent"
	// prefix is where the game mounts the PBO's files.
	prefix  = "ideal_agent"
	pboName = "ideal_agent.pbo"
)

// modCpp names the add-on in the server's own listing of what it loaded.
const modCpp = "name = \"IDEAL server agent\";\nauthor = \"IDEAL\";\ndescription = \"Lets Ideal see and talk to this server. Server-side only.\";\n"

// LibraryName is the file name the game looks for on a 64-bit server of the
// given operating system.
func LibraryName(goos string) string {
	if goos == "windows" {
		return "ideal_agent_x64.dll"
	}
	return "ideal_agent_x64.so"
}

// library returns the extension library built into this binary for the system
// it runs on. The game server is a 64-bit x86 program on both systems, so a
// build of Ideal for another processor has none.
func library() (name string, data []byte, ok bool) {
	if runtime.GOARCH != "amd64" {
		return "", nil, false
	}
	name = LibraryName(runtime.GOOS)
	data, err := dist.ReadFile(path.Join("dist", runtime.GOOS, name))
	if err != nil || len(data) == 0 {
		return name, nil, false
	}
	return name, data, true
}

// Available reports whether this build of Ideal carries the add-on for the
// system it runs on.
func Available() bool {
	_, _, ok := library()
	return ok
}

// WhyUnavailable says, for the admin, why Available is false.
func WhyUnavailable() string {
	switch {
	case Available():
		return ""
	case runtime.GOARCH != "amd64":
		return "the server add-on exists for 64-bit x86 systems only"
	default:
		return "this build of Ideal was made without the server add-on's library"
	}
}

// BuildPBO packs the add-on's scripts.
func BuildPBO() ([]byte, error) {
	var files []pboFile
	err := fs.WalkDir(sqf.Files, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(sqf.Files, p)
		if err != nil {
			return err
		}
		files = append(files, pboFile{Name: strings.ReplaceAll(p, "/", `\`), Data: data})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return writePBO(prefix, files)
}

// ErrUnavailable is returned by Install when this build has no library.
var ErrUnavailable = errors.New("the server add-on is not part of this build")

// Install puts the add-on into dir, which is <server folder>/ideal_agent, and
// reports whether anything had to be written. Files that are already as they
// should be are left alone, so a server that is running, and has the library
// open, is not disturbed by a provision that changes nothing.
//
// The server process can write to its own folder. Whatever it left where the
// add-on belongs is replaced, never followed: a link there would otherwise
// have Ideal write the library to wherever the link points.
func Install(dir string) (changed bool, err error) {
	libName, lib, ok := library()
	if !ok {
		return false, ErrUnavailable
	}
	pbo, err := BuildPBO()
	if err != nil {
		return false, fmt.Errorf("pack the add-on: %w", err)
	}

	addons := filepath.Join(dir, "addons")
	for _, d := range []string{dir, addons} {
		if err := realDir(d); err != nil {
			return false, err
		}
	}
	for _, f := range []struct {
		path string
		data []byte
		mode os.FileMode
	}{
		{filepath.Join(addons, pboName), pbo, 0o644},
		{filepath.Join(dir, libName), lib, 0o755},
		{filepath.Join(dir, "mod.cpp"), []byte(modCpp), 0o644},
	} {
		wrote, err := putFile(f.path, f.data, f.mode)
		if err != nil {
			return changed, err
		}
		changed = changed || wrote
	}
	return changed, nil
}

// realDir makes sure path is a directory of its own: it is created when
// missing, and a link or file in its place is removed first.
func realDir(path string) error {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return os.Mkdir(path, 0o755)
	case err != nil:
		return err
	case info.IsDir() && info.Mode()&os.ModeSymlink == 0:
		return nil
	}
	// Remove takes a link away without touching what it points at.
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("%s is in the way and could not be removed: %w", path, err)
	}
	return os.Mkdir(path, 0o755)
}

// putFile makes path hold data. It writes a new file beside it and renames it
// into place, which replaces a link instead of writing through it, and never
// leaves a half-written file under the final name.
func putFile(path string, data []byte, mode os.FileMode) (wrote bool, err error) {
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() == int64(len(data)) {
		if have, err := os.ReadFile(path); err == nil && bytes.Equal(have, data) {
			return false, nil
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ideal-*")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return false, err
	}
	// A directory under the file's name cannot be renamed over.
	if info, err := os.Lstat(path); err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
		if err := os.RemoveAll(path); err != nil {
			return false, err
		}
	}
	if err := os.Rename(tmpName, path); err != nil {
		return false, fmt.Errorf("put %s in place: %w", filepath.Base(path), err)
	}
	return true, nil
}
