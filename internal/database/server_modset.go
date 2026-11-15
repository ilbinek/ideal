package database

// Where a Workshop mod on a server's list came from. A custom path has the
// source ServerModSourceCustom.
const (
	// ServerModSourceModset marks a mod the server got from its modset, when
	// the modset was chosen or through "Sync from modset".
	ServerModSourceModset = "modset"
	// ServerModSourceManual marks a mod someone added to the server by hand.
	ServerModSourceManual = "manual"
)

// normalizeServerModSource returns the source to store for one list entry.
func normalizeServerModSource(m ServerMod) string {
	if m.ModID == nil {
		if m.CustomPath != "" {
			return ServerModSourceCustom
		}
		return ""
	}
	if m.Source == ServerModSourceModset {
		return ServerModSourceModset
	}
	return ServerModSourceManual
}

// tagServerModSources gives every Workshop mod on a server's list that has no
// source yet one: "modset" when the server's modset holds the mod, "manual"
// otherwise. Lists written before sources existed carry none.
//
// A mod that came from the modset and has left it since is tagged "manual",
// which is the careful reading: the sync preview then offers its removal
// without ticking it.
func tagServerModSources() error {
	_, err := db.Exec(`
		UPDATE server_mods SET source = CASE WHEN EXISTS (
			SELECT 1 FROM servers s
			INNER JOIN modset_mods mm ON mm.modset_id = s.modset_id
			WHERE s.id = server_mods.server_id AND mm.mod_id = server_mods.mod_id
		) THEN ? ELSE ? END
		WHERE mod_id IS NOT NULL AND COALESCE(source, '') NOT IN (?, ?)`,
		ServerModSourceModset, ServerModSourceManual, ServerModSourceModset, ServerModSourceManual)
	return err
}

// ServerRef names a server.
type ServerRef struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// ServersPinning returns the servers that run from a mod's or a branch's
// files right now. A server pins its content when it starts and lets go when
// it has stopped.
func ServersPinning(kind string, refID int) ([]ServerRef, error) {
	rows, err := db.Query(`
		SELECT DISTINCT s.id, s.name
		FROM server_content_pins p
		INNER JOIN servers s ON s.id = p.server_id
		WHERE p.kind = ? AND p.ref_id = ?
		ORDER BY s.name`, kind, refID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ServerRef
	for rows.Next() {
		var s ServerRef
		if err := rows.Scan(&s.ID, &s.Name); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// CountServersOnBranch returns how many servers are set to run a branch.
func CountServersOnBranch(branchID int) (int, error) {
	var n int
	err := db.QueryRow("SELECT COUNT(*) FROM servers WHERE branch_id = ?", branchID).Scan(&n)
	return n, err
}
