// Package config reads config.json, the small file of settings Ideal needs
// before it can open its database: the port to listen on.
//
// The file used to hold the admin password in clear text as well. The password
// now lives in the database as a hash (see internal/auth); a password still
// found here is moved there once at startup.
package config

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"arma3modmanager/internal/utils"
)

const (
	fileName    = "config.json"
	DefaultPort = "8080"

	// The password every release used to ship with. Never a real password.
	defaultPassword = "changeme"
	// What the password field is set to once the password has been moved into
	// the database. An older Ideal compares the field as text, so it must not
	// be left empty, which that version accepts as a password, nor guessable.
	movedPrefix = "moved-to-database:"
)

type Config struct {
	// Password is only read: from installs made before the password moved into
	// the database. See LegacyPassword.
	Password string `json:"password,omitempty"`
	Port     string `json:"port"`
}

var AppConfig *Config

// path is where the loaded config came from, and where Save writes.
var path string

// Path returns the config file in use.
func Path() string { return path }

// Load reads config.json from the data folder. An install from before the file
// was looked up there keeps working: if the data folder has none and the
// working directory does, that one is used. With neither, a new file is created
// in the data folder.
func Load() error {
	path = filepath.Join(utils.DataRoot(), fileName)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if _, cwdErr := os.Stat(fileName); cwdErr == nil {
			if abs, absErr := filepath.Abs(fileName); absErr == nil {
				path = abs
			}
		}
	}

	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		log.Printf("Config file not found, creating %s", path)
		AppConfig = &Config{Port: DefaultPort}
		return Save()
	}
	if err != nil {
		return err
	}

	AppConfig = &Config{}
	if err := json.Unmarshal(data, AppConfig); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if port, ok := validPort(AppConfig.Port); ok {
		AppConfig.Port = port
	} else {
		log.Printf("[CONFIG] port %q in %s is not a port number, using %s", AppConfig.Port, path, DefaultPort)
		AppConfig.Port = DefaultPort
	}
	// The file may hold a password, so nobody else needs to read it.
	tighten(path)

	log.Println("Configuration loaded successfully")
	return nil
}

func validPort(s string) (string, bool) {
	s = strings.TrimSpace(s)
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return "", false
	}
	return strconv.Itoa(n), true
}

// Save writes the config back to the file it was loaded from, readable by the
// owner only.
func Save() error {
	data, err := json.MarshalIndent(AppConfig, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return err
	}
	tighten(path)
	return nil
}

// tighten removes other users' access to a file that already existed with
// wider permissions. It does nothing useful on Windows, where the folder's
// access list decides.
func tighten(file string) {
	if info, err := os.Stat(file); err == nil && info.Mode().Perm()&0o077 != 0 {
		_ = os.Chmod(file, 0o600)
	}
}

// LegacyPassword returns the clear-text admin password of an install from
// before passwords were stored as a hash, if the file still holds one. The
// shipped default, an empty value and the marker left after a move do not count.
func LegacyPassword() (string, bool) {
	if AppConfig == nil {
		return "", false
	}
	p := AppConfig.Password
	if p == "" || p == defaultPassword || strings.HasPrefix(p, movedPrefix) {
		return "", false
	}
	return p, true
}

// MarkPasswordMoved replaces the clear-text password in the file with a marker
// that is not a usable password, once the password is safely in the database.
func MarkPasswordMoved(random string) error {
	AppConfig.Password = movedPrefix + random
	return Save()
}
