package server

import (
	"os"
	"path/filepath"
	"testing"
)

// newLogInstance builds an instance holding real logs next to the files the
// log endpoints must never serve.
func newLogInstance(t *testing.T) (slug, instance string) {
	t.Helper()
	t.Setenv("IDEAL_DATA_DIR", t.TempDir())
	slug = "alpha"
	instance = InstanceDir(slug)
	files := map[string]string{
		filepath.Join("server.cfg"):                                         `passwordAdmin = "secret";`,
		filepath.Join("basic.cfg"):                                          "language",
		filepath.Join("arma3server_x64"):                                    "binary",
		filepath.Join("profiles", "BattlEye", "beserver_x64.cfg"):           "RConPassword secret",
		filepath.Join("profiles", "home", "Server", "Server.Arma3Profile"):  "class",
		filepath.Join("logs", "session-1.log"):                              "session line\n",
		filepath.Join("profiles", "home", "Server", "arma3server_2025.rpt"): "rpt line\n",
	}
	for rel, content := range files {
		path := filepath.Join(instance, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return slug, instance
}

func TestLogEndpointsServeOnlyLogs(t *testing.T) {
	slug, instance := newLogInstance(t)

	for _, name := range []string{"session-1.log", "arma3server_2025.rpt"} {
		content, err := readContent(ReadLog(slug, name, 0, 0, false))
		if err != nil || content == "" {
			t.Errorf("ReadLog(%q) = %q, %v; want its content", name, content, err)
		}
		f, _, err := OpenLogForDownload(slug, name)
		if err != nil {
			t.Errorf("OpenLogForDownload(%q): %v", name, err)
			continue
		}
		f.Close()
	}

	for _, name := range []string{
		"server.cfg", "basic.cfg", "beserver_x64.cfg", "arma3server_x64",
		"Server.Arma3Profile", "config.json", "arma3mods.db", "", "..", "../server.cfg",
	} {
		if content, err := readContent(ReadLog(slug, name, 0, 0, false)); err == nil {
			t.Errorf("ReadLog(%q) returned %q, want an error", name, content)
		}
		if f, _, err := OpenLogForDownload(slug, name); err == nil {
			f.Close()
			t.Errorf("OpenLogForDownload(%q) succeeded, want an error", name)
		}
		if err := DeleteLog(0, slug, name); err == nil {
			t.Errorf("DeleteLog(%q) succeeded, want an error", name)
		}
	}
	res := DeleteLogs(0, slug, []string{"server.cfg", "beserver_x64.cfg", "arma3server_x64"})
	if len(res.Deleted) != 0 {
		t.Errorf("DeleteLogs removed %v", res.Deleted)
	}
	for _, rel := range []string{"server.cfg", "arma3server_x64", filepath.Join("profiles", "BattlEye", "beserver_x64.cfg")} {
		if _, err := os.Stat(filepath.Join(instance, rel)); err != nil {
			t.Errorf("%s is gone: %v", rel, err)
		}
	}

	if err := DeleteLog(0, slug, "session-1.log"); err != nil {
		t.Errorf("deleting a real log failed: %v", err)
	}
}

func TestLogEndpointsRefuseLinks(t *testing.T) {
	slug, instance := newLogInstance(t)
	outside := filepath.Join(t.TempDir(), "id_rsa")
	if err := os.WriteFile(outside, []byte("private key"), 0600); err != nil {
		t.Fatal(err)
	}
	links := []string{
		filepath.Join(instance, "logs", "planted.log"),
		filepath.Join(instance, "rootlink.log"),
		filepath.Join(instance, "profiles", "home", "Server", "planted.rpt"),
	}
	for _, link := range links {
		if err := os.Symlink(outside, link); err != nil {
			t.Skipf("cannot create symlinks here: %v", err)
		}
	}

	listed, err := ListLogs(slug)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range listed {
		for _, link := range links {
			if e.Path == link {
				t.Errorf("ListLogs lists the link %s", link)
			}
		}
	}
	for _, link := range links {
		name := filepath.Base(link)
		if content, err := readContent(ReadLog(slug, name, 0, 0, false)); err == nil {
			t.Errorf("ReadLog(%q) returned %q through a link", name, content)
		}
		if f, _, err := OpenLogForDownload(slug, name); err == nil {
			f.Close()
			t.Errorf("OpenLogForDownload(%q) followed a link", name)
		}
		// The opener itself refuses, whatever path a caller hands it.
		if f, err := openLogFile(link); err == nil {
			f.Close()
			t.Errorf("openLogFile(%q) followed a link", link)
		}
		if content, _, err := ReadLogTail(link, 1024); err == nil {
			t.Errorf("ReadLogTail(%q) returned %q through a link", link, content)
		}
		if got := ResolveRPTPath(slug, link); got == link {
			t.Errorf("ResolveRPTPath accepted the link %s", link)
		}
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "private key" {
		t.Errorf("the link target changed: %q, %v", got, err)
	}
}

func TestOpenLogFileRefusesFolders(t *testing.T) {
	_, instance := newLogInstance(t)
	if f, err := openLogFile(filepath.Join(instance, "logs")); err == nil {
		f.Close()
		t.Error("openLogFile opened a folder")
	}
}

func TestReadHeadlessLogIsScopedToTheClient(t *testing.T) {
	slug, instance := newLogInstance(t)
	hcDir := filepath.Join(instance, "profiles", "home", "Main-HC1")
	if err := os.MkdirAll(hcDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hcDir, "hc.rpt"), []byte("hc line\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(instance, "logs", "hc-1-session-1.log"), []byte("hc session\n"), 0644); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"hc.rpt", "hc-1-session-1.log"} {
		if content, err := readContent(ReadHeadlessLog(slug, 1, "Main-HC1", name, 0, 0, false)); err != nil || content == "" {
			t.Errorf("ReadHeadlessLog(%q) = %q, %v; want its content", name, content, err)
		}
	}
	// The server's own logs, and anything that is not a log, are out of reach.
	for _, name := range []string{"session-1.log", "arma3server_2025.rpt", "server.cfg", "beserver_x64.cfg"} {
		if content, err := readContent(ReadHeadlessLog(slug, 1, "Main-HC1", name, 0, 0, false)); err == nil {
			t.Errorf("ReadHeadlessLog(%q) returned %q, want an error", name, content)
		}
	}
}

// readContent unwraps a log read into the text it returned.
func readContent(w *LogWindow, err error) (string, error) {
	if err != nil {
		return "", err
	}
	return w.Content, nil
}
