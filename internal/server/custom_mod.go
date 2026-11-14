package server

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"arma3modmanager/internal/utils"
)

// ErrCustomModPath marks a custom mod path that IDEAL refuses to use.
var ErrCustomModPath = errors.New("custom mod path not allowed")

func customModPathError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrCustomModPath, fmt.Sprintf(format, args...))
}

// CustomMod is a custom mod folder that passed every check.
type CustomMod struct {
	// LinkName is the lowercased folder name, used for the localmods mirror and
	// the link under mods/ or servermods/.
	LinkName string
	// RealPath is the folder with links resolved. Everything that reads the mod
	// (mirror, keys, signatures, Docker mounts) reads this path.
	RealPath string
}

// isDevicePath reports Windows device and verbatim prefixes (\\?\ and \\.\).
// Path comparison does not work on them, so they are refused outright.
func isDevicePath(path string) bool {
	p := strings.ReplaceAll(path, "/", `\`)
	return strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\.\`) || strings.HasPrefix(p, `\??\`)
}

// hasDotDotElement reports a ".." path element. Backslash separates elements
// only on Windows; elsewhere it is an ordinary character in a name.
func hasDotDotElement(path string) bool {
	seps := "/"
	if runtime.GOOS == "windows" {
		seps = `/\`
	}
	for _, el := range strings.FieldsFunc(path, func(r rune) bool { return strings.ContainsRune(seps, r) }) {
		if el == ".." {
			return true
		}
	}
	return false
}

// cleanCustomModPath checks the shape of a custom mod path and returns it
// absolute and cleaned. newInput is true for a path that is being entered now:
// it must be absolute and free of ".." elements. A path already stored may be
// relative or contain "..", as older versions accepted both; it is cleaned and
// then held to the same rules as any other.
func cleanCustomModPath(path string, newInput bool) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", customModPathError("the path is empty")
	}
	if strings.ContainsRune(path, 0) {
		return "", customModPathError("the path contains a NUL character")
	}
	if isDevicePath(path) {
		return "", customModPathError(`paths starting with \\?\ or \\.\ are not accepted`)
	}
	if newInput {
		if !filepath.IsAbs(path) {
			return "", customModPathError("enter the full path of the mod folder")
		}
		if hasDotDotElement(path) {
			return "", customModPathError(`the path must not contain ".."`)
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", customModPathError("the path cannot be resolved")
	}
	cleaned := filepath.Clean(abs)
	if filepath.Dir(cleaned) == cleaned {
		return "", customModPathError("a drive or share root cannot be a mod folder")
	}
	if _, err := customModLinkName(cleaned); err != nil {
		return "", err
	}
	return cleaned, nil
}

// customModLinkName returns the lowercased last element of a cleaned path and
// refuses anything that is not a plain folder name.
func customModLinkName(cleaned string) (string, error) {
	name := strings.ToLower(filepath.Base(cleaned))
	if name == "." || name == ".." || strings.ContainsAny(name, `/\:`) || !filepath.IsLocal(name) {
		return "", customModPathError("the path must end in the mod folder's name")
	}
	return name, nil
}

// resolvedDataRoot returns the data root as an absolute path with links resolved,
// so it can be compared with a resolved mod path.
func resolvedDataRoot() string {
	root := utils.DataRoot()
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	return filepath.Clean(root)
}

func sameFile(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}

// isOrContains reports whether dir is target or one of its parents. It compares
// by path and by file identity, so a Windows short name, a junction or a
// differently spelled link to the same folder is still recognised.
func isOrContains(dir, target string) bool {
	if utils.PathWithin(dir, target) {
		return true
	}
	for d := target; ; d = filepath.Dir(d) {
		if sameFile(dir, d) {
			return true
		}
		if filepath.Dir(d) == d {
			return false
		}
	}
}

// checkCustomModPolicy refuses folders that must never be mirrored into a
// server: IDEAL's data root or anything above it (which would link config.json
// and the database into the instance), other instances, and the Steam token store.
func checkCustomModPolicy(path string) error {
	root := resolvedDataRoot()
	if isOrContains(path, root) {
		return customModPathError("IDEAL's own data folder, or a folder that contains it, cannot be used as a mod")
	}
	for _, sub := range []string{"servers", ".gosteam"} {
		if isOrContains(filepath.Join(root, sub), path) {
			return customModPathError("a folder inside IDEAL's %s folder cannot be used as a mod", sub)
		}
	}
	return nil
}

// ValidateNewCustomModPath checks a custom mod path a full admin is entering
// and returns the cleaned absolute path to store. The folder does not have to
// exist yet; if it does, the place it really points to is checked as well.
func ValidateNewCustomModPath(path string) (string, error) {
	cleaned, err := cleanCustomModPath(path, true)
	if err != nil {
		return "", err
	}
	if err := checkCustomModPolicy(cleaned); err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(cleaned); err == nil {
		if err := checkCustomModPolicy(real); err != nil {
			return "", err
		}
	}
	return cleaned, nil
}

// ResolveCustomModPath checks a stored custom mod path and returns what to use
// in its place. Every reader of a stored path calls it, so a path that was
// stored before these checks existed, or edited in the database, is refused at
// the point of use.
func ResolveCustomModPath(stored string) (CustomMod, error) {
	cleaned, err := cleanCustomModPath(stored, false)
	if err != nil {
		return CustomMod{}, err
	}
	linkName, err := customModLinkName(cleaned)
	if err != nil {
		return CustomMod{}, err
	}
	if err := checkCustomModPolicy(cleaned); err != nil {
		return CustomMod{}, err
	}
	real, err := filepath.EvalSymlinks(cleaned)
	if err != nil {
		return CustomMod{}, fmt.Errorf("path does not exist: %s", cleaned)
	}
	if err := checkCustomModPolicy(real); err != nil {
		return CustomMod{}, err
	}
	info, err := os.Stat(real)
	if err != nil {
		return CustomMod{}, fmt.Errorf("path does not exist: %s", cleaned)
	}
	if !info.IsDir() {
		return CustomMod{}, fmt.Errorf("path is not a directory")
	}
	if !utils.LooksLikeArmaMod(real) {
		return CustomMod{}, fmt.Errorf("path does not look like an Arma mod (missing mod.cpp or addons/)")
	}
	return CustomMod{LinkName: linkName, RealPath: real}, nil
}

// ValidateCustomModPath checks that a stored path is allowed and looks like an
// Arma mod folder.
func ValidateCustomModPath(path string) error {
	_, err := ResolveCustomModPath(path)
	return err
}
