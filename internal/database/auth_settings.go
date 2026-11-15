package database

func migrateAuthSettings() error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS auth_settings (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			password_hash TEXT NOT NULL DEFAULT '',
			password_set_at INTEGER NOT NULL DEFAULT 0
		)`); err != nil {
		return err
	}
	_, err := db.Exec(`INSERT OR IGNORE INTO auth_settings (id) VALUES (1)`)
	return err
}

// GetPasswordHash returns the stored hash of the admin password, or "" when no
// password has been set yet.
func GetPasswordHash() (string, error) {
	var hash string
	err := db.QueryRow(`SELECT password_hash FROM auth_settings WHERE id = 1`).Scan(&hash)
	return hash, err
}

// SetPasswordHashIfUnset stores the hash only if no password is set, and
// reports whether it did. Two first-time setups racing each other therefore
// cannot both succeed.
func SetPasswordHashIfUnset(hash string, at int64) (bool, error) {
	res, err := db.Exec(`UPDATE auth_settings SET password_hash = ?, password_set_at = ?
		WHERE id = 1 AND password_hash = ''`, hash, at)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// SetPasswordHash replaces the stored hash. An empty hash means "no password
// set", which opens first-time setup again.
func SetPasswordHash(hash string, at int64) error {
	_, err := db.Exec(`UPDATE auth_settings SET password_hash = ?, password_set_at = ? WHERE id = 1`, hash, at)
	return err
}

// DeletePasswordAdminSessions signs out everyone who signed in with the admin
// password, except the session with the given token (pass "" to keep none).
func DeletePasswordAdminSessions(exceptToken string) error {
	_, err := db.Exec(`DELETE FROM sessions WHERE subject_type = ? AND token != ?`,
		SubjectPasswordAdmin, exceptToken)
	return err
}
