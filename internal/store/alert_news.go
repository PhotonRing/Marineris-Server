package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"
)

// DestinationEmail is the Destination of the Administrators' e-mail.
const DestinationEmail = "email"

// What a Destination has yet to be told of an Alert.
const (
	NewsOpened   = "opened" // or that it rose to a higher level
	NewsResolved = "resolved"
)

// AlertNews is what one Destination knows of an Alert, and what it has yet to be
// told: never the text, which is written when it is sent.
type AlertNews struct {
	Destination, AlertID string
	// Event is one of the News codes, waiting since Since; "" when nothing waits.
	Event string
	Since time.Time
	// SentAt is when the Destination was last told of this Alert.
	SentAt *time.Time
}

// ListAlertNews returns what every Destination knows and waits for.
func (s *Store) ListAlertNews(ctx context.Context) ([]AlertNews, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT destination, alert_id, event, since, sent_at FROM alert_news`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AlertNews
	for rows.Next() {
		var n AlertNews
		var sent sql.NullTime
		if err := rows.Scan(&n.Destination, &n.AlertID, &n.Event, &n.Since, &sent); err != nil {
			return nil, err
		}
		n.Since, n.SentAt = n.Since.UTC(), nullTime(sent)
		out = append(out, n)
	}
	return out, rows.Err()
}

// ReplaceAlertNews writes all of it in place of what there was.
func (s *Store) ReplaceAlertNews(ctx context.Context, all []AlertNews) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM alert_news`); err != nil {
			return err
		}
		for _, n := range all {
			if _, err := tx.ExecContext(ctx, `INSERT INTO alert_news(destination, alert_id, event, since, sent_at) VALUES (?, ?, ?, ?, ?)`,
				n.Destination, n.AlertID, n.Event, n.Since, n.SentAt); err != nil {
				return err
			}
		}
		return nil
	})
}

// GetAlert returns an Alert, open or closed.
func (s *Store) GetAlert(ctx context.Context, id string) (Alert, error) {
	list, err := s.listAlerts(ctx, `SELECT `+alertCols+` FROM alerts WHERE id = ?`, id)
	if err == nil && len(list) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return Alert{}, err
	}
	return list[0], nil
}

// emailSuccessKey is the settings row of the last message that the Server e-mail
// took. It is kept out of Settings, which are saved by people.
const emailSuccessKey = "server_email_success"

type emailSuccess struct {
	At time.Time `json:"at"`
	// Account is the fingerprint of the one that worked: another one has not yet.
	Account string `json:"account"`
}

func (e ServerEmail) fingerprint() string {
	b, _ := json.Marshal(e) //nolint:gosec // only its hash is kept, and the password is sealed
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// RecordEmailSuccess notes that a message sent through e was taken now.
func (s *Store) RecordEmailSuccess(ctx context.Context, e ServerEmail) error {
	b, err := json.Marshal(emailSuccess{s.now(), e.fingerprint()})
	if err != nil {
		return err
	}
	return saveText(ctx, s.db, emailSuccessKey, string(b))
}

// EmailSuccess is when e, as it is now, last took a message; nil if it never did.
func (s *Store) EmailSuccess(ctx context.Context, e ServerEmail) (*time.Time, error) {
	text, err := s.savedText(ctx, emailSuccessKey)
	if err != nil || text == "" {
		return nil, err
	}
	var last emailSuccess
	if err := json.Unmarshal([]byte(text), &last); err != nil {
		return nil, err
	}
	if last.Account != e.fingerprint() {
		return nil, nil
	}
	return &last.At, nil
}

// SetAlertEmails records whether a User gets the Alerts by e-mail while they are
// an Administrator.
func (s *Store) SetAlertEmails(ctx context.Context, id int64, on bool) error {
	return s.execOne(ctx, `UPDATE users SET alert_emails = ? WHERE id = ?`, on, id)
}

// SentTo are the Destinations of the Alerts of a level.
func (a AlertSettings) SentTo(level string) []string {
	if level == AlertCritical {
		return a.CriticalTo
	}
	return a.WarningTo
}

// Uses tells whether the Alerts of some level are sent to a Destination.
func (a AlertSettings) Uses(destination string) bool {
	return slices.Contains(a.CriticalTo, destination) || slices.Contains(a.WarningTo, destination)
}
