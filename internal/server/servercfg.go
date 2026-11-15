package server

import (
	"crypto/rand"
	"fmt"
	"regexp"
	"strings"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/problems"
)

// Reading and changing single settings of a server.cfg without disturbing the
// rest of it: the file is the admin's, comments and all.

// passwordAlphabet leaves out characters that are easily mistaken for one
// another when read off a screen, and everything that means something to the
// config parser or a shell.
const passwordAlphabet = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// randomPassword returns a password of n characters from passwordAlphabet.
func randomPassword(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(fmt.Sprintf("no randomness available: %v", err))
	}
	for i, b := range buf {
		// 256 is not a multiple of the alphabet's length; the slight unevenness
		// costs a fraction of a bit over the whole password.
		buf[i] = passwordAlphabet[int(b)%len(passwordAlphabet)]
	}
	return string(buf)
}

// cfgEscape writes a value for a quoted config string, where a double quote
// is written twice.
func cfgEscape(value string) string {
	return strings.ReplaceAll(value, `"`, `""`)
}

func cfgAssignment(key string) *regexp.Regexp {
	return regexp.MustCompile(`(?im)^([ \t]*` + regexp.QuoteMeta(key) + `[ \t]*=[ \t]*)"((?:[^"\n]|"")*)"([ \t]*;)`)
}

// cfgString reads key = "value"; from a config. found is false when the file
// has no such line (a commented-out one does not count).
func cfgString(content, key string) (value string, found bool) {
	m := cfgAssignment(key).FindStringSubmatch(content)
	if m == nil {
		return "", false
	}
	return strings.ReplaceAll(m[2], `""`, `"`), true
}

// setCfgString makes the config say key = "value";. An existing line is
// changed in place; otherwise one is added at the end.
func setCfgString(content, key, value string) string {
	re := cfgAssignment(key)
	if loc := re.FindStringSubmatchIndex(content); loc != nil {
		// Only the first such line: the engine reads the first, too.
		return content[:loc[4]] + cfgEscape(value) + content[loc[5]:]
	}
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return content + fmt.Sprintf("%s = \"%s\";\n", key, cfgEscape(value))
}

// defaultAdminPassword is what every server.cfg written by earlier versions
// of Ideal carried as passwordAdmin.
const defaultAdminPassword = "admin123"

// HasDefaultAdminPassword reports whether a server's config still has the
// admin password every older install shared. Anyone who knows it can log in
// as admin in the game and run commands on the server.
func HasDefaultAdminPassword(slug string) bool {
	content, err := ReadConfigFile(slug, "server.cfg")
	if err != nil {
		return false
	}
	value, found := cfgString(content, "passwordAdmin")
	return found && value == defaultAdminPassword
}

// CheckAdminPassword puts a warning into the problems inbox while a server's
// config has the shared default admin password, and takes it out once it has
// not. Call it when Ideal starts and whenever the config was written.
func CheckAdminPassword(srv *database.Server) {
	if !HasDefaultAdminPassword(srv.Slug) {
		problems.Resolve(problems.KindWeakAdminPassword, problems.SubjectServer, srv.ID)
		return
	}
	problems.RaiseOnce(problems.Report{
		Kind:        problems.KindWeakAdminPassword,
		Severity:    problems.SeverityWarning,
		SubjectType: problems.SubjectServer,
		SubjectID:   srv.ID,
		SubjectName: srv.Name,
		// Not for Discord: it would tell a whole channel which server can be
		// taken over with a password that is public knowledge.
		InboxOnly: true,
		Title:     "Server still has the default admin password",
		Detail: fmt.Sprintf("The server.cfg of %s has passwordAdmin = \"%s\", which older versions of Ideal wrote into every server. Anyone who knows that can log in as admin in the game and run commands on the server. Generate a new one here, or set your own in the server's Config tab.",
			srv.Name, defaultAdminPassword),
	})
}

// CheckAdminPasswords runs CheckAdminPassword for every server.
func CheckAdminPasswords() {
	servers, err := database.GetServers()
	if err != nil {
		return
	}
	for i := range servers {
		CheckAdminPassword(&servers[i])
	}
}

// ReplaceAdminPassword gives a server a new random admin password and returns
// it. A running server keeps the old one until it restarts: the game reads the
// file when it starts.
func ReplaceAdminPassword(slug string) (string, error) {
	content, err := ReadConfigFile(slug, "server.cfg")
	if err != nil {
		return "", err
	}
	password := randomPassword(16)
	if err := WriteConfigFile(slug, "server.cfg", setCfgString(content, "passwordAdmin", password)); err != nil {
		return "", err
	}
	return password, nil
}

// ServerCommandPassword reads the serverCommandPassword from a server's
// config. It is empty when the config has none, or cannot be read.
func ServerCommandPassword(slug string) string {
	content, err := ReadConfigFile(slug, "server.cfg")
	if err != nil {
		return ""
	}
	value, _ := cfgString(content, "serverCommandPassword")
	return value
}

// EnsureServerCommandPassword makes sure a server's config has a
// serverCommandPassword and returns it. The add-on needs one to carry out
// admin commands (kick, lock, mission change) from script. An empty or
// missing one is filled with a random password; one the admin set is left.
func EnsureServerCommandPassword(slug string) (string, error) {
	content, err := ReadConfigFile(slug, "server.cfg")
	if err != nil {
		return "", err
	}
	if value, found := cfgString(content, "serverCommandPassword"); found && value != "" {
		return value, nil
	}
	password := randomPassword(24)
	if err := WriteConfigFile(slug, "server.cfg", setCfgString(content, "serverCommandPassword", password)); err != nil {
		return "", err
	}
	return password, nil
}
