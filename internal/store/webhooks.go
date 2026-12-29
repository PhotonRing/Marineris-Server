package store

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"time"
)

// Webhook is an address outside Marineris that it sends messages to.
type Webhook struct {
	ID     int64
	Name   string
	Format string
	// Target is the address and the token, sealed and bound to the ID
	// (webhooks.Seal).
	Target string
	// LastSuccessAt is when the target last took a message.
	LastSuccessAt *time.Time
}

const webhookCols = `id, name, format, target, last_success_at`

func scanWebhook(row interface{ Scan(...any) error }) (*Webhook, error) {
	var w Webhook
	var last sql.NullTime
	if err := row.Scan(&w.ID, &w.Name, &w.Format, &w.Target, &last); err != nil {
		return nil, notFound(err)
	}
	w.LastSuccessAt = nullTime(last)
	return &w, nil
}

// CreateWebhook inserts a webhook. seal gives its target once the ID is known.
func (s *Store) CreateWebhook(ctx context.Context, w *Webhook, seal func(id int64) (string, error)) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO webhooks(name, format, target) VALUES (?, ?, '')`, w.Name, w.Format)
		if isUnique(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if w.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		if w.Target, err = seal(w.ID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE webhooks SET target = ? WHERE id = ?`, w.Target, w.ID)
		return err
	})
}

// UpdateWebhook changes a webhook. change gets it as it is stored, and nothing
// else changes it meanwhile; it must not use the store.
func (s *Store) UpdateWebhook(ctx context.Context, id int64, change func(*Webhook) error) (*Webhook, error) {
	var w *Webhook
	err := s.tx(ctx, func(tx *sql.Tx) (err error) {
		if w, err = scanWebhook(tx.QueryRowContext(ctx, `SELECT `+webhookCols+` FROM webhooks WHERE id = ?`, id)); err != nil {
			return err
		}
		if err := change(w); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE webhooks SET name = ?, format = ?, target = ?, last_success_at = ? WHERE id = ?`,
			w.Name, w.Format, w.Target, w.LastSuccessAt, id)
		if isUnique(err) {
			return ErrConflict
		}
		return err
	})
	return w, err
}

// RecordWebhookSuccess notes that a message sent to w was taken now. It does
// nothing, and says so, when w has another target since, or is gone.
func (s *Store) RecordWebhookSuccess(ctx context.Context, w *Webhook) (current bool, err error) {
	res, err := s.db.ExecContext(ctx, `UPDATE webhooks SET last_success_at = ? WHERE id = ? AND target = ?`, s.now(), w.ID, w.Target)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// GetWebhook returns a webhook by ID.
func (s *Store) GetWebhook(ctx context.Context, id int64) (*Webhook, error) {
	return scanWebhook(s.db.QueryRowContext(ctx, `SELECT `+webhookCols+` FROM webhooks WHERE id = ?`, id))
}

// ListWebhooks returns the webhooks, by name.
func (s *Store) ListWebhooks(ctx context.Context) ([]*Webhook, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+webhookCols+` FROM webhooks ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Webhook
	for rows.Next() {
		w, err := scanWebhook(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// DeleteWebhook deletes a webhook, and takes it out of the Destinations of the
// Alerts. It tells whether it was one.
func (s *Store) DeleteWebhook(ctx context.Context, id int64) (used bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM webhooks WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return cmp.Or(err, ErrNotFound)
		}
		st, err := readSettings(ctx, tx)
		if err != nil {
			return err
		}
		destination := DestinationWebhook(id)
		if used = st.Alerts.Uses(destination); !used {
			return nil
		}
		_, err = updateSettings(ctx, tx, func(st *Settings) error {
			for _, level := range []*[]string{&st.Alerts.CriticalTo, &st.Alerts.WarningTo} {
				*level = slices.DeleteFunc(*level, func(d string) bool { return d == destination })
			}
			return nil
		})
		return err
	})
	return used, err
}
