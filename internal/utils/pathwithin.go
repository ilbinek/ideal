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

// PathStrictlyWithin reports whether path lies below root and is not root itself.
func PathStrictlyWithin(root, path string) bool {
	rel, ok := relWithin(root, path)
	return ok && rel != "."
}
