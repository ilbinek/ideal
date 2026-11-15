package database

import (
	"database/sql"
	"errors"
	"strings"
)

// AgentSettings are the settings of the server add-on that hold for all servers.
type AgentSettings struct {
	// ListenPort is the loopback port the add-on reports to. Ideal picks a
	// free one on first use and keeps it, so that servers which outlive a
	// restart of Ideal find it again. 0 means none picked yet.
	ListenPort int `json:"listenPort"`
	// PlayerLogDays is how long the player log is kept.
	PlayerLogDays int `json:"playerLogDays"`
	// FrozenAfterSec is how long a server in a mission may go without a sign
	// of its game loop before it is marked as frozen.
	FrozenAfterSec int `json:"frozenAfterSec"`
}

// Bounds of FrozenAfterSec.
const (
	MinFrozenAfterSec = 60
	MaxFrozenAfterSec = 3600
)

func migrateAgent() error {
	stmts := []string{
		// The token a server proves itself with, as a hash: the token itself
		// only ever exists in the server process's environment.
		`CREATE TABLE IF NOT EXISTS server_agent (
			server_id INTEGER PRIMARY KEY,
			token_hash TEXT NOT NULL,
			issued_at INTEGER NOT NULL,
			FOREIGN KEY (server_id) REFERENCES servers(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_server_agent_token ON server_agent(token_hash)`,
		`CREATE TABLE IF NOT EXISTS agent_settings (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			listen_port INTEGER NOT NULL DEFAULT 0,
			player_log_days INTEGER NOT NULL DEFAULT 90,
			frozen_after_sec INTEGER NOT NULL DEFAULT 300
		)`,
		`INSERT OR IGNORE INTO agent_settings (id) VALUES (1)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`ALTER TABLE servers ADD COLUMN agent_enabled BOOLEAN NOT NULL DEFAULT 1`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column name") {
		return err
	}
	return nil
}

// ServerAgentEnabled reports whether the add-on is switched on for a server.
// It is on unless someone switched it off.
func ServerAgentEnabled(serverID int) (bool, error) {
	var on bool
	err := db.QueryRow(`SELECT COALESCE(agent_enabled, 1) FROM servers WHERE id = ?`, serverID).Scan(&on)
	return on, err
}

// AgentEnabledByServer returns the switch for every server.
func AgentEnabledByServer() (map[int]bool, error) {
	rows, err := db.Query(`SELECT id, COALESCE(agent_enabled, 1) FROM servers`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var id int
		var on bool
		if err := rows.Scan(&id, &on); err != nil {
			return nil, err
		}
		out[id] = on
	}
	return out, rows.Err()
}

// SetServerAgentEnabled switches the add-on on or off for a server. It takes
// effect at the server's next start.
func SetServerAgentEnabled(serverID int, on bool) error {
	res, err := db.Exec(`UPDATE servers SET agent_enabled = ? WHERE id = ?`, on, serverID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetAgentToken records the hash of the token a server was launched with,
// replacing that of its previous launch.
func SetAgentToken(serverID int, tokenHash string, issuedAt int64) error {
	_, err := db.Exec(`
		INSERT INTO server_agent (server_id, token_hash, issued_at) VALUES (?, ?, ?)
		ON CONFLICT(server_id) DO UPDATE SET token_hash = excluded.token_hash, issued_at = excluded.issued_at`,
		serverID, tokenHash, issuedAt)
	return err
}

// ClearAgentToken forgets a server's token: nothing can report as that server
// until it is launched again.
func ClearAgentToken(serverID int) error {
	_, err := db.Exec(`DELETE FROM server_agent WHERE server_id = ?`, serverID)
	return err
}

// ErrNoSuchAgentToken means no server was launched with a token of this hash.
var ErrNoSuchAgentToken = errors.New("no server has this token")

// AgentServerByTokenHash returns the server that was launched with the token
// of the given hash.
func AgentServerByTokenHash(tokenHash string) (int, error) {
	var id int
	err := db.QueryRow(`SELECT server_id FROM server_agent WHERE token_hash = ?`, tokenHash).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoSuchAgentToken
	}
	return id, err
}

// GetAgentSettings returns the add-on's settings.
func GetAgentSettings() (*AgentSettings, error) {
	var s AgentSettings
	err := db.QueryRow(`SELECT listen_port, player_log_days, frozen_after_sec FROM agent_settings WHERE id = 1`).
		Scan(&s.ListenPort, &s.PlayerLogDays, &s.FrozenAfterSec)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// SetAgentListenPort stores the port the listener settled on.
func SetAgentListenPort(port int) error {
	_, err := db.Exec(`UPDATE agent_settings SET listen_port = ? WHERE id = 1`, port)
	return err
}

// SetAgentFrozenAfter stores how long a server may go without a tick.
func SetAgentFrozenAfter(seconds int) error {
	_, err := db.Exec(`UPDATE agent_settings SET frozen_after_sec = ? WHERE id = 1`, seconds)
	return err
}
