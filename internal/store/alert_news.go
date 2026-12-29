package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"
)

// DestinationEmail is the Destination of the Administrators' e-mail.
const DestinationEmail = "email"

const webhookPrefix = "webhook:"

// DestinationWebhook is the Destination of a webhook.
func DestinationWebhook(id int64) string { return webhookPrefix + strconv.FormatInt(id, 10) }

// WebhookOf is the webhook of a Destination; false when it is another kind.
func WebhookOf(destination string) (id int64, ok bool) {
	number, ok := strings.CutPrefix(destination, webhookPrefix)
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(number, 10, 64)
	return id, err == nil
}

// What a Destination has yet to be told of an Alert.
const (
	NewsOpened   = "opened" // or that it rose to a higher level
	NewsReminder = "reminder"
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
	// Tries is how many times what waits failed, and RetryAt when it is tried
	// again; nil before the first failure.
	Tries   int
	RetryAt *time.Time
}

// DestinationState is how a Destination does, whatever the Alerts.
type DestinationState struct {
	Destination string
	// FailingSince is the first failure of those that are still being tried again.
	FailingSince *time.Time
	// Broken: it failed for an hour, and nothing got through since.
	Broken bool
	// Status is the code of the last refusal, 0 when there was no answer; Why, a
	// code of Marineris's own when it is known.
	Status int
	Why    string
	// RemindedAt is when it was last given a reminder.
	RemindedAt *time.Time
}

// ListAlertNews returns what every Destination knows and waits for.
func (s *Store) ListAlertNews(ctx context.Context) ([]AlertNews, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT destination, alert_id, event, since, sent_at, tries, retry_at FROM alert_news`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AlertNews
	for rows.Next() {
		var n AlertNews
		var sent, retry sql.NullTime
		if err := rows.Scan(&n.Destination, &n.AlertID, &n.Event, &n.Since, &sent, &n.Tries, &retry); err != nil {
			return nil, err
		}
		n.Since, n.SentAt, n.RetryAt = n.Since.UTC(), nullTime(sent), nullTime(retry)
		out = append(out, n)
	}
	return out, rows.Err()
}

// ListDestinationStates returns how the Destinations do, those with something to say of.
func (s *Store) ListDestinationStates(ctx context.Context) ([]DestinationState, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT destination, failing_since, broken, failure_status, failure_why, reminded_at FROM alert_destinations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DestinationState
	for rows.Next() {
		var d DestinationState
		var failing, reminded sql.NullTime
		if err := rows.Scan(&d.Destination, &failing, &d.Broken, &d.Status, &d.Why, &reminded); err != nil {
			return nil, err
		}
		d.FailingSince, d.RemindedAt = nullTime(failing), nullTime(reminded)
		out = append(out, d)
	}
	return out, rows.Err()
}

// ReplaceAlertNews writes all of it in place of what there was.
func (s *Store) ReplaceAlertNews(ctx context.Context, all []AlertNews, states []DestinationState) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM alert_news; DELETE FROM alert_destinations`); err != nil {
			return err
		}
		for _, d := range states {
			if _, err := tx.ExecContext(ctx, `INSERT INTO alert_destinations(destination, failing_since, broken, failure_status, failure_why, reminded_at) VALUES (?, ?, ?, ?, ?, ?)`,
				d.Destination, d.FailingSince, d.Broken, d.Status, d.Why, d.RemindedAt); err != nil {
				return err
			}
		}
		for _, n := range all {
			if _, err := tx.ExecContext(ctx, `INSERT INTO alert_news(destination, alert_id, event, since, sent_at, tries, retry_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				n.Destination, n.AlertID, n.Event, n.Since, n.SentAt, n.Tries, n.RetryAt); err != nil {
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
