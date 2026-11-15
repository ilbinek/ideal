package database

import (
	"database/sql"
	"time"
)

// QueuedDownload is one entry of the download queue as it is kept across a
// restart: what is waiting, and what failed and has not been dealt with.
// Finished downloads are not kept.
type QueuedDownload struct {
	ModID int
	// Status is the queue's status word for the entry.
	Status string
	// Attempts counts the tries that failed so far.
	Attempts  int
	LastError string
	// NextAttemptAt is when a failed try is repeated; zero when none is planned.
	NextAttemptAt time.Time
}

func migrateDownloadQueue() error {
	// seq keeps the order things were queued in. A mod is in the queue once.
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS download_queue (
			seq INTEGER PRIMARY KEY AUTOINCREMENT,
			mod_id INTEGER NOT NULL UNIQUE,
			status TEXT NOT NULL,
			attempts INTEGER NOT NULL DEFAULT 0,
			last_error TEXT NOT NULL DEFAULT '',
			enqueued_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			next_attempt_at INTEGER NOT NULL DEFAULT 0,
			FOREIGN KEY (mod_id) REFERENCES mods(id) ON DELETE CASCADE
		)`)
	return err
}

// SaveQueuedDownload stores an entry, keeping its place in the queue when the
// mod is in it already.
func SaveQueuedDownload(q QueuedDownload) error {
	var next int64
	if !q.NextAttemptAt.IsZero() {
		next = q.NextAttemptAt.Unix()
	}
	_, err := db.Exec(`
		INSERT INTO download_queue (mod_id, status, attempts, last_error, next_attempt_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(mod_id) DO UPDATE SET
			status = excluded.status,
			attempts = excluded.attempts,
			last_error = excluded.last_error,
			next_attempt_at = excluded.next_attempt_at`,
		q.ModID, q.Status, q.Attempts, q.LastError, next)
	return err
}

// RequeueDownload moves a mod to the end of the queue as a fresh entry.
func RequeueDownload(modID int, status string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM download_queue WHERE mod_id = ?`, modID); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO download_queue (mod_id, status) VALUES (?, ?)`, modID, status); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteQueuedDownload takes a mod out of the stored queue.
func DeleteQueuedDownload(modID int) error {
	_, err := db.Exec(`DELETE FROM download_queue WHERE mod_id = ?`, modID)
	return err
}

// StoredDownload is a stored queue entry together with the mod it is for.
type StoredDownload struct {
	QueuedDownload
	WorkshopID string
	Name       string
}

// ListQueuedDownloads returns the stored queue in the order it was filled.
func ListQueuedDownloads() ([]StoredDownload, error) {
	rows, err := db.Query(`
		SELECT q.mod_id, q.status, q.attempts, q.last_error, q.next_attempt_at, m.workshop_id, m.name
		FROM download_queue q
		INNER JOIN mods m ON m.id = q.mod_id
		ORDER BY q.seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanStoredDownloads(rows)
}

func scanStoredDownloads(rows *sql.Rows) ([]StoredDownload, error) {
	var out []StoredDownload
	for rows.Next() {
		var d StoredDownload
		var next int64
		if err := rows.Scan(&d.ModID, &d.Status, &d.Attempts, &d.LastError, &next, &d.WorkshopID, &d.Name); err != nil {
			return nil, err
		}
		if next > 0 {
			d.NextAttemptAt = time.Unix(next, 0)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
