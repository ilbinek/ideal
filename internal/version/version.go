// Package version holds the release version of the running binary.
package version

import (
	"fmt"
	"strconv"
	"strings"
)

// Version is stamped in by a release build:
//
//	go build -ldflags "-X arma3modmanager/internal/version.Version=v1.2.3"
//
// Every other build keeps "dev", which is never compared against releases.
var Version = "dev"

// Number is a release version as major, minor, patch.
type Number [3]int

// Parse reads a release version such as "v1.2.3" or "1.2.3". Anything else,
// including pre-release suffixes like "v1.2.3-rc1", is not a release version.
func Parse(s string) (Number, bool) {
	var n Number
	parts := strings.Split(strings.TrimPrefix(s, "v"), ".")
	if len(parts) != len(n) {
		return Number{}, false
	}
	for i, part := range parts {
		// Digits only: Atoi alone would also take "+1" and "-1".
		if part == "" || len(part) > 9 || strings.Trim(part, "0123456789") != "" {
			return Number{}, false
		}
		v, err := strconv.Atoi(part)
		if err != nil {
			return Number{}, false
		}
		n[i] = v
	}
	return n, true
}

// Compare returns -1, 0 or 1 when a is older than, equal to or newer than b.
func Compare(a, b Number) int {
	for i := range a {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	return 0
}

// String formats the version the way release tags are written, e.g. "v1.2.3".
func (n Number) String() string {
	return fmt.Sprintf("v%d.%d.%d", n[0], n[1], n[2])
}

// IsRelease reports whether this binary was built from a release tag.
func IsRelease() bool {
	_, ok := Parse(Version)
	return ok
}
