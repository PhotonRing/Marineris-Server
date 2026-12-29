package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Heartbeat is the outside service that Marineris calls every minute, and how
// the calls went.
type Heartbeat struct {
	// Target is the address, sealed (webhooks.SealHeartbeat).
	Target        string
	LastSuccessAt *time.Time
	LastFailureAt *time.Time
	// Of the last failure: the status of the answer, 0 without one, and why there
	// was none, as an outbound.Reason, when it is known.
	LastFailureStatus int
	LastFailureWhy    string
}

// GetHeartbeat returns the Heartbeat, or ErrNotFound when it is off.
func (s *Store) GetHeartbeat(ctx context.Context) (*Heartbeat, error) {
	return scanHeartbeat(s.db.QueryRowContext(ctx, selectHeartbeat))
}

const selectHeartbeat = `SELECT target, last_success_at, last_failure_at, last_failure_status, last_failure_why FROM heartbeat`

func scanHeartbeat(row *sql.Row) (*Heartbeat, error) {
	var h Heartbeat
	var success, failure sql.NullTime
	if err := row.Scan(&h.Target, &success, &failure, &h.LastFailureStatus, &h.LastFailureWhy); err != nil {
		return nil, notFound(err)
	}
	h.LastSuccessAt, h.LastFailureAt = nullTime(success), nullTime(failure)
	return &h, nil
}

// SetHeartbeatTarget turns the Heartbeat on, or leads it elsewhere. change gets the
// present target, "" when it is off, and gives the next one; it must not use the
// store. How the calls went is forgotten with another target.
func (s *Store) SetHeartbeatTarget(ctx context.Context, change func(target string) (string, error)) (*Heartbeat, error) {
	h := &Heartbeat{}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		saved, err := scanHeartbeat(tx.QueryRowContext(ctx, selectHeartbeat))
		if err == nil {
			h = saved
		} else if !errors.Is(err, ErrNotFound) {
			return err
		}
		next, err := change(h.Target)
		if err != nil || next == h.Target {
			return err
		}
		h = &Heartbeat{Target: next}
		_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO heartbeat(id, target) VALUES (1, ?)`, next)
		return err
	})
	return h, err
}

// RecordHeartbeat notes how a call made to target went: failure is nil when it
// worked. It does nothing when the Heartbeat leads elsewhere since, or is off.
func (s *Store) RecordHeartbeat(ctx context.Context, target string, failure *HeartbeatFailure) error {
	if failure == nil {
		_, err := s.db.ExecContext(ctx, `UPDATE heartbeat SET last_success_at = ? WHERE target = ?`, s.now(), target)
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE heartbeat SET last_failure_at = ?, last_failure_status = ?, last_failure_why = ? WHERE target = ?`,
		s.now(), failure.Status, failure.Why, target)
	return err
}

// HeartbeatFailure is what is known of a call that failed.
type HeartbeatFailure struct {
	Status int
	Why    string
}

// DeleteHeartbeat turns the Heartbeat off.
func (s *Store) DeleteHeartbeat(ctx context.Context) error {
	return s.execOne(ctx, `DELETE FROM heartbeat`)
}
