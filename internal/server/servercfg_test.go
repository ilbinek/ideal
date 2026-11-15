package server

import (
	"os"
	"strings"
	"testing"
)

func TestServerCfgStrings(t *testing.T) {
	cfg := "// my server\nhostname = \"Bob's \"\"best\"\" server\";\npassword = \"\";\n  passwordAdmin=\"admin123\" ; // change me\n//serverCommandPassword = \"commented\";\nmaxPlayers = 32;\n"

	if v, found := cfgString(cfg, "hostname"); !found || v != `Bob's "best" server` {
		t.Errorf("hostname: %q %v", v, found)
	}
	if v, found := cfgString(cfg, "password"); !found || v != "" {
		t.Errorf("password: %q %v", v, found)
	}
	if v, found := cfgString(cfg, "PASSWORDADMIN"); !found || v != "admin123" {
		t.Errorf("passwordAdmin: %q %v", v, found)
	}
	// A commented-out line is not a setting.
	if _, found := cfgString(cfg, "serverCommandPassword"); found {
		t.Error("a commented-out setting was read")
	}

	// Changing one setting leaves everything else, comments included, alone.
	changed := setCfgString(cfg, "passwordAdmin", `new "pw"`)
	want := strings.Replace(cfg, `"admin123"`, `"new ""pw"""`, 1)
	if changed != want {
		t.Errorf("after the change:\n%s\nwant:\n%s", changed, want)
	}
	if v, _ := cfgString(changed, "passwordAdmin"); v != `new "pw"` {
		t.Errorf("read back: %q", v)
	}
	// A setting that is not there is added at the end.
	added := setCfgString(cfg, "serverCommandPassword", "abc")
	if !strings.HasPrefix(added, cfg) || !strings.HasSuffix(added, "serverCommandPassword = \"abc\";\n") {
		t.Errorf("after adding:\n%s", added)
	}
	if got := setCfgString("maxPlayers = 10;", "password", "x"); got != "maxPlayers = 10;\npassword = \"x\";\n" {
		t.Errorf("adding to a file without a final newline: %q", got)
	}
}

func TestDefaultServerCfgHasItsOwnPasswords(t *testing.T) {
	a, b := DefaultServerCfg(`Bob's "best"`), DefaultServerCfg("Other")
	if v, _ := cfgString(a, "hostname"); v != `Bob's "best"` {
		t.Errorf("a quote in the name breaks the config: %q\n%s", v, a)
	}
	for _, key := range []string{"passwordAdmin", "serverCommandPassword"} {
		va, _ := cfgString(a, key)
		vb, _ := cfgString(b, key)
		if len(va) < 16 || va == vb || va == defaultAdminPassword {
			t.Errorf("%s: %q and %q", key, va, vb)
		}
	}
	if strings.Contains(a, "admin123") {
		t.Error("the shared default password is still written")
	}
}

func TestAdminPasswordInAConfig(t *testing.T) {
	t.Setenv("IDEAL_DATA_DIR", t.TempDir())
	if err := os.MkdirAll(InstanceDir("main"), 0755); err != nil {
		t.Fatal(err)
	}
	// No config yet: nothing to warn about, nothing to change.
	if HasDefaultAdminPassword("main") {
		t.Error("a server without a config has the default password")
	}
	old := "hostname = \"x\";\npasswordAdmin = \"admin123\"; // mine\nserverCommandPassword = \"\";\n"
	if err := WriteConfigFile("main", "server.cfg", old); err != nil {
		t.Fatal(err)
	}
	if !HasDefaultAdminPassword("main") {
		t.Fatal("the default password was not recognised")
	}

	// An empty command password is filled, and then left as it is.
	first, err := EnsureServerCommandPassword("main")
	if err != nil || len(first) != 24 {
		t.Fatalf("command password %q: %v", first, err)
	}
	if again, _ := EnsureServerCommandPassword("main"); again != first {
		t.Errorf("a set command password was replaced: %q, then %q", first, again)
	}

	password, err := ReplaceAdminPassword("main")
	if err != nil || len(password) != 16 {
		t.Fatalf("new password %q: %v", password, err)
	}
	if HasDefaultAdminPassword("main") {
		t.Error("still the default after the fix")
	}
	now, _ := ReadConfigFile("main", "server.cfg")
	want := "hostname = \"x\";\npasswordAdmin = \"" + password + "\"; // mine\nserverCommandPassword = \"" + first + "\";\n"
	if now != want {
		t.Errorf("the config now reads:\n%s\nwant:\n%s", now, want)
	}
}

func TestRandomPassword(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		p := randomPassword(16)
		if len(p) != 16 || seen[p] || strings.Trim(p, passwordAlphabet) != "" {
			t.Fatalf("password %q", p)
		}
		seen[p] = true
	}
}
