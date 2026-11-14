package utils

import (
	"path/filepath"
	"runtime"
	"strings"
)

// relWithin returns path relative to root when path is root or lies below it.
// The comparison is lexical: both sides are made absolute and cleaned, and no
// link is resolved. Callers that must not be fooled by links resolve them first.
func relWithin(root, path string) (string, bool) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	if runtime.GOOS == "windows" {
		absRoot = strings.ToLower(absRoot)
		absPath = strings.ToLower(absPath)
	}
	rel, err := filepath.Rel(absRoot, absPath)
	if err != nil {
		return "", false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return rel, true
}

// PathWithin reports whether path is root itself or lies below it.
func PathWithin(root, path string) bool {
	_, ok := relWithin(root, path)
	return ok
}

// resolveDeepestExisting resolves the links in the part of path that exists and
// re-attaches the rest, so a path that is still to be created can be compared.
func resolveDeepestExisting(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	rest := ""
	for cur := abs; ; cur = filepath.Dir(cur) {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		rest = filepath.Join(filepath.Base(cur), rest)
	}
}

// ResolvedPathWithin is PathWithin after resolving links on both sides. Use it
// when the folder below root may contain links that lead elsewhere.
func ResolvedPathWithin(root, path string) bool {
	if !PathWithin(root, path) {
		return false
	}
	return PathWithin(resolveDeepestExisting(root), resolveDeepestExisting(path))
}

// PathStrictlyWithin reports whether path lies below root and is not root itself.
func PathStrictlyWithin(root, path string) bool {
	rel, ok := relWithin(root, path)
	return ok && rel != "."
}
