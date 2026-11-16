package database

import (
	"database/sql"
	"errors"
	"strings"
)

// Problem is one entry in the problems inbox: something that went wrong and that
// an admin should know about. Times are unix seconds; zero means "not yet".
type Problem struct {
	ID          int64  `json:"id"`
	Kind        string `json:"kind"`
	Severity    string `json:"severity"`
	SubjectType string `json:"subjectType"`
	SubjectID   int    `json:"subjectId"`
	SubjectName string `json:"subjectName"`
	DedupKey    string `json:"-"`
	Title       string `json:"title"`
	Detail      string `json:"detail"`
	Data        string `json:"data,omitempty"` // JSON, kind-specific
	FirstAt     int64  `json:"firstAt"`
	LastAt      int64  `json:"lastAt"`
	Count       int    `json:"count"`
	AckedAt     int64  `json:"ackedAt"`
	AckedBy     string `json:"ackedBy"`
	ResolvedAt  int64  `json:"resolvedAt"`
	ResolvedBy  string `json:"resolvedBy"`
}

// MonitorSettings are the thresholds of Ideal's own health checks.
type MonitorSettings struct {
	// LowDiskWarnGB raises a problem when the data folder's disk has less free
	// space than this. 0 turns the check off.
	LowDiskWarnGB int `json:"lowDiskWarnGb"`
	// DiskReserveGB is how much of that disk downloads and installs leave
	// free: one that would cut into it is not started. 0 turns that off.
	DiskReserveGB int `json:"diskReserveGb"`
	// MetricsRetentionDays is how long the servers' history of CPU, memory,
	// frame rate and players is kept.
	MetricsRetentionDays int `json:"metricsRetentionDays"`
}

// Bounds of MetricsRetentionDays.
const (
	MinMetricsRetentionDays     = 1
	MaxMetricsRetentionDays     = 365
	DefaultMetricsRetentionDays = 7
)

// MaxLowDiskWarnGB bounds the low-disk threshold.
const MaxLowDiskWarnGB = 10000

// DefaultDiskReserveGB is the reserve a new install starts with, and
// MaxDiskReserveGB the most that can be set.
const (
	DefaultDiskReserveGB = 2
	MaxDiskReserveGB     = 10000
)

// ErrProblemNotFound means no such problem exists (any more).
var ErrProblemNotFound = errors.New("problem not found")

