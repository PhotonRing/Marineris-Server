package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// ImageAnswer is what is known of an image name since the registry was last
// asked: the digest it leads to, or a lasting reason why there is none. Failure
// is why the last try brought no answer; the one before it is then kept.
type ImageAnswer struct {
	Digest, Reason, Failure string
	At                      *time.Time // when the answer was given
}

// SaveImageAnswer records what a registry answered about an image name: a digest
// or a lasting reason. It replaces the last answer.
func (s *Store) SaveImageAnswer(ctx context.Context, image, digest, reason string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO image_checks(image, digest, reason, answered_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (image) DO UPDATE SET digest = excluded.digest, reason = excluded.reason, answered_at = excluded.answered_at, failure = ''`,
		image, digest, reason, s.now())
	return err
}

// SaveImageFailure records that a registry gave no answer this time.
func (s *Store) SaveImageFailure(ctx context.Context, image, failure string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO image_checks(image, failure) VALUES (?, ?)
		ON CONFLICT (image) DO UPDATE SET failure = excluded.failure`, image, failure)
	return err
}

// ImageAnswers returns what is known of every image name.
func (s *Store) ImageAnswers(ctx context.Context) (map[string]ImageAnswer, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT image, digest, reason, failure, answered_at FROM image_checks`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ImageAnswer{}
	for rows.Next() {
		var image string
		var a ImageAnswer
		var at sql.NullTime
		if err := rows.Scan(&image, &a.Digest, &a.Reason, &a.Failure, &at); err != nil {
			return nil, err
		}
		a.At = nullTime(at)
		out[image] = a
	}
	return out, rows.Err()
}

const lastImageCheckKey = "last_image_check"

// EndImageCheck records the end of a check of every stack, and forgets the
// images that are not among those they name.
func (s *Store) EndImageCheck(ctx context.Context, named []string) error {
	images, err := json.Marshal(append([]string{}, named...)) // [], never null
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM image_checks WHERE image NOT IN (SELECT value FROM json_each(?))`, string(images)); err != nil {
			return err
		}
		return saveTime(ctx, tx, lastImageCheckKey, s.now())
	})
}

// LastImageCheck returns when the last check of every stack ended; nil before
// the first.
func (s *Store) LastImageCheck(ctx context.Context) (*time.Time, error) {
	return s.savedTime(ctx, lastImageCheckKey)
}

const dailyCheckKey = "daily_check"

// EndDailyCheck records that no daily check due before now is still to be made:
// one has just ended, or its time was changed.
func (s *Store) EndDailyCheck(ctx context.Context) error {
	return saveTime(ctx, s.db, dailyCheckKey, s.now())
}

// DailyCheck returns the time EndDailyCheck recorded; nil before the first.
func (s *Store) DailyCheck(ctx context.Context) (*time.Time, error) {
	return s.savedTime(ctx, dailyCheckKey)
}

func saveTime(ctx context.Context, db execer, key string, at time.Time) error {
	_, err := db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, at.Format(time.RFC3339Nano))
	return err
}

func (s *Store) savedTime(ctx context.Context, key string) (*time.Time, error) {
	var at string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	return &t, err
}
