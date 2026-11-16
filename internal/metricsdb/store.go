// Package metricsdb keeps the history of what each server used and how it
// ran: CPU, memory, frame rate and players over time.
//
// It has a database file of its own, ideal-metrics.db. Ideal's main database
// works through one connection, and writing a row per server every few
// seconds, or folding a day of them into averages, would stand in the way of
// everything else that waits for that connection. Nothing in this file is
// needed to run a server: losing it loses the charts and nothing more.
package metricsdb

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

const (
	// SampleEvery is how often a running server is measured.
	SampleEvery = 15 * time.Second
	// rawFor is how long the single measurements are kept. Older times are
	// answered from the averages.
	rawFor = 24 * time.Hour
	// bucket is the span one average covers, in seconds.
	bucket = 300
	// rawSpan is the longest stretch of time answered with single
	// measurements; a longer one would be more points than a chart can show.
	rawSpan = 6 * time.Hour
)

// Sample is one measurement of one server.
type Sample struct {
	ServerID int
	At       int64 // unix seconds
	// CPU is the process's use in percent of one core, Mem its memory in bytes.
	CPU float64
	Mem uint64
	// What the server add-on reports; nil when it does not, which is not zero.
	FPS, FPSMin *float64
	Players     *int
}

// Point is one point of a chart: a measurement, or the average of the
// measurements of five minutes.
type Point struct {
	T   int64   `json:"t"`
	CPU float64 `json:"cpu"`
	Mem int64   `json:"mem"`
	// CPUMax and MemMax are the highest values within an average; absent for
	// a single measurement, which is its own highest value.
	CPUMax *float64 `json:"cpuMax,omitempty"`
	MemMax *int64   `json:"memMax,omitempty"`
	// FPS is the frame rate (averaged), FPSMin the lowest the server reported.
	FPS    *float64 `json:"fps"`
	FPSMin *float64 `json:"fpsMin"`
	// Players is the number of players; within an average, the most there were.
	Players *float64 `json:"players"`
}

// Store is the history file.
type Store struct {
	db *sql.DB
}

const schemaRaw = `CREATE TABLE IF NOT EXISTS samples_raw (
	server_id INTEGER NOT NULL,
	at INTEGER NOT NULL,
	cpu REAL NOT NULL,
	mem INTEGER NOT NULL,
	fps REAL,
	fps_min REAL,
	players INTEGER,
	PRIMARY KEY (server_id, at)
) WITHOUT ROWID`

const schemaAverages = `CREATE TABLE IF NOT EXISTS samples_5m (
	server_id INTEGER NOT NULL,
	at INTEGER NOT NULL,
	cpu_avg REAL NOT NULL,
	cpu_max REAL NOT NULL,
	mem_avg INTEGER NOT NULL,
	mem_max INTEGER NOT NULL,
	fps_avg REAL,
	fps_min REAL,
	players_max INTEGER,
	PRIMARY KEY (server_id, at)
) WITHOUT ROWID`

// Open opens the history file at path, creating it when it is not there.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite3", path+"?_busy_timeout=10000&_journal_mode=WAL&_synchronous=NORMAL")
	if err != nil {
		return nil, err
	}
	// One writer; with the write-ahead log a chart can be read meanwhile.
	db.SetMaxOpenConns(2)
	for _, stmt := range []string{schemaRaw, schemaAverages} {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			return nil, fmt.Errorf("prepare %s: %w", path, err)
		}
	}
	return &Store{db: db}, nil
}

// Close closes the file.
func (s *Store) Close() error { return s.db.Close() }

const insertRaw = "INSERT OR REPLACE INTO samples_raw (server_id, at, cpu, mem, fps, fps_min, players) VALUES (?, ?, ?, ?, ?, ?, ?)"

