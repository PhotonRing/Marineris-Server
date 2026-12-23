package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

// Safety is what is known of the unsafe settings of a stack, accepted or not.
type Safety int

const (
	// SafetyUnknown: the stack could not be fully checked.
	SafetyUnknown Safety = iota
	// Safe: it has none.
	Safe
	// Unsafe: it has at least one.
	Unsafe
)

// The services chosen for Automatic updates have a row in
// stack_automatic_services; without one, a service is not updated automatically.
// knowingly: the stack had an unsafe setting when the Owner chose the service.
// The other choices no longer hold once it has one, however it came: that needs
// no comparison with what the stack was before.

// AutomaticOff are the services whose choice a change of their stack ended.
type AutomaticOff struct {
	// Unsafe: the stack has an unsafe setting they were not chosen with.
	Unsafe []string
	// Gone: the file no longer has them.
	Gone []string
}

// AutomaticServices returns the services of a stack chosen for Automatic
// updates, without those whose choice no longer holds.
func (s *Store) AutomaticServices(ctx context.Context, stack string, safety Safety) (map[string]bool, error) {
	names, err := serviceNames(s.db.QueryContext(ctx, `SELECT service FROM stack_automatic_services WHERE stack = ? AND (knowingly OR ?)`, stack, safety != Unsafe))
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, name := range names {
		out[name] = true
	}
	return out, nil
}

// SetAutomatic chooses a service of a stack for Automatic updates, or no longer.
// It tells whether that changed anything. SettleAutomatic comes first.
func (s *Store) SetAutomatic(ctx context.Context, stack, service string, on bool, safety Safety) (changed bool, err error) {
	var res sql.Result
	if on {
		res, err = s.db.ExecContext(ctx, `INSERT INTO stack_automatic_services(stack, service, knowingly) VALUES (?, ?, ?)
			ON CONFLICT (stack, service) DO NOTHING`, stack, service, safety == Unsafe)
	} else {
		res, err = s.db.ExecContext(ctx, `DELETE FROM stack_automatic_services WHERE stack = ? AND service = ?`, stack, service)
	}
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SettleAutomatic ends the choices that no longer hold for a stack as it is now:
// services are all it has, nil when its file cannot be read.
func (s *Store) SettleAutomatic(ctx context.Context, stack string, services []string, safety Safety) (off AutomaticOff, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		off, err = settleAutomatic(ctx, tx, stack, services, safety)
		return err
	})
	return off, err
}

func settleAutomatic(ctx context.Context, tx *sql.Tx, stack string, services []string, safety Safety) (off AutomaticOff, err error) {
	if services != nil {
		names, err := json.Marshal(services)
		if err != nil {
			return off, err
		}
		if off.Gone, err = serviceNames(tx.QueryContext(ctx, `DELETE FROM stack_automatic_services
			WHERE stack = ? AND service NOT IN (SELECT value FROM json_each(?)) RETURNING service`, stack, string(names))); err != nil {
			return off, err
		}
	}
	switch safety {
	case Unsafe:
		off.Unsafe, err = serviceNames(tx.QueryContext(ctx, `DELETE FROM stack_automatic_services WHERE stack = ? AND NOT knowingly RETURNING service`, stack))
	case Safe:
		// Its next unsafe setting is a first one again.
		_, err = tx.ExecContext(ctx, `UPDATE stack_automatic_services SET knowingly = 0 WHERE stack = ?`, stack)
	case SafetyUnknown:
	}
	return off, err
}

func serviceNames(rows *sql.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}