func migrateProblems() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS problems (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			kind TEXT NOT NULL,
			severity TEXT NOT NULL DEFAULT 'error',
			subject_type TEXT NOT NULL DEFAULT '',
			subject_id INTEGER NOT NULL DEFAULT 0,
			subject_name TEXT NOT NULL DEFAULT '',
			dedup_key TEXT NOT NULL,
			title TEXT NOT NULL,
			detail TEXT NOT NULL DEFAULT '',
			data TEXT NOT NULL DEFAULT '',
			first_at INTEGER NOT NULL,
			last_at INTEGER NOT NULL,
			count INTEGER NOT NULL DEFAULT 1,
			acked_at INTEGER NOT NULL DEFAULT 0,
			acked_by TEXT NOT NULL DEFAULT '',
			resolved_at INTEGER NOT NULL DEFAULT 0,
			resolved_by TEXT NOT NULL DEFAULT ''
		)`,
		// At most one open problem per key, so a repeat folds into it.
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_problems_open ON problems(dedup_key) WHERE resolved_at = 0`,
		`CREATE INDEX IF NOT EXISTS idx_problems_last ON problems(last_at)`,
		`CREATE TABLE IF NOT EXISTS monitor_settings (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			low_disk_warn_gb INTEGER NOT NULL DEFAULT 10
		)`,
		`INSERT OR IGNORE INTO monitor_settings (id) VALUES (1)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`ALTER TABLE monitor_settings ADD COLUMN disk_reserve_gb INTEGER NOT NULL DEFAULT 2`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return err
	}
	if _, err := db.Exec(`ALTER TABLE monitor_settings ADD COLUMN metrics_retention_days INTEGER NOT NULL DEFAULT 7`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return err
	}
	return nil
}

const problemCols = `id, kind, severity, subject_type, subject_id, subject_name, dedup_key,
	title, detail, data, first_at, last_at, count, acked_at, acked_by, resolved_at, resolved_by`

func scanProblem(scan func(...any) error) (*Problem, error) {
	var p Problem
	err := scan(&p.ID, &p.Kind, &p.Severity, &p.SubjectType, &p.SubjectID, &p.SubjectName, &p.DedupKey,
		&p.Title, &p.Detail, &p.Data, &p.FirstAt, &p.LastAt, &p.Count, &p.AckedAt, &p.AckedBy,
		&p.ResolvedAt, &p.ResolvedBy)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// RecordProblem stores an occurrence of a problem. If one with the same key is
// already open, the occurrence folds into it: the text is refreshed and the count
// goes up. reopen clears an acknowledgement, so a repeat shows up as new again.
// created reports whether a new row was made.
func RecordProblem(p Problem, reopen bool) (stored *Problem, created bool, err error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()

	var id int64
	err = tx.QueryRow(`SELECT id FROM problems WHERE dedup_key = ? AND resolved_at = 0`, p.DedupKey).Scan(&id)
	switch {
	case err == sql.ErrNoRows:
		res, err := tx.Exec(`INSERT INTO problems
			(kind, severity, subject_type, subject_id, subject_name, dedup_key, title, detail, data, first_at, last_at, count)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1)`,
			p.Kind, p.Severity, p.SubjectType, p.SubjectID, p.SubjectName, p.DedupKey,
			p.Title, p.Detail, p.Data, p.LastAt, p.LastAt)
		if err != nil {
			return nil, false, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return nil, false, err
		}
		created = true
	case err != nil:
		return nil, false, err
	default:
		query := `UPDATE problems SET severity = ?, subject_name = ?, title = ?, detail = ?, data = ?,
			last_at = ?, count = count + 1`
		if reopen {
			query += `, acked_at = 0, acked_by = ''`
		}
		if _, err := tx.Exec(query+` WHERE id = ?`,
			p.Severity, p.SubjectName, p.Title, p.Detail, p.Data, p.LastAt, id); err != nil {
			return nil, false, err
		}
	}

	stored, err = scanProblem(tx.QueryRow(`SELECT `+problemCols+` FROM problems WHERE id = ?`, id).Scan)
	if err != nil {
		return nil, false, err
	}
	return stored, created, tx.Commit()
}

// ResolveProblemsByKey closes the open problem with this key, if there is one.
// It reports whether anything changed.
func ResolveProblemsByKey(dedupKey, by string, at int64) (bool, error) {
	res, err := db.Exec(`UPDATE problems SET resolved_at = ?, resolved_by = ? WHERE dedup_key = ? AND resolved_at = 0`,
		at, by, dedupKey)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ResolveProblemsBySubject closes every open problem about one subject, for when
// that subject is deleted.
func ResolveProblemsBySubject(subjectType string, subjectID int, by string, at int64) (bool, error) {
	res, err := db.Exec(`UPDATE problems SET resolved_at = ?, resolved_by = ?
		WHERE subject_type = ? AND subject_id = ? AND resolved_at = 0`,
		at, by, subjectType, subjectID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// GetProblem returns one problem, or ErrProblemNotFound.
func GetProblem(id int64) (*Problem, error) {
	p, err := scanProblem(db.QueryRow(`SELECT `+problemCols+` FROM problems WHERE id = ?`, id).Scan)
	if err == sql.ErrNoRows {
		return nil, ErrProblemNotFound
	}
	return p, err
}

// HasOpenProblem reports whether a problem with this key is open.
func HasOpenProblem(dedupKey string) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM problems WHERE dedup_key = ? AND resolved_at = 0`, dedupKey).Scan(&n)
	return n > 0, err
}

// ListProblems returns problems, newest activity first. Open ones only unless
// includeResolved is set.
func ListProblems(includeResolved bool, limit int) ([]Problem, error) {
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	query := `SELECT ` + problemCols + ` FROM problems`
	if !includeResolved {
		query += ` WHERE resolved_at = 0`
	}
	query += ` ORDER BY (resolved_at = 0) DESC, last_at DESC, id DESC LIMIT ?`
	rows, err := db.Query(query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Problem{}
	for rows.Next() {
		p, err := scanProblem(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// AckProblem marks an open problem as seen. It stays in the inbox until resolved.
func AckProblem(id int64, by string, at int64) error {
	_, err := db.Exec(`UPDATE problems SET acked_at = ?, acked_by = ? WHERE id = ? AND resolved_at = 0 AND acked_at = 0`,
		at, by, id)
	return err
}

// DismissProblem closes an open problem by hand.
func DismissProblem(id int64, by string, at int64) error {
	_, err := db.Exec(`UPDATE problems SET resolved_at = ?, resolved_by = ? WHERE id = ? AND resolved_at = 0`,
		at, by, id)
	return err
}

// PruneProblems deletes resolved problems that were closed before the cutoff.
func PruneProblems(resolvedBefore int64) (int64, error) {
	res, err := db.Exec(`DELETE FROM problems WHERE resolved_at > 0 AND resolved_at < ?`, resolvedBefore)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// GetMonitorSettings returns the health-check thresholds.
func GetMonitorSettings() (*MonitorSettings, error) {
	var s MonitorSettings
	err := db.QueryRow(`SELECT low_disk_warn_gb, disk_reserve_gb, metrics_retention_days FROM monitor_settings WHERE id = 1`).
		Scan(&s.LowDiskWarnGB, &s.DiskReserveGB, &s.MetricsRetentionDays)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// SaveMonitorSettings stores the health-check thresholds. Callers validate first.
func SaveMonitorSettings(s MonitorSettings) error {
	_, err := db.Exec(`UPDATE monitor_settings SET low_disk_warn_gb = ?, disk_reserve_gb = ?, metrics_retention_days = ? WHERE id = 1`,
		s.LowDiskWarnGB, s.DiskReserveGB, s.MetricsRetentionDays)
	return err
}
