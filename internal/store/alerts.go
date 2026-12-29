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
	ClosedAt      *time.Time
}

// AlertFigures are the few values an Alert tells. Never an error text.
type AlertFigures struct {
	// Percent is how full a disk is, without its decimals.
	Percent int `json:"percent,omitempty"`
	// Stack is the one it is about, if any: that stack then has a mark.
	Stack string `json:"stack,omitempty"`
	// Reason tells apart what may be wrong: one of Marineris's own codes.
	Reason string `json:"reason,omitempty"`
	// ExitCode is that of a container that ended.
	ExitCode int `json:"exit_code,omitempty"`
	// Ends is the end of a certificate, in UTC; Expired once it has passed.
	Ends    time.Time `json:"ends,omitzero"`
	Expired bool      `json:"expired,omitempty"`
}

// OpenAlerts returns the Alerts that are not closed.
func (s *Store) OpenAlerts(ctx context.Context) ([]Alert, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, subject, type, level, figures, opened_at, closed_at FROM alerts WHERE closed_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Alert
	for rows.Next() {
		var a Alert
		var figures string
		var closed sql.NullTime
		if err := rows.Scan(&a.ID, &a.Kind, &a.Subject, &a.Type, &a.Level, &figures, &a.OpenedAt, &closed); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(figures), &a.Figures); err != nil {
			return nil, err
		}
		a.OpenedAt, a.ClosedAt = a.OpenedAt.UTC(), nullTime(closed)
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
			if _, err := tx.ExecContext(ctx, `INSERT INTO alerts(id, kind, subject, type, level, figures, opened_at, closed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (id) DO UPDATE SET subject = excluded.subject, type = excluded.type, level = excluded.level, figures = excluded.figures, closed_at = excluded.closed_at`,
				a.ID, a.Kind, a.Subject, a.Type, a.Level, string(figures), a.OpenedAt, a.ClosedAt); err != nil {
				return err
			}
		}
		return nil
	})
}
