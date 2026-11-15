package auth

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"arma3modmanager/internal/config"
	"arma3modmanager/internal/database"
)

func init() {
	// Real hashes take a few hundred milliseconds each by design.
	HashIterations = 1000
}

// freshInstall gives a test an empty database and a config file with the given
// content ("" for none), both in a folder of its own.
func freshInstall(t *testing.T, configJSON string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("IDEAL_DATA_DIR", dir)
	if configJSON != "" {
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(configJSON), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := config.Load(); err != nil {
		t.Fatal(err)
	}
	if err := database.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return dir
}

func TestHashAndVerify(t *testing.T) {
	hash, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "pbkdf2-sha256$1000$") || strings.Count(hash, "$") != 3 {
		t.Fatalf("unexpected format: %q", hash)
	}
	if strings.Contains(hash, "correct horse") {
		t.Fatal("the hash contains the password")
	}
	if !verifyPassword(hash, "correct horse battery") {
		t.Fatal("the right password does not verify")
	}
	for _, wrong := range []string{"correct horse batterY", "", "correct horse battery "} {
		if verifyPassword(hash, wrong) {
			t.Fatalf("%q verified", wrong)
		}
	}
	// The same password hashes differently each time: the salt is random.
	again, _ := HashPassword("correct horse battery")
	if again == hash {
		t.Fatal("two hashes of one password are identical")
	}
	// A hash made with another iteration count still verifies: the count is stored.
	HashIterations = 2000
	defer func() { HashIterations = 1000 }()
	if !verifyPassword(hash, "correct horse battery") {
		t.Fatal("a hash with a different iteration count must still verify")
	}
}

func TestAHashThatCannotBeReadMatchesNothing(t *testing.T) {
	for _, stored := range []string{
		"", "plain-text-password", "pbkdf2-sha256$1000$c2FsdA", "bcrypt$1000$c2FsdA$a2V5",
		"pbkdf2-sha256$0$c2FsdA$a2V5", "pbkdf2-sha256$abc$c2FsdA$a2V5", "pbkdf2-sha256$999999999999$c2FsdA$a2V5",
		"pbkdf2-sha256$1000$!!!$a2V5", "pbkdf2-sha256$1000$c2FsdA$", "pbkdf2-sha256$1000$c2FsdA$!!!",
	} {
		if verifyPassword(stored, "anything") || verifyPassword(stored, "") {
			t.Errorf("%q should match nothing", stored)
		}
	}
}

func TestNewPasswordRules(t *testing.T) {
	for _, bad := range []string{"", "short", "1234567", "        ", "changeme", "ChangeMe", strings.Repeat("x", maxPasswordLen+1)} {
		var rule *PasswordRuleError
		if err := ValidateNewPassword(bad); !errors.As(err, &rule) {
			t.Errorf("%q should be refused, got %v", bad, err)
		}
	}
	for _, good := range []string{"12345678", "päßwörter", "a b c d e f", strings.Repeat("x", maxPasswordLen)} {
		if err := ValidateNewPassword(good); err != nil {
			t.Errorf("%q should be accepted: %v", good, err)
		}
	}
}

func TestSetupWorksOnceAndOnlyWhileNoPasswordIsSet(t *testing.T) {
	freshInstall(t, "")
	if PasswordIsSet() {
		t.Fatal("a new install has no password")
	}
	// With no password set, no password is right, the empty one included.
	for _, guess := range []string{"", "changeme", "admin"} {
		if ValidatePassword(guess) {
			t.Fatalf("%q was accepted while no password is set", guess)
		}
	}

	if err := SetInitialPassword("short"); err == nil || PasswordIsSet() {
		t.Fatalf("a password that breaks the rules must not be set: %v", err)
	}
	if err := SetInitialPassword("first-password"); err != nil {
		t.Fatal(err)
	}
	if !PasswordIsSet() || !ValidatePassword("first-password") {
		t.Fatal("the password that was set does not work")
	}
	if err := SetInitialPassword("second-password"); !errors.Is(err, ErrPasswordAlreadySet) {
		t.Fatalf("setup must be closed once a password exists, got %v", err)
	}
	if ValidatePassword("second-password") || !ValidatePassword("first-password") {
		t.Fatal("a refused setup changed the password")
	}
}

func TestOnlyOneOfTwoSetupsAtTheSameMomentWins(t *testing.T) {
	freshInstall(t, "")
	const callers = 8
	var wg sync.WaitGroup
	results := make([]error, callers)
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = SetInitialPassword("password-of-caller-" + string(rune('a'+i)))
		}()
	}
	wg.Wait()
	won := 0
	for i, err := range results {
		switch {
		case err == nil:
			won++
			if !ValidatePassword("password-of-caller-" + string(rune('a'+i))) {
				t.Fatal("the winner's password is not the one in force")
			}
		case !errors.Is(err, ErrPasswordAlreadySet):
			t.Fatalf("caller %d: %v", i, err)
		}
	}
	if won != 1 {
		t.Fatalf("%d setups succeeded, want exactly 1", won)
	}
}

