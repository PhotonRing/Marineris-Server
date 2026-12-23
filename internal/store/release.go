package store

import (
	"context"
	"database/sql"
	"errors"
)

// The versions of Marineris the notice of a new one depends on, as "0.2.8".
const (
	latestReleaseKey = "latest_release"
	hiddenReleaseKey = "hidden_release"
)

// Releases are the latest version known to be released, and the one whose
// notice an Administrator hid; "" when there is none.
type Releases struct{ Latest, Hidden string }

// Releases returns what is known of Marineris's own releases.
func (s *Store) Releases(ctx context.Context) (Releases, error) {
	latest, err := s.savedText(ctx, latestReleaseKey)
	if err != nil {
		return Releases{}, err
	}
	hidden, err := s.savedText(ctx, hiddenReleaseKey)
	return Releases{Latest: latest, Hidden: hidden}, err
}

// SaveLatestRelease records the latest version released.
func (s *Store) SaveLatestRelease(ctx context.Context, version string) error {
	return saveText(ctx, s.db, latestReleaseKey, version)
}

// HideRelease records that the notice of a version was hidden.
func (s *Store) HideRelease(ctx context.Context, version string) error {
	return saveText(ctx, s.db, hiddenReleaseKey, version)
}

func saveText(ctx context.Context, db execer, key, value string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// savedText is what saveText saved; "" when nothing was.
func (s *Store) savedText(ctx context.Context, key string) (string, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}
