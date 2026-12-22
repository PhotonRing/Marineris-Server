package configmgr

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

// Someone who may no longer sign in to an app keeps nothing there: what
// Authelia stores for them and that OIDC client (tokens, codes, Consent) is
// deleted. No change does it by itself. What Authelia stores is compared with
// who is admitted now, after every apply of Authelia and in housekeeping,
// whatever the cause and even when an earlier pass failed.

// autheliaGrantTables are the tables of Authelia 4.39 holding what a User has
// granted an OIDC client, by client_id and subject. The Consent comes last: the
// others refer to it.
var autheliaGrantTables = []string{
	"oauth2_access_token_session", "oauth2_refresh_token_session", "oauth2_authorization_code_session",
	"oauth2_openid_connect_session", "oauth2_pkce_request_session", "oauth2_device_code_session",
	"oauth2_consent_session", "oauth2_consent_preconfiguration",
}

// autheliaSubjects maps the subjects of autheliaGrantTables (identifier) to
// Usernames.
const autheliaSubjects = "user_opaque_identifier"

// lostAccessTimeout bounds one pass: it holds back every other change.
const lostAccessTimeout = 30 * time.Second

// grant is a client and a subject Authelia stores something for.
type grant struct {
	clientID string
	subject  string // "" before the User has signed in
	username string // "" when Authelia no longer knows whose subject it is
}

// EndLostAccess deletes what Authelia stores for the Users who may no longer
// sign in to an OIDC client. For housekeeping: a failure is logged and left to
// the next call.
func (m *Manager) EndLostAccess(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.endLostAccessLocked(ctx)
}

// endLostAccessLocked is EndLostAccess for a caller that holds m.mu and has
// stored, or taken back, its change.
func (m *Manager) endLostAccessLocked(ctx context.Context) {
	// The change is made: it does not depend on its caller's patience.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lostAccessTimeout)
	defer cancel()
	now := ""
	if err := m.endLostAccess(ctx); err != nil {
		now = err.Error()
	}
	if now != "" && now != m.lostAccessProblem {
		m.log.Error("the tokens of those who lost access to an app are not all deleted yet", "err", now)
	}
	m.lostAccessProblem = now
}

func (m *Manager) endLostAccess(ctx context.Context) error {
	db, err := m.autheliaDB()
	if errors.Is(err, ErrAutheliaNotReady) {
		return nil
	}
	if err != nil {
		return err
	}
	defer db.Close()
	tables, err := grantTables(ctx, db)
	if err != nil || len(tables) == 0 {
		return err
	}
	users, clients, err := m.store.UsersAndClients(ctx)
	if err != nil {
		return err
	}
	if len(users) == 0 {
		// Every server has its Owner: this is no reason to delete everything.
		return errors.New("Marineris has no User") //nolint:staticcheck // Marineris is a name
	}
	grants, err := grantsIn(ctx, db, tables, "")
	if err != nil {
		return err
	}
	admitted := newAdmissions(users, clients)
	var errs []error
	for _, g := range grants {
		why := admitted.lost(g)
		if why == "" {
			continue
		}
		var n int64
		err := inTx(ctx, db, func(tx *sql.Tx) (err error) {
			n, err = deleteGrant(ctx, tx, tables, g)
			return err
		})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if n > 0 {
			m.auditLostAccess(ctx, admitted, g, why)
		}
	}
	return errors.Join(append(errs, deleteUnusedSubjects(ctx, db, tables, admitted.users))...)
}