func TestChangingThePasswordSignsOutEveryoneElse(t *testing.T) {
	freshInstall(t, "")
	if err := SetInitialPassword("old-password"); err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Hour)
	for _, token := range []string{"mine", "another-browser"} {
		if err := database.CreateSession(token, database.SubjectPasswordAdmin, nil, expires); err != nil {
			t.Fatal(err)
		}
	}

	if err := ChangePassword("wrong", "new-password", "mine"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("a wrong current password must be refused, got %v", err)
	}
	var rule *PasswordRuleError
	if err := ChangePassword("old-password", "short", "mine"); !errors.As(err, &rule) {
		t.Fatalf("a new password that breaks the rules must be refused, got %v", err)
	}
	if !ValidatePassword("old-password") {
		t.Fatal("a refused change altered the password")
	}
	if _, err := database.GetSession("another-browser"); err != nil {
		t.Fatal("a refused change must not sign anyone out")
	}

	if err := ChangePassword("old-password", "new-password", "mine"); err != nil {
		t.Fatal(err)
	}
	if ValidatePassword("old-password") || !ValidatePassword("new-password") {
		t.Fatal("the password did not change")
	}
	if _, err := database.GetSession("mine"); err != nil {
		t.Fatal("the session that made the change should stay signed in")
	}
	if _, err := database.GetSession("another-browser"); err == nil {
		t.Fatal("other sessions made with the old password should be signed out")
	}
}

func TestResetOpensSetupAgainAndSignsEveryoneOut(t *testing.T) {
	freshInstall(t, "")
	if err := SetInitialPassword("forgotten-password"); err != nil {
		t.Fatal(err)
	}
	if err := database.CreateSession("old", database.SubjectPasswordAdmin, nil, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := ResetPassword(); err != nil {
		t.Fatal(err)
	}
	if PasswordIsSet() || ValidatePassword("forgotten-password") {
		t.Fatal("the password should be gone")
	}
	if _, err := database.GetSession("old"); err == nil {
		t.Fatal("sessions made with the old password should be gone")
	}
	if err := SetInitialPassword("brand-new-password"); err != nil {
		t.Fatalf("setup should be open again: %v", err)
	}
}

func TestAnOldInstallKeepsItsPassword(t *testing.T) {
	dir := freshInstall(t, `{"password":"hunter2","port":"8080"}`)
	MigrateConfigPassword()

	// Shorter than today's minimum, and it still works: nobody is locked out.
	if !PasswordIsSet() || !ValidatePassword("hunter2") {
		t.Fatal("the password from config.json should work after the move")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "hunter2") {
		t.Fatalf("the clear-text password is still in the file: %s", raw)
	}
	// What is left must not be a password an older Ideal would accept.
	if !strings.Contains(string(raw), "moved-to-database:") || ValidatePassword(config.AppConfig.Password) {
		t.Fatalf("the file should hold an unusable marker: %s", raw)
	}

	// A second start changes nothing.
	MigrateConfigPassword()
	if !ValidatePassword("hunter2") {
		t.Fatal("the password stopped working at the second start")
	}
}

func TestTheShippedDefaultIsNotTakenOver(t *testing.T) {
	for _, cfg := range []string{`{"password":"changeme","port":"8080"}`, `{"password":"","port":"8080"}`, `{"port":"8080"}`, ""} {
		freshInstall(t, cfg)
		MigrateConfigPassword()
		if PasswordIsSet() {
			t.Fatalf("%q: no password should be set; the install waits for setup", cfg)
		}
		for _, guess := range []string{"changeme", ""} {
			if ValidatePassword(guess) {
				t.Fatalf("%q: %q was accepted", cfg, guess)
			}
		}
		_ = database.Close()
	}
}

func TestThePasswordInTheDatabaseWinsOverTheFile(t *testing.T) {
	dir := freshInstall(t, `{"password":"from-the-file","port":"8080"}`)
	if err := SetInitialPassword("from-the-database"); err != nil {
		t.Fatal(err)
	}
	MigrateConfigPassword()
	if ValidatePassword("from-the-file") || !ValidatePassword("from-the-database") {
		t.Fatal("editing config.json must no longer change the password")
	}
	// The file is the admin's; with a password already set it is left alone.
	raw, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if !strings.Contains(string(raw), "from-the-file") {
		t.Fatalf("the file should not be rewritten in this case: %s", raw)
	}
}
