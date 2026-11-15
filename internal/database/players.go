package database

import (
	"strings"
)

// The player log: who was connected to which server, from when to when. It is
// written from what the server add-on reports, kept per server, and pruned
// after agent_settings.player_log_days.
//
// It holds names and Steam ids of people. It is shown to a server's admins and
// to nobody else, and nothing in Ideal sends it anywhere.

// Why a player's stay ended.
const (
	LeftByThemselves = "left"           // they disconnected
	LeftKicked       = "kicked"         // someone kicked them through Ideal
	LeftBanned       = "banned"         // someone banned them through Ideal
	LeftServerDown   = "server_stopped" // the server stopped or exited
	// LeftUnseen means Ideal did not see them go: it was not running, or the
	// server's add-on was not connected. The time is when Ideal noticed.
	LeftUnseen = "unseen"
)

// Bounds of the days the player log is kept.
const (
	MinPlayerLogDays = 1
	MaxPlayerLogDays = 3650
)

// PlayerSession is one stay of one player on one server.
type PlayerSession struct {
	ID       int64  `json:"id"`
	ServerID int    `json:"serverId"`
	UID      string `json:"uid"`
	Name     string `json:"name"`
	// JoinedAt and LeftAt are unix seconds; LeftAt is 0 while they are connected.
	JoinedAt int64 `json:"joinedAt"`
	LeftAt   int64 `json:"leftAt"`
	// Mission is the mission that ran when they joined.
	Mission string `json:"mission"`
	// Reason is one of the Left constants, empty while they are connected.
	Reason string `json:"reason"`
}

func migratePlayers() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS player_sessions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			server_id INTEGER NOT NULL,
			steam_uid TEXT NOT NULL,
			name TEXT NOT NULL,
			joined_at INTEGER NOT NULL,
			left_at INTEGER NOT NULL DEFAULT 0,
			mission TEXT NOT NULL DEFAULT '',
			close_reason TEXT NOT NULL DEFAULT '',
			FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_player_sessions_server ON player_sessions(server_id, id)`,
		// One open stay per player and server; also what finds it to close it.
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_player_sessions_open ON player_sessions(server_id, steam_uid) WHERE left_at = 0`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

// OpenPlayerSession records that a player is on a server from now. A player
// who already has an open stay there keeps it; only their name is brought up
// to date.
func OpenPlayerSession(serverID int, uid, name, mission string, at int64) error {
	_, err := db.Exec(`
		INSERT INTO player_sessions (server_id, steam_uid, name, joined_at, mission) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(server_id, steam_uid) WHERE left_at = 0 DO UPDATE SET name = excluded.name`,
		serverID, uid, name, at, mission)
	return err
}

// ClosePlayerSession ends a player's open stay on a server, if they have one.
func ClosePlayerSession(serverID int, uid string, at int64, reason string) error {
	_, err := db.Exec(`
		UPDATE player_sessions SET left_at = MAX(?, joined_at + 1), close_reason = ?
		WHERE server_id = ? AND steam_uid = ? AND left_at = 0`,
		at, reason, serverID, uid)
	return err
}

// CloseServerPlayerSessions ends every open stay on a server.
func CloseServerPlayerSessions(serverID int, at int64, reason string) error {
	_, err := db.Exec(`
		UPDATE player_sessions SET left_at = MAX(?, joined_at + 1), close_reason = ?
		WHERE server_id = ? AND left_at = 0`,
		at, reason, serverID)
	return err
}

// OpenPlayerSessions returns the open stays on a server, by Steam id.
func OpenPlayerSessions(serverID int) (map[string]PlayerSession, error) {
	rows, err := db.Query(`
		SELECT id, server_id, steam_uid, name, joined_at, left_at, mission, close_reason
		FROM player_sessions WHERE server_id = ? AND left_at = 0`, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]PlayerSession{}
	for rows.Next() {
		var s PlayerSession
		if err := rows.Scan(&s.ID, &s.ServerID, &s.UID, &s.Name, &s.JoinedAt, &s.LeftAt, &s.Mission, &s.Reason); err != nil {
			return nil, err
		}
		out[s.UID] = s
	}
	return out, rows.Err()
}

// maxPlayerLogPage bounds one page of the log.
const maxPlayerLogPage = 200

// ListPlayerSessions returns a server's player log, newest first. Pass the
// last id seen as before for the next page, or 0 for the newest. search, when
// not empty, keeps the stays whose name contains it or whose Steam id starts
// with it.
func ListPlayerSessions(serverID, limit int, before int64, search string) ([]PlayerSession, error) {
	if limit <= 0 || limit > maxPlayerLogPage {
		limit = 50
	}
	query := `SELECT id, server_id, steam_uid, name, joined_at, left_at, mission, close_reason
		FROM player_sessions WHERE server_id = ?`
	args := []any{serverID}
	if before > 0 {
		query += ` AND id < ?`
		args = append(args, before)
	}
	if search = strings.TrimSpace(search); search != "" {
		// The wildcards of LIKE are taken as the characters they are.
		esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(search)
		query += ` AND (name LIKE ? ESCAPE '\' OR steam_uid LIKE ? ESCAPE '\')`
		args = append(args, "%"+esc+"%", esc+"%")
	}
	query += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlayerSession{}
	for rows.Next() {
		var s PlayerSession
		if err := rows.Scan(&s.ID, &s.ServerID, &s.UID, &s.Name, &s.JoinedAt, &s.LeftAt, &s.Mission, &s.Reason); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// PrunePlayerSessions deletes the stays that ended before cutoff (unix
// seconds), and returns how many went. Open stays are never pruned.
func PrunePlayerSessions(cutoff int64) (int64, error) {
	res, err := db.Exec(`DELETE FROM player_sessions WHERE left_at != 0 AND left_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// SetAgentPlayerLogDays stores how many days the player log is kept.
func SetAgentPlayerLogDays(days int) error {
	_, err := db.Exec(`UPDATE agent_settings SET player_log_days = ? WHERE id = 1`, days)
	return err
}
