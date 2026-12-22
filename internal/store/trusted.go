package store

import (
	"context"
	"database/sql"
	"time"
)

// TrustedAddress is an address or a range that CrowdSec never bans. Two of
// them may overlap; the same one is never there twice (ErrConflict).
type TrustedAddress struct {
	ID int64 `json:"id"`
	// Address is in the canonical form of validate.AddressRange.
	Address string `json:"address"`
	Note    string `json:"note"`
	// EndsAt is when it stops being trusted; nil for never.
	EndsAt    *time.Time `json:"ends_at"`
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

const trustedCols = `id, address, note, ends_at, created_by, created_at, updated_at`

// trustedAddresses runs a query that gives trustedCols.
func (s *Store) trustedAddresses(ctx context.Context, query string, args ...any) ([]*TrustedAddress, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*TrustedAddress{}
	for rows.Next() {
		var a TrustedAddress
		var ends sql.NullTime
		if err := rows.Scan(&a.ID, &a.Address, &a.Note, &ends, &a.CreatedBy, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		a.EndsAt = nullTime(ends)
		out = append(out, &a)
	}
	return out, rows.Err()
}

// TrustedAddresses lists those in force, the latest first.
func (s *Store) TrustedAddresses(ctx context.Context) ([]*TrustedAddress, error) {
	return s.trustedAddresses(ctx, `SELECT `+trustedCols+` FROM trusted_addresses WHERE ends_at IS NULL OR ends_at > ? ORDER BY id DESC`, s.now())
}

// AddTrustedAddress stores a new one and fills in its ID and dates.
func (s *Store) AddTrustedAddress(ctx context.Context, a *TrustedAddress) error {
	now := s.now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO trusted_addresses(address, note, ends_at, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		a.Address, a.Note, a.EndsAt, a.CreatedBy, now, now)
	if isUnique(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	a.CreatedAt, a.UpdatedAt = now, now
	a.ID, err = res.LastInsertId()
	return err
}

// RemoveTrustedAddress deletes one and returns it, or ErrNotFound.
func (s *Store) RemoveTrustedAddress(ctx context.Context, id int64) (*TrustedAddress, error) {
	gone, err := s.trustedAddresses(ctx, `DELETE FROM trusted_addresses WHERE id = ? RETURNING `+trustedCols, id)
	if err != nil {
		return nil, err
	}
	if len(gone) == 0 {
		return nil, ErrNotFound
	}
	return gone[0], nil
}

// EndTrustedAddresses deletes those whose end has come, and returns them.
func (s *Store) EndTrustedAddresses(ctx context.Context) ([]*TrustedAddress, error) {
	return s.trustedAddresses(ctx, `DELETE FROM trusted_addresses WHERE ends_at <= ? RETURNING `+trustedCols, s.now())
}
