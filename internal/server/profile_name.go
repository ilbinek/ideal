package server

import (
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"arma3modmanager/internal/database"
)

// DefaultProfileName is used when a server has no profile name of its own.
const DefaultProfileName = "Server"

// maxProfileNameLen caps names chosen from now on. Stored names are not held to it.
const maxProfileNameLen = 64

// ErrInvalidProfileName marks a profile name that must not be used. A profile
// name becomes a folder under servers/<slug>/profiles and the game's -name=
// argument, so one that can leave that folder is refused wherever it is read.
var ErrInvalidProfileName = errors.New("invalid profile name")

// reservedProfileNames are folders IDEAL and BattlEye keep directly under
// profiles/. A profile of the same name would make the profile editor open them.
var reservedProfileNames = map[string]bool{
	"home":     true,
	"users":    true,
	"battleye": true,
}

func invalidProfileName(reason string) error {
	return fmt.Errorf("%w: %s", ErrInvalidProfileName, reason)
}

// SafeProfileName returns the profile name to use for a stored value: trimmed,
// with the default for an empty one. It fails when the name could reach outside
// the profile folder. Every place that turns a stored name into a path or a
// launch argument goes through it.
func SafeProfileName(profileName string) (string, error) {
	name := strings.TrimSpace(profileName)
	if name == "" {
		return DefaultProfileName, nil
	}
	if !utf8.ValidString(name) {
		return "", invalidProfileName("it is not valid text")
	}
	if strings.ContainsAny(name, `/\`) {
		return "", invalidProfileName("it must not contain a slash")
	}
	if strings.ContainsAny(name, `<>:"|?*`) {
		return "", invalidProfileName(`it must not contain any of < > : " | ? *`)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", invalidProfileName("it must not contain control characters")
		}
	}
	if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") {
		return "", invalidProfileName("it must not start or end with a dot")
	}
	// Catches what is left: device names such as NUL or COM1 on Windows.
	if !filepath.IsLocal(name) {
		return "", invalidProfileName("it is not usable as a folder name")
	}
	return name, nil
}

// ValidateNewProfileName checks a name that is being set or changed. On top of
// the safety rule it applies two rules that stored names are not held to.
func ValidateNewProfileName(profileName string) error {
	name, err := SafeProfileName(profileName)
	if err != nil {
		return err
	}
	if utf8.RuneCountInString(name) > maxProfileNameLen {
		return invalidProfileName(fmt.Sprintf("it is longer than %d characters", maxProfileNameLen))
	}
	if reservedProfileNames[strings.ToLower(name)] {
		return invalidProfileName(fmt.Sprintf("%q is reserved", name))
	}
	return nil
}

// ValidateProfileNameChange checks the profile name sent with a server update.
// An unchanged name only has to be safe, so servers named before the stricter
// rules existed can still be saved.
func ValidateProfileNameChange(stored, requested string) error {
	if strings.TrimSpace(stored) == strings.TrimSpace(requested) {
		_, err := SafeProfileName(requested)
		return err
	}
	return ValidateNewProfileName(requested)
}

// warnUnsafeProfileNames logs every server whose stored profile name is refused,
// so an operator learns at start-up why that server will not provision or start.
func warnUnsafeProfileNames() {
	servers, err := database.GetServers()
	if err != nil {
		return
	}
	for _, srv := range servers {
		if _, err := SafeProfileName(srv.ProfileName); err != nil {
			log.Printf("[SERVER] server %q (id %d) has profile name %q, which is no longer accepted (%v). It will not provision or start until the profile name is changed in its settings.",
				srv.Name, srv.ID, srv.ProfileName, err)
		}
	}
}