// Add stores measurements. A second measurement of a server for the same
// second replaces the first.
func (s *Store) Add(samples []Sample) error {
	if len(samples) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(insertRaw)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, m := range samples {
		if _, err := stmt.Exec(m.ServerID, m.At, m.CPU, int64(m.Mem), m.FPS, m.FPSMin, m.Players); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const rollupAverages = `
INSERT OR REPLACE INTO samples_5m (server_id, at, cpu_avg, cpu_max, mem_avg, mem_max, fps_avg, fps_min, players_max)
SELECT server_id, (at / ?) * ?, AVG(cpu), MAX(cpu), CAST(AVG(mem) AS INTEGER), MAX(mem),
       AVG(fps), MIN(fps_min), MAX(players)
FROM samples_raw WHERE at >= ?
GROUP BY server_id, at / ?`

// Rollup folds the single measurements into five-minute averages. It redoes
// the newest average it has and everything after it, so calling it while a
// span of five minutes is still filling keeps that average up to date.
func (s *Store) Rollup() error {
	var since sql.NullInt64
	if err := s.db.QueryRow("SELECT MAX(at) FROM samples_5m").Scan(&since); err != nil {
		return err
	}
	_, err := s.db.Exec(rollupAverages, bucket, bucket, since.Int64, bucket)
	return err
}

// Prune deletes single measurements older than a day, averages older than
// keepDays, and everything of servers that are not in servers any more. A nil
// servers means the list is not known, and nothing is deleted on its account.
func (s *Store) Prune(now time.Time, keepDays int, servers []int) error {
	if _, err := s.db.Exec("DELETE FROM samples_raw WHERE at < ?", now.Add(-rawFor).Unix()); err != nil {
		return err
	}
	if keepDays > 0 {
		cutoff := now.Add(-time.Duration(keepDays) * 24 * time.Hour).Unix()
		if _, err := s.db.Exec("DELETE FROM samples_5m WHERE at < ?", cutoff); err != nil {
			return err
		}
	}
	if servers == nil {
		return nil
	}
	// The ids are numbers of our own; -1 keeps the list from being empty.
	ids := []string{"-1"}
	for _, id := range servers {
		ids = append(ids, fmt.Sprint(id))
	}
	in := strings.Join(ids, ",")
	for _, table := range []string{"samples_raw", "samples_5m"} {
		if _, err := s.db.Exec("DELETE FROM " + table + " WHERE server_id NOT IN (" + in + ")"); err != nil {
			return err
		}
	}
	return nil
}

const (
	selectRaw = `SELECT at, cpu, mem, fps, fps_min, players FROM samples_raw
		WHERE server_id = ? AND at >= ? AND at <= ? ORDER BY at`
	selectAverages = `SELECT at, cpu_avg, cpu_max, mem_avg, mem_max, fps_avg, fps_min, players_max FROM samples_5m
		WHERE server_id = ? AND at >= ? AND at <= ? ORDER BY at`
)

// Query returns a server's history between two times (unix seconds), oldest
// first, and the seconds between its points: single measurements for a short
// and recent stretch, five-minute averages otherwise.
func (s *Store) Query(serverID int, from, to int64, now time.Time) (resolution int, points []Point, err error) {
	points = []Point{}
	if to-from <= int64(rawSpan/time.Second) && from >= now.Add(-rawFor+time.Hour).Unix() {
		rows, err := s.db.Query(selectRaw, serverID, from, to)
		if err != nil {
			return 0, nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var p Point
			var fps, fpsMin, players sql.NullFloat64
			if err := rows.Scan(&p.T, &p.CPU, &p.Mem, &fps, &fpsMin, &players); err != nil {
				return 0, nil, err
			}
			p.FPS, p.FPSMin, p.Players = nullable(fps), nullable(fpsMin), nullable(players)
			points = append(points, p)
		}
		return int(SampleEvery / time.Second), points, rows.Err()
	}

	rows, err := s.db.Query(selectAverages, serverID, from-from%bucket, to)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p Point
		var cpuMax float64
		var memMax int64
		var fps, fpsMin, players sql.NullFloat64
		if err := rows.Scan(&p.T, &p.CPU, &cpuMax, &p.Mem, &memMax, &fps, &fpsMin, &players); err != nil {
			return 0, nil, err
		}
		p.CPUMax, p.MemMax = &cpuMax, &memMax
		p.FPS, p.FPSMin, p.Players = nullable(fps), nullable(fpsMin), nullable(players)
		points = append(points, p)
	}
	return bucket, points, rows.Err()
}

func nullable(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	return &v.Float64
}
