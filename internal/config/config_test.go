package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// inDirs points the data folder and the working directory at two fresh folders.
func inDirs(t *testing.T) (dataDir, workDir string) {
	t.Helper()
	dataDir, workDir = t.TempDir(), t.TempDir()
	t.Setenv("IDEAL_DATA_DIR", dataDir)
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(workDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })
	return dataDir, workDir
}

func write(t *testing.T, file, content string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAMissingFileIsCreatedInTheDataFolderWithoutAPassword(t *testing.T) {
	dataDir, workDir := inDirs(t)
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	created := filepath.Join(dataDir, "config.json")
	if Path() != created {
		t.Fatalf("config path %q, want %q", Path(), created)
	}
	raw, err := os.ReadFile(created)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "password") || strings.Contains(string(raw), "changeme") {
		t.Fatalf("a new config must not hold a password: %s", raw)
	}
	if AppConfig.Port != DefaultPort {
		t.Fatalf("port %q", AppConfig.Port)
	}
	if _, err := os.Stat(filepath.Join(workDir, "config.json")); err == nil {
		t.Fatal("nothing should be written to the working directory")
	}
	if _, ok := LegacyPassword(); ok {
		t.Fatal("a new install has no old password")
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(created)
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v, want 0600", info.Mode().Perm())
		}
	}
}

func TestTheDataFolderIsPreferredOverTheWorkingDirectory(t *testing.T) {
	dataDir, workDir := inDirs(t)
	write(t, filepath.Join(dataDir, "config.json"), `{"password":"from-data","port":"9001"}`)
	write(t, filepath.Join(workDir, "config.json"), `{"password":"from-cwd","port":"9002"}`)
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	if AppConfig.Port != "9001" {
		t.Fatalf("port %q: the data folder's file should win", AppConfig.Port)
	}
	if p, ok := LegacyPassword(); !ok || p != "from-data" {
		t.Fatalf("password %q %v", p, ok)
	}
}

func TestAnOldInstallWithTheFileInTheWorkingDirectoryStillLoads(t *testing.T) {
	_, workDir := inDirs(t)
	old := filepath.Join(workDir, "config.json")
	write(t, old, `{"password":"hunter2hunter2","port":"9002"}`)
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	if AppConfig.Port != "9002" {
		t.Fatalf("port %q", AppConfig.Port)
	}
	// Changes go back to the file that was read, not to a second copy.
	if err := MarkPasswordMoved("r4nd0m"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(old)
	if strings.Contains(string(raw), "hunter2hunter2") || !strings.Contains(string(raw), "moved-to-database:r4nd0m") {
		t.Fatalf("the old password should be replaced by the marker: %s", raw)
	}
	if _, ok := LegacyPassword(); ok {
		t.Fatal("the marker is not a password")
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(old)
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("an existing world-readable file should be tightened, mode %v", info.Mode().Perm())
		}
	}
}

func TestWhatDoesNotCountAsAnOldPassword(t *testing.T) {
	for _, content := range []string{
		`{"port":"8080"}`,
		`{"password":"","port":"8080"}`,
		`{"password":"changeme","port":"8080"}`,
		`{"password":"moved-to-database:abc","port":"8080"}`,
	} {
		dataDir, _ := inDirs(t)
		write(t, filepath.Join(dataDir, "config.json"), content)
		if err := Load(); err != nil {
			t.Fatal(err)
		}
		if p, ok := LegacyPassword(); ok {
			t.Errorf("%s: %q should not be taken as a password", content, p)
		}
	}
}

func TestABadPortFallsBackToTheDefault(t *testing.T) {
	for _, port := range []string{"", "abc", "0", "70000", "80 80"} {
		dataDir, _ := inDirs(t)
		write(t, filepath.Join(dataDir, "config.json"), `{"port":"`+port+`"}`)
		if err := Load(); err != nil {
			t.Fatal(err)
		}
		if AppConfig.Port != DefaultPort {
			t.Errorf("port %q should fall back to %s, got %q", port, DefaultPort, AppConfig.Port)
		}
	}
	dataDir, _ := inDirs(t)
	write(t, filepath.Join(dataDir, "config.json"), `{"port":" 2345 "}`)
	if err := Load(); err != nil || AppConfig.Port != "2345" {
		t.Fatalf("a port with spaces around it is fine: %q, %v", AppConfig.Port, err)
	}
}

func TestABrokenFileIsAnError(t *testing.T) {
	dataDir, _ := inDirs(t)
	write(t, filepath.Join(dataDir, "config.json"), `{"port":`)
	if err := Load(); err == nil {
		t.Fatal("a file that is not JSON must not be silently replaced")
	}
}
