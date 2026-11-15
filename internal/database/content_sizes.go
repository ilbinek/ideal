package database

// FinalizeModGeneration makes a downloaded generation the mod's current one
// and marks the mod as downloaded, in one step. Done in two, an exit in
// between left the new files live while the mod still showed as missing.
func FinalizeModGeneration(modID, generation int, genPath, logicalPath string, sizeBytes int64) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`UPDATE mod_generations SET is_current = 0 WHERE mod_id = ?`, modID); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO mod_generations (mod_id, generation, path, is_current)
		VALUES (?, ?, ?, 1)
		ON CONFLICT(mod_id, generation) DO UPDATE SET
			path = excluded.path,
			is_current = 1`,
		modID, generation, genPath); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		UPDATE mods SET downloaded = 1, local_path = ?, last_updated = CURRENT_TIMESTAMP,
		       update_available = 0, size_bytes = ?
		WHERE id = ?`, logicalPath, sizeBytes, modID); err != nil {
		return err
	}
	return tx.Commit()
}

// FinalizeBranchGeneration makes an installed generation the branch's current
// one and marks the branch as installed and up to date, in one step.
func FinalizeBranchGeneration(branchID, generation int, genPath, buildID string, sizeBytes int64) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`UPDATE branch_generations SET is_current = 0 WHERE branch_id = ?`, branchID); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO branch_generations (branch_id, generation, path, is_current, build_id)
		VALUES (?, ?, ?, 1, ?)
		ON CONFLICT(branch_id, generation) DO UPDATE SET
			path = excluded.path,
			is_current = 1,
			build_id = excluded.build_id`,
		branchID, generation, genPath, buildID); err != nil {
		return err
	}
	// As SetBranchInstalled and UpdateBranchChecked did one after the other:
	// an install without a known build id keeps the id and time it had.
	if buildID != "" {
		_, err = tx.Exec(`
			UPDATE arma_branches SET installed = 1, last_updated = CURRENT_TIMESTAMP, build_id = ?,
			       update_available = 0, last_checked = CURRENT_TIMESTAMP, size_bytes = ?
			WHERE id = ?`, buildID, sizeBytes, branchID)
	} else {
		_, err = tx.Exec(`
			UPDATE arma_branches SET installed = 1, update_available = 0,
			       last_checked = CURRENT_TIMESTAMP, size_bytes = ?
			WHERE id = ?`, sizeBytes, branchID)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// SetModSize records what a downloaded mod takes on disk.
func SetModSize(modID int, sizeBytes int64) error {
	_, err := db.Exec(`UPDATE mods SET size_bytes = ? WHERE id = ?`, sizeBytes, modID)
	return err
}

// SetBranchSize records what an installed branch takes on disk.
func SetBranchSize(branchID int, sizeBytes int64) error {
	_, err := db.Exec(`UPDATE arma_branches SET size_bytes = ? WHERE id = ?`, sizeBytes, branchID)
	return err
}

// ContentTotals is what the downloaded mods and installed branches take.
type ContentTotals struct {
	ModsBytes     int64 `json:"modsBytes"`
	ModsCount     int   `json:"modsCount"`
	BranchesBytes int64 `json:"branchesBytes"`
	BranchesCount int   `json:"branchesCount"`
	// Unmeasured counts downloaded mods and installed branches whose size is
	// not known yet; the sums leave them out.
	Unmeasured int `json:"unmeasured"`
}

// GetContentTotals adds up the recorded sizes of mods and branches.
func GetContentTotals() (ContentTotals, error) {
	var t ContentTotals
	var modsUnmeasured, branchesUnmeasured int
	err := db.QueryRow(`
		SELECT COALESCE(SUM(size_bytes), 0), COUNT(*), COALESCE(SUM(size_bytes = 0), 0)
		FROM mods WHERE downloaded = 1`).Scan(&t.ModsBytes, &t.ModsCount, &modsUnmeasured)
	if err != nil {
		return t, err
	}
	err = db.QueryRow(`
		SELECT COALESCE(SUM(size_bytes), 0), COUNT(*), COALESCE(SUM(size_bytes = 0), 0)
		FROM arma_branches WHERE installed = 1`).Scan(&t.BranchesBytes, &t.BranchesCount, &branchesUnmeasured)
	t.Unmeasured = modsUnmeasured + branchesUnmeasured
	return t, err
}
