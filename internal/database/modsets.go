package database

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// ErrModsetNotFound is returned when a modset id names no modset.
var ErrModsetNotFound = errors.New("modset not found")

// ErrModsetNameTaken is returned when a new modset's name is already in use.
var ErrModsetNameTaken = errors.New("a modset with this name already exists")

// ModRef names a Workshop mod to add: its id and the name to give it when the
// catalogue does not know it yet.
type ModRef struct {
	WorkshopID string
	Name       string
}

// AddedMod says what adding one ModRef did.
type AddedMod struct {
	ModID      int
	WorkshopID string
	// Created is true when the catalogue did not have the mod before.
	Created bool
	// Linked is true when the mod was newly put into the modset.
	Linked bool
}

// ensureModTx returns the catalogue row for a Workshop id, creating it when
// missing. An existing mod keeps its name.
func ensureModTx(tx *sql.Tx, ref ModRef) (id int, created bool, err error) {
	err = tx.QueryRow("SELECT id FROM mods WHERE workshop_id = ?", ref.WorkshopID).Scan(&id)
	if err == nil {
		return id, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	res, err := tx.Exec("INSERT INTO mods (workshop_id, name) VALUES (?, ?)", ref.WorkshopID, ref.Name)
	if err != nil {
		return 0, false, err
	}
	newID, err := res.LastInsertId()
	return int(newID), true, err
}

func linkModTx(tx *sql.Tx, modsetID, modID int) (linked bool, err error) {
	res, err := tx.Exec("INSERT OR IGNORE INTO modset_mods (modset_id, mod_id) VALUES (?, ?)", modsetID, modID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func modsetExistsTx(tx *sql.Tx, id int) error {
	var one int
	err := tx.QueryRow("SELECT 1 FROM modsets WHERE id = ?", id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrModsetNotFound
	}
	return err
}

// AddModsBulk puts mods into the catalogue and, with a modset, into that
// modset, all or nothing. The result has one entry per ref, in order.
func AddModsBulk(modsetID *int, refs []ModRef) ([]AddedMod, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if modsetID != nil {
		if err := modsetExistsTx(tx, *modsetID); err != nil {
			return nil, err
		}
	}
	out := make([]AddedMod, 0, len(refs))
	for _, ref := range refs {
		id, created, err := ensureModTx(tx, ref)
		if err != nil {
			return nil, fmt.Errorf("add mod %s: %w", ref.WorkshopID, err)
		}
		added := AddedMod{ModID: id, WorkshopID: ref.WorkshopID, Created: created}
		if modsetID != nil {
			if added.Linked, err = linkModTx(tx, *modsetID, id); err != nil {
				return nil, fmt.Errorf("link mod %s: %w", ref.WorkshopID, err)
			}
		}
		out = append(out, added)
	}
	return out, tx.Commit()
}

// AddMod puts one mod into a modset, creating it in the catalogue when needed.
func AddMod(modsetID int, workshopID, name string) error {
	_, err := AddModsBulk(&modsetID, []ModRef{{WorkshopID: workshopID, Name: name}})
	return err
}

// CreateMod creates a mod without linking it to any modset. A mod that exists
// already is left as it is.
func CreateMod(workshopID, name string) error {
	_, err := AddModsBulk(nil, []ModRef{{WorkshopID: workshopID, Name: name}})
	return err
}

// CreateModsetWithMods creates a modset holding the given mods, all or nothing.
func CreateModsetWithMods(name string, refs []ModRef) (int, error) {
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	res, err := tx.Exec("INSERT INTO modsets (name) VALUES (?)", name)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, ErrModsetNameTaken
		}
		return 0, err
	}
	id64, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	modsetID := int(id64)
	for _, ref := range refs {
		modID, _, err := ensureModTx(tx, ref)
		if err != nil {
			return 0, fmt.Errorf("add mod %s: %w", ref.WorkshopID, err)
		}
		if _, err := linkModTx(tx, modsetID, modID); err != nil {
			return 0, fmt.Errorf("link mod %s: %w", ref.WorkshopID, err)
		}
	}
	return modsetID, tx.Commit()
}

// ApplyModsetDiff changes what a modset holds, all or nothing: add is put into
// it (and into the catalogue where missing), removeModIDs are taken out of it.
// Taking a mod out of a modset never deletes the mod or its files.
func ApplyModsetDiff(modsetID int, add []ModRef, removeModIDs []int) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := modsetExistsTx(tx, modsetID); err != nil {
		return err
	}
	for _, ref := range add {
		modID, _, err := ensureModTx(tx, ref)
		if err != nil {
			return fmt.Errorf("add mod %s: %w", ref.WorkshopID, err)
		}
		if _, err := linkModTx(tx, modsetID, modID); err != nil {
			return fmt.Errorf("link mod %s: %w", ref.WorkshopID, err)
		}
	}
	for _, modID := range removeModIDs {
		if _, err := tx.Exec("DELETE FROM modset_mods WHERE modset_id = ? AND mod_id = ?", modsetID, modID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetModset returns one modset, or ErrModsetNotFound.
func GetModset(id int) (*Modset, error) {
	var m Modset
	err := db.QueryRow("SELECT id, name, created_at FROM modsets WHERE id = ?", id).Scan(&m.ID, &m.Name, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrModsetNotFound
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// GetModsetByName returns the modset with this exact name, or nil.
func GetModsetByName(name string) (*Modset, error) {
	var m Modset
	err := db.QueryRow("SELECT id, name, created_at FROM modsets WHERE name = ?", name).Scan(&m.ID, &m.Name, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// GetModsByWorkshopIDs returns the catalogue's mods among the given Workshop
// ids, keyed by Workshop id. Ids the catalogue does not know are left out.
func GetModsByWorkshopIDs(workshopIDs []string) (map[string]Mod, error) {
	out := make(map[string]Mod, len(workshopIDs))
	const perQuery = 500
	for start := 0; start < len(workshopIDs); start += perQuery {
		part := workshopIDs[start:min(start+perQuery, len(workshopIDs))]
		args := make([]any, len(part))
		for i, id := range part {
			args[i] = id
		}
		rows, err := db.Query(fmt.Sprintf(`
			SELECT id, workshop_id, name, downloaded, COALESCE(local_path, ''),
			       COALESCE(last_updated, ''), COALESCE(last_checked, ''), update_available,
			       COALESCE(last_notified_updated, 0), COALESCE(signature_report, ''), COALESCE(size_bytes, 0)
			FROM mods
			WHERE workshop_id IN (%s)`, strings.TrimSuffix(strings.Repeat("?,", len(part)), ",")), args...)
		if err != nil {
			return nil, err
		}
		mods, err := scanMods(rows)
		rows.Close()
		if err != nil {
			return nil, err
		}
		for _, m := range mods {
			out[m.WorkshopID] = m
		}
	}
	return out, nil
}
