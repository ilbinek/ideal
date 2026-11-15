package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"arma3modmanager/internal/config"
	"arma3modmanager/internal/database"
)

// The admin password is stored as a PBKDF2-HMAC-SHA256 hash, written as
//
//	pbkdf2-sha256$<iterations>$<salt>$<key>
//
// with salt and key in unpadded base64. The iteration count is stored with the
// hash, so it can be raised later without invalidating existing passwords.
const (
	hashScheme = "pbkdf2-sha256"
	saltLen    = 16
	keyLen     = 32

	// MinPasswordLen is the shortest password that may be set. Passwords of
	// installs from before this rule keep working whatever their length.
	MinPasswordLen = 8
	// maxPasswordLen bounds the work one sign-in attempt can cause.
	maxPasswordLen = 1024
	// maxIterations bounds the work a stored hash can ask for.
	maxIterations = 10_000_000
)

// HashIterations is how many rounds new hashes get: 600,000 is the current
// OWASP figure for this function. It is a variable so that tests, which hash
// many passwords, can lower it; nothing else should change it.
var HashIterations = 600_000

var (
	// ErrPasswordAlreadySet means first-time setup is over: a password exists.
	ErrPasswordAlreadySet = errors.New("an admin password has already been set")
	// ErrWrongPassword means the current password given was not the right one.
	ErrWrongPassword = errors.New("the current password is not correct")
)

// PasswordRuleError says why a new password was refused.
type PasswordRuleError struct{ msg string }

func (e *PasswordRuleError) Error() string { return e.msg }

// ValidateNewPassword checks a password someone wants to set.
func ValidateNewPassword(password string) error {
	switch {
	case len([]rune(password)) < MinPasswordLen:
		return &PasswordRuleError{fmt.Sprintf("The password must be at least %d characters long.", MinPasswordLen)}
	case len(password) > maxPasswordLen:
		return &PasswordRuleError{fmt.Sprintf("The password must be at most %d bytes long.", maxPasswordLen)}
	case strings.TrimSpace(password) == "":
		return &PasswordRuleError{"The password cannot consist of spaces only."}
	case strings.EqualFold(password, "changeme"):
		return &PasswordRuleError{`"changeme" was the password every install shipped with. Choose another.`}
	}
	return nil
}

// HashPassword returns the storable hash of a password.
func HashPassword(password string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, HashIterations, keyLen)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("%s$%d$%s$%s", hashScheme, HashIterations, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// verifyPassword reports whether password matches a stored hash. A hash it
// cannot read matches nothing.
func verifyPassword(stored, password string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != hashScheme {
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < 1 || iterations > maxIterations {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := enc.DecodeString(parts[3])
	if err != nil || len(want) == 0 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iterations, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// PasswordIsSet reports whether an admin password exists. While it does not,
// nobody can sign in with a password and first-time setup is open.
func PasswordIsSet() bool {
	hash, err := database.GetPasswordHash()
	if err != nil {
		// Unknown is treated as set: an error must never open setup to visitors.
		log.Printf("[auth] reading the password hash: %v", err)
		return true
	}
	return hash != ""
}

// ValidatePassword reports whether password is the admin password. With no
// password set, nothing is: an empty stored value is never a match.
func ValidatePassword(password string) bool {
	if password == "" || len(password) > maxPasswordLen {
		return false
	}
	hash, err := database.GetPasswordHash()
	if err != nil || hash == "" {
		return false
	}
	return verifyPassword(hash, password)
}

// SetInitialPassword sets the admin password of an install that has none. It
// fails with ErrPasswordAlreadySet when one exists, also when another request
// set it a moment earlier.
func SetInitialPassword(password string) error {
	if err := ValidateNewPassword(password); err != nil {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	set, err := database.SetPasswordHashIfUnset(hash, time.Now().Unix())
	if err != nil {
		return err
	}
	if !set {
		return ErrPasswordAlreadySet
	}
	log.Printf("[auth] the admin password was set through first-time setup")
	return nil
}

// ChangePassword replaces the admin password, given the current one. Everyone
// else signed in with the old password is signed out; the session with
// keepToken, the one making the change, stays.
func ChangePassword(current, next, keepToken string) error {
	if !ValidatePassword(current) {
		return ErrWrongPassword
	}
	if err := ValidateNewPassword(next); err != nil {
		return err
	}
	hash, err := HashPassword(next)
	if err != nil {
		return err
	}
	if err := database.SetPasswordHash(hash, time.Now().Unix()); err != nil {
		return err
	}
	if err := database.DeletePasswordAdminSessions(keepToken); err != nil {
		log.Printf("[auth] signing out other password sessions: %v", err)
	}
	log.Printf("[auth] the admin password was changed")
	return nil
}

// ResetPassword removes the admin password and signs out everyone who used it,
// which opens first-time setup again. It is for the person at the machine who
// has forgotten the password: see the reset-password command.
func ResetPassword() error {
	if err := database.SetPasswordHash("", 0); err != nil {
		return err
	}
	return database.DeletePasswordAdminSessions("")
}

// MigrateConfigPassword moves a clear-text password from config.json, where
// installs up to 1.0.7 kept it, into the database as a hash. The password keeps
// working; the file is left with a marker in its place. Call once at startup,
// after the config and the database are loaded.
func MigrateConfigPassword() {
	legacy, found := config.LegacyPassword()
	if PasswordIsSet() {
		if found {
			log.Printf("[auth] %s still holds a password; it is ignored. Change the admin password in Settings.", config.Path())
		}
		return
	}
	if !found {
		return
	}
	hash, err := HashPassword(legacy)
	if err != nil {
		log.Printf("[auth] could not hash the password from %s: %v", config.Path(), err)
		return
	}
	set, err := database.SetPasswordHashIfUnset(hash, time.Now().Unix())
	if err != nil || !set {
		log.Printf("[auth] could not store the password from %s: %v", config.Path(), err)
		return
	}
	log.Printf("[auth] moved the admin password from %s into the database; it is now stored as a hash", config.Path())

	// The password is safe in the database now, so take the clear text out of
	// the file. The replacement is random rather than empty: Ideal up to 1.0.7
	// accepts an empty value as the password.
	marker, err := generateToken()
	if err == nil {
		err = config.MarkPasswordMoved(marker)
	}
	if err != nil {
		log.Printf("[auth] WARNING: %s still holds the password in clear text and could not be rewritten: %v", config.Path(), err)
	}
}
