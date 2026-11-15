package database

func migrateAppUpdate() error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS app_update_settings (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			check_enabled INTEGER NOT NULL DEFAULT 1
		)`); err != nil {
		return err
	}
	_, err := db.Exec(`INSERT OR IGNORE INTO app_update_settings (id) VALUES (1)`)
	return err
}

// GetAppUpdateCheckEnabled reports whether Ideal may ask GitHub for the latest
// Ideal release. It is on until a full admin switches it off.
func GetAppUpdateCheckEnabled() (bool, error) {
	var enabled int
	if err := db.QueryRow(`SELECT check_enabled FROM app_update_settings WHERE id = 1`).Scan(&enabled); err != nil {
		return true, err
	}
	return enabled != 0, nil
}

// SaveAppUpdateCheckEnabled stores whether the release check runs.
func SaveAppUpdateCheckEnabled(enabled bool) error {
	v := 0
	if enabled {
		v = 1
	}
	_, err := db.Exec(`UPDATE app_update_settings SET check_enabled = ? WHERE id = 1`, v)
	return err
}
