package database

import "encoding/json"

// MaxSiteURLs caps how many addresses an installation can be reached under.
const MaxSiteURLs = 5

func migrateSite() error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS site_settings (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			site_urls TEXT NOT NULL DEFAULT '[]'
		)`); err != nil {
		return err
	}
	_, err := db.Exec(`INSERT OR IGNORE INTO site_settings (id) VALUES (1)`)
	return err
}

// GetSiteURLs returns the addresses this installation is reached under, as
// origins such as https://ideal.example.com. Steam sign-in is only offered and
// accepted for these. The list is empty until a full admin sets it.
func GetSiteURLs() ([]string, error) {
	var raw string
	if err := db.QueryRow(`SELECT site_urls FROM site_settings WHERE id = 1`).Scan(&raw); err != nil {
		return nil, err
	}
	urls := []string{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &urls); err != nil {
			return nil, err
		}
	}
	return urls, nil
}

// SaveSiteURLs stores the addresses. Callers normalise and validate them first.
func SaveSiteURLs(urls []string) error {
	if urls == nil {
		urls = []string{}
	}
	raw, err := json.Marshal(urls)
	if err != nil {
		return err
	}
	_, err = db.Exec(`UPDATE site_settings SET site_urls = ? WHERE id = 1`, string(raw))
	return err
}
