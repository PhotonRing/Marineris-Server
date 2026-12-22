package store

import (
	"context"
	"database/sql"
	"time"
)

// Override is the patch kept over a component's generated configuration.
// Its text and the reason of its suspension (which may quote it) are sealed:
// only package configmgr opens them, and neither is ever serialised.
type Override struct {
	Component       string    `json:"-"`
	Text            string    `json:"-"`
	UpdatedBy       string    `json:"updated_by"`
	UpdatedAt       time.Time `json:"updated_at"`
	Suspended       bool      `json:"suspended"`
	SuspendedReason string    `json:"-"`
}

const overrideCols = `component, text, updated_by, updated_at, suspended, suspended_reason`

func scanOverride(row interface{ Scan(...any) error }) (*Override, error) {
	var o Override
	if err := row.Scan(&o.Component, &o.Text, &o.UpdatedBy, &o.UpdatedAt, &o.Suspended, &o.SuspendedReason); err != nil {
		return nil, notFound(err)
	}
	return &o, nil
}

// GetOverride returns the Override of a component, or ErrNotFound.
func (s *Store) GetOverride(ctx context.Context, component string) (*Override, error) {
	return scanOverride(s.db.QueryRowContext(ctx, `SELECT `+overrideCols+` FROM overrides WHERE component = ?`, component))
}

// ListOverrides returns every Override.
func (s *Store) ListOverrides(ctx context.Context) ([]*Override, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+overrideCols+` FROM overrides ORDER BY component`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Override
	for rows.Next() {
		o, err := scanOverride(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// PutOverride stores a component's (sealed) Override in place of the previous
// one, not suspended.
func (s *Store) PutOverride(ctx context.Context, component, sealed, actor string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO overrides(component, text, updated_by, updated_at) VALUES (?, ?, ?, ?)`,
		component, sealed, actor, s.now())
	return err
}

// DeleteOverride removes a component's Override.
func (s *Store) DeleteOverride(ctx context.Context, component string) error {
	return s.execOne(ctx, `DELETE FROM overrides WHERE component = ?`, component)
}

// SuspendOverride marks a component's Override as suspended, for a (sealed)
// reason.
func (s *Store) SuspendOverride(ctx context.Context, component, sealedReason string) error {
	return s.execOne(ctx, `UPDATE overrides SET suspended = 1, suspended_reason = ? WHERE component = ?`, sealedReason, component)
}

// ReinstateOverride ends the suspension of a component's Override.
func (s *Store) ReinstateOverride(ctx context.Context, component string) error {
	return s.execOne(ctx, `UPDATE overrides SET suspended = 0, suspended_reason = '' WHERE component = ?`, component)
}

// RestoreInputs puts back a component's Override as given (none when its Text
// is empty) and, unless nil, the Authelia settings: both or neither.
func (s *Store) RestoreInputs(ctx context.Context, o Override, settings *AutheliaSettings) error {
	if o.UpdatedAt.IsZero() {
		o.UpdatedAt = s.now()
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM overrides WHERE component = ?`, o.Component); err != nil {
			return err
		}
		if o.Text != "" {
			if _, err := tx.ExecContext(ctx, `INSERT INTO overrides(`+overrideCols+`) VALUES (?, ?, ?, ?, ?, ?)`,
				o.Component, o.Text, o.UpdatedBy, o.UpdatedAt, o.Suspended, o.SuspendedReason); err != nil {
				return err
			}
		}
		if settings == nil {
			return nil
		}
		_, err := updateSettings(ctx, tx, func(st *Settings) error {
			st.Authelia = *settings
			return nil
		})
		return err
	})
}
