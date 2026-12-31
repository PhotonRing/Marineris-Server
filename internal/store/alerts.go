package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// The levels of an Alert.
const (
	AlertCritical = "critical"
	AlertWarning  = "warning"
)

// Why an Alert closed.
const (
	// ClosedEnded: the problem ended, or what it was about is gone.
	ClosedEnded = "ended"
	// ClosedByHand: an Administrator closed it (Alert.ClosedBy).
	ClosedByHand = "by_hand"
	// ClosedTypeOff and ClosedLeftOut: the settings no longer want it, because of
	// its type or of its service. The problem may go on.
	ClosedTypeOff = "type_off"
	ClosedLeftOut = "left_out"
)

// Alert is a problem on the server, open until ClosedAt.
type Alert struct {
	// ID never changes, from the opening on.
	ID string
	// Kind and Subject are what it is about: the kind of thing, and its name.
	Kind, Subject string
	Type          string
	Level         string
	Figures       AlertFigures
	OpenedAt      time.Time
	// MutedAt and MutedBy, a Username, are set while it is muted, and stay once it
	// closes: nothing is sent about that either.
	MutedAt *time.Time
	MutedBy string
	// ClosedWhy is one of the Closed codes; ClosedBy the Username of who closed
	// it, or "".
	ClosedAt            *time.Time
	ClosedWhy, ClosedBy string
}

// Muted tells whether an Administrator silenced it.
func (a Alert) Muted() bool { return a.MutedAt != nil }

// AlertFigures are the few values an Alert tells. Never an error text.
type AlertFigures struct {
	// Percent is how full a disk or the memory is, without its decimals.
	Percent int `json:"percent,omitempty"`
	// Stack is the one it is about, if any: that stack then has a mark.
	Stack string `json:"stack,omitempty"`
	// Container is the name of the one it is about, of a service that may have several.
	Container string `json:"container,omitempty"`
	// Reason tells apart what may be wrong: one of Marineris's own codes.
	Reason string `json:"reason,omitempty"`
	// Name is that of a webhook, whose subject is a number.
	Name string `json:"name,omitempty"`
	// Status is the code of the last refusal of a Destination.
	Status int `json:"status,omitempty"`
	// ExitCode is that of a container that ended.
	ExitCode int `json:"exit_code,omitempty"`
	// OutOfMemory: it ended because its memory was exhausted.
	OutOfMemory bool `json:"out_of_memory,omitempty"`
	// Unseen: it ended while nobody watched, so why is not known.
	Unseen bool `json:"unseen,omitempty"`
	// Share is the volume of the Network share that could not be mounted, for a
	// container that did not start because of it. The others say nothing then.
	Share string `json:"share,omitempty"`
	// Ends is the end of a certificate, in UTC; Expired once it has passed.
	Ends    time.Time `json:"ends,omitzero"`
	Expired bool      `json:"expired,omitempty"`
}

const alertCols = `id, kind, subject, type, level, figures, opened_at, muted_at, muted_by, closed_at, closed_why, closed_by`

// OpenAlerts returns the Alerts that are not closed.
func (s *Store) OpenAlerts(ctx context.Context) ([]Alert, error) {
	return s.listAlerts(ctx, `SELECT `+alertCols+` FROM alerts WHERE closed_at IS NULL`)
}

// ClosedAlerts returns so many of the closed Alerts after the first ones, the
// last closed first.
func (s *Store) ClosedAlerts(ctx context.Context, first, count int) ([]Alert, error) {
	return s.listAlerts(ctx, `SELECT `+alertCols+` FROM alerts WHERE closed_at IS NOT NULL ORDER BY closed_at DESC, opened_at DESC, id LIMIT ? OFFSET ?`, count, first)
}

// CountClosedAlerts tells how many Alerts are closed.
func (s *Store) CountClosedAlerts(ctx context.Context) (n int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM alerts WHERE closed_at IS NOT NULL`).Scan(&n)
	return n, err
}

// DeleteAlertsClosedBefore forgets the Alerts closed before a time.
func (s *Store) DeleteAlertsClosedBefore(ctx context.Context, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM alerts WHERE closed_at < ?`, at.UTC())
	return err
}

// renameInHistory makes the closed Alerts of a stack follow its new name. Their
// subject is its name, or begins with it and a "/".
func renameInHistory(ctx context.Context, tx *sql.Tx, from, to string) error {
	_, err := tx.ExecContext(ctx, `UPDATE alerts SET figures = json_set(figures, '$.stack', ?1),
		subject = CASE WHEN subject = ?2 OR substr(subject, 1, length(?2) + 1) = ?2 || '/' THEN ?1 || substr(subject, length(?2) + 1) ELSE subject END
		WHERE closed_at IS NOT NULL AND json_extract(figures, '$.stack') = ?2`, to, from)
	return err
}

// leaveInHistory keeps the closed Alerts of a deleted stack under its last name,
// apart from a later stack of that name.
func leaveInHistory(ctx context.Context, tx *sql.Tx, stack string) error {
	_, err := tx.ExecContext(ctx, `UPDATE alerts SET figures = json_remove(figures, '$.stack')
		WHERE closed_at IS NOT NULL AND json_extract(figures, '$.stack') = ?`, stack)
	return err
}

func (s *Store) listAlerts(ctx context.Context, query string, args ...any) ([]Alert, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Alert
	for rows.Next() {
		var a Alert
		var figures string
		var muted, closed sql.NullTime
		if err := rows.Scan(&a.ID, &a.Kind, &a.Subject, &a.Type, &a.Level, &figures, &a.OpenedAt, &muted, &a.MutedBy, &closed, &a.ClosedWhy, &a.ClosedBy); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(figures), &a.Figures); err != nil {
			return nil, err
		}
		a.OpenedAt, a.MutedAt, a.ClosedAt = a.OpenedAt.UTC(), nullTime(muted), nullTime(closed)
		out = append(out, a)
	}
	return out, rows.Err()
}

// SaveAlerts writes Alerts as they are now, new or not: all of them or none.
func (s *Store) SaveAlerts(ctx context.Context, alerts []Alert) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, a := range alerts {
			figures, err := json.Marshal(a.Figures)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO alerts(`+alertCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (id) DO UPDATE SET subject = excluded.subject, type = excluded.type, level = excluded.level, figures = excluded.figures,
					muted_at = excluded.muted_at, muted_by = excluded.muted_by, closed_at = excluded.closed_at, closed_why = excluded.closed_why, closed_by = excluded.closed_by`,
				a.ID, a.Kind, a.Subject, a.Type, a.Level, string(figures), a.OpenedAt, a.MutedAt, a.MutedBy, a.ClosedAt, a.ClosedWhy, a.ClosedBy); err != nil {
				return err
			}
		}
		return nil
	})
}
