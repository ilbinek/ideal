package workshop

import (
	"regexp"
	"strconv"
	"strings"
)

// ArmaAppID is Arma 3's Steam application id. A Workshop item made for another
// game is not a mod for it.
const ArmaAppID = 107410

// CanonicalID returns a Workshop id in the one form Ideal stores and uses in
// paths: decimal digits, no sign, no leading zeros. Anything else is refused.
//
// The id ends up as a folder name under mods/ and addons/ and as an argument to
// the download tools, so it must never be taken as sent.
func CanonicalID(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 20 {
		return "", false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil || n == 0 {
		return "", false
	}
	return strconv.FormatUint(n, 10), true
}

// IsCanonicalID reports whether s is already in the stored form.
func IsCanonicalID(s string) bool {
	id, ok := CanonicalID(s)
	return ok && id == s
}

var (
	idInURL     = regexp.MustCompile(`[?&]id=(\d+)`)
	idSeparator = regexp.MustCompile(`[\s,;|]+`)
)

// maxRejectedShown bounds how many unusable entries ParseIDs reports back.
const maxRejectedShown = 20

// ParseIDs pulls Workshop ids out of pasted text: bare ids and Workshop links,
// separated by blanks, new lines, commas or semicolons. Each id is returned
// once, in the order first seen. rejected lists entries that are neither (cut
// to a few, each shortened), and rejectedCount says how many there were.
func ParseIDs(text string) (ids []string, rejected []string, rejectedCount int) {
	seen := make(map[string]bool)
	for _, token := range idSeparator.Split(text, -1) {
		token = strings.Trim(token, "\"'<>()[]{}")
		if token == "" {
			continue
		}
		raw := token
		if m := idInURL.FindStringSubmatch(token); m != nil {
			raw = m[1]
		}
		id, ok := CanonicalID(raw)
		if !ok {
			rejectedCount++
			if len(rejected) < maxRejectedShown {
				if len(token) > 60 {
					token = token[:60] + "…"
				}
				rejected = append(rejected, token)
			}
			continue
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, rejected, rejectedCount
}