// deleteUnusedSubjects deletes the OIDC subjects of the Usernames that are no
// longer a User's: a later User with the same one must not be taken for them.
// DeleteAutheliaUser does it at once; a sign-in under way can make one again. A
// subject that a grant still refers to waits for the pass that deletes it.
func deleteUnusedSubjects(ctx context.Context, db *sql.DB, tables []string, users map[string]*store.User) error {
	names, err := subjectNames(ctx, db)
	if err != nil {
		return fmt.Errorf("reading Authelia's %s: %w", autheliaSubjects, err)
	}
	unused := ""
	for _, t := range tables { // of the fixed list above, never from a request
		unused += ` AND NOT EXISTS (SELECT 1 FROM ` + t + ` g WHERE g.subject = identifier)`
	}
	var errs []error
	for _, name := range names {
		if users[strings.ToLower(name)] != nil {
			continue
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM `+autheliaSubjects+` WHERE username = ?`+unused, name); err != nil { //nolint:gosec // fixed table names
			errs = append(errs, fmt.Errorf("deleting from Authelia's %s: %w", autheliaSubjects, err))
		}
	}
	return errors.Join(errs...)
}

// subjectNames lists the Usernames Authelia has an OIDC subject for.
func subjectNames(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT username FROM `+autheliaSubjects)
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

// admissions tells who may sign in to which OIDC client.
type admissions struct {
	users   map[string]*store.User // by Username, in lower case
	clients map[string]*store.OIDCClient
}

func newAdmissions(users []*store.User, clients []*store.OIDCClient) admissions {
	a := admissions{map[string]*store.User{}, map[string]*store.OIDCClient{}}
	for _, u := range users {
		a.users[strings.ToLower(u.Username)] = u
	}
	for _, c := range clients {
		a.clients[c.ClientID] = c
	}
	return a
}

// lost is why g must be deleted; "" when it stays.
func (a admissions) lost(g grant) string {
	c, u := a.clients[g.clientID], a.users[strings.ToLower(g.username)]
	switch {
	case c == nil:
		return "the client was deleted"
	case !c.Enabled:
		return "the client is off"
	case g.subject == "":
		return "" // a sign-in that has just started
	case u == nil:
		return "the User was deleted"
	case u.Disabled:
		return "the User is disabled"
	case u.ResetPending:
		return "a Reset link blocks the User"
	case !c.Admits(u):
		return "the User is not on the Allow-list"
	}
	return ""
}

// auditLostAccess records what was deleted; not for a sign-in nobody finished,
// which is no one's access.
func (m *Manager) auditLostAccess(ctx context.Context, a admissions, g grant, why string) {
	if g.subject == "" {
		return
	}
	target, user := g.clientID, g.username
	if c := a.clients[g.clientID]; c != nil {
		target = c.Name
	}
	if user == "" {
		user = "(unknown)"
	}
	m.audit(ctx, "system", "oidc_client.access_ended", target,
		fmt.Sprintf("client ID %s; tokens and Consent of User %s deleted: %s", g.clientID, user, why))
}

// sqlReader is Authelia's database, or a transaction on it.
type sqlReader interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// hasColumns reports whether this version of Authelia has the table, with
// those columns.
func hasColumns(ctx context.Context, q sqlReader, table string, columns ...string) (bool, error) {
	for _, c := range columns {
		var n int
		if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, c).Scan(&n); err != nil || n == 0 {
			return false, err
		}
	}
	return true, nil
}

// grantTables are those of autheliaGrantTables this version of Authelia has.
// Without the table of the subjects, nobody can tell whose rows they are.
func grantTables(ctx context.Context, q sqlReader) ([]string, error) {
	var out []string
	for _, t := range autheliaGrantTables {
		has, err := hasColumns(ctx, q, t, "client_id", "subject")
		if err != nil {
			return nil, err
		}
		if has {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	has, err := hasColumns(ctx, q, autheliaSubjects, "identifier", "username")
	if err == nil && !has {
		err = errors.New("Authelia's database does not tell whose tokens it holds") //nolint:staticcheck // Authelia is a name
	}
	return out, err
}

// grantsIn lists the grants in tables: all of them, or those of username. Each
// row is read together with its Username, so that a User who signs in meanwhile
// is never taken for one Authelia does not know.
func grantsIn(ctx context.Context, q sqlReader, tables []string, username string) ([]grant, error) {
	var out []grant
	seen := map[grant]bool{}
	for _, t := range tables {
		if err := func() error {
			// t comes from the fixed list above, never from a request.
			rows, err := q.QueryContext(ctx, `SELECT DISTINCT g.client_id, COALESCE(g.subject, ''), COALESCE(s.username, '')
				FROM `+t+` g LEFT JOIN `+autheliaSubjects+` s ON s.identifier = g.subject
				WHERE ? = '' OR s.username = ?`, username, username) //nolint:gosec // fixed table names
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var g grant
				if err := rows.Scan(&g.clientID, &g.subject, &g.username); err != nil {
					return err
				}
				if !seen[g] {
					seen[g] = true
					out = append(out, g)
				}
			}
			return rows.Err()
		}(); err != nil {
			return nil, fmt.Errorf("reading Authelia's %s: %w", t, err)
		}
	}
	return out, nil
}

// deleteGrant deletes the rows of g and returns how many there were.
func deleteGrant(ctx context.Context, tx *sql.Tx, tables []string, g grant) (int64, error) {
	var total int64
	for _, t := range tables {
		res, err := tx.ExecContext(ctx, `DELETE FROM `+t+` WHERE client_id = ? AND COALESCE(subject, '') = ?`, g.clientID, g.subject) //nolint:gosec // fixed table names
		if err != nil {
			return 0, fmt.Errorf("deleting from Authelia's %s: %w", t, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// inTx runs fn in a transaction on Authelia's database, which holds back
// Authelia's own writes: keep it short.
func inTx(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
