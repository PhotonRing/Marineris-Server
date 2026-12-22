package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/photonring/marineris-server/internal/validate"
)

// Apps recognise people by their e-mail address, so each address belongs to
// one User. Addresses are compared without case. Apps get none for Users
// sharing one, who are flagged (User.EmailShared) until it is changed.

// ErrEmailTaken: another User already has the e-mail address.
var ErrEmailTaken = errors.New("store: e-mail address taken")

// ErrEmailReserved: a pending Invite holds the e-mail address.
var ErrEmailReserved = errors.New("store: e-mail address held by a pending invite")

// sharedEmail is the condition, on a users row, of an e-mail address that
// another User has too.
const sharedEmail = `(users.email <> '' AND EXISTS (SELECT 1 FROM users o WHERE o.id <> users.id AND o.email = users.email COLLATE NOCASE))`

// AppEmail is the address apps may know the User by: their own, or "" when
// they have none or share it with another User.
func (u *User) AppEmail() string {
	if u.EmailShared {
		return ""
	}
	return u.Email
}

// emailUnused checks that no User has the address (ErrEmailTaken). No address
// at all is always fine.
func emailUnused(ctx context.Context, tx *sql.Tx, email string) error {
	if email == "" {
		return nil
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE email = ? COLLATE NOCASE`, email).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrEmailTaken
	}
	return nil
}

// emailFree checks that neither a User (ErrEmailTaken) nor a pending Invite
// (ErrEmailReserved) has the address.
func (s *Store) emailFree(ctx context.Context, tx *sql.Tx, email string) error {
	if err := emailUnused(ctx, tx, email); err != nil || email == "" {
		return err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_links
		WHERE kind = 'invite' AND email = ? COLLATE NOCASE AND used_at IS NULL AND revoked_at IS NULL AND expires_at > ?`,
		email, s.now()).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrEmailReserved
	}
	return nil
}

// UpdateUserProfile replaces a user's display name and e-mail. A new address
// must be free (ErrEmailTaken, ErrEmailReserved); the one they have stays
// accepted, shared or not. Nothing changes a username: sessions, passkeys and
// app accounts are keyed by it.
func (s *Store) UpdateUserProfile(ctx context.Context, id int64, displayName, email string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var current string
		if err := tx.QueryRowContext(ctx, `SELECT email FROM users WHERE id = ?`, id).Scan(&current); err != nil {
			return notFound(err)
		}
		if !strings.EqualFold(current, email) {
			if err := s.emailFree(ctx, tx, email); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE users SET display_name = ?, email = ?, updated_at = ? WHERE id = ?`, displayName, email, s.now(), id)
		return err
	})
}

// giveOwnerCertificateEmail is a migration step: an Owner without an e-mail
// gets the certificate address as their own, unless another User has it or it
// is not one a User may have.
func giveOwnerCertificateEmail(ctx context.Context, tx *sql.Tx) error {
	var raw string
	if err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, settingsKey).Scan(&raw); errors.Is(err, sql.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	var st struct {
		ACMEEmail string `json:"acme_email"`
	}
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return err
	}
	if validate.Email(st.ACMEEmail) != nil {
		return nil
	}
	owner, err := ownerIn(ctx, tx)
	if err != nil {
		return err
	}
	if err := emailUnused(ctx, tx, st.ACMEEmail); errors.Is(err, ErrEmailTaken) {
		return nil
	} else if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE users SET email = ? WHERE id = ? AND email = ''`, st.ACMEEmail, owner)
	return err
}
