// Package store persists Marineris state in a local SQLite database.
//
// The database is the single source of truth: every generated configuration
// (Caddy, Authelia, …) is rendered from it. Credentials are stored sealed
// with the master key (see package secrets).
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite" // database/sql driver
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("store: not found")

// ErrConflict is returned when a unique constraint would be violated.
var ErrConflict = errors.New("store: already exists")

// ErrStackChanged is returned when a stack is no longer what the caller read.
var ErrStackChanged = errors.New("store: the stack changed meanwhile")

// ErrUpdateRunning is returned when a stack already has an Update.
var ErrUpdateRunning = errors.New("store: an update of this stack is running")

// Store wraps the SQLite database.
type Store struct {
	db *sql.DB
	// clock is read by requests and background work alike (now, SetClock).
	clock atomic.Pointer[func() time.Time]
}

// Open opens (and creates if needed) the database at path and applies
// pending migrations. The file is created with mode 0600.
func Open(ctx context.Context, path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // path from process configuration
		if err != nil {
			return nil, err
		}
		f.Close()
		if err := os.Chmod(path, 0o600); err != nil {
			return nil, err
		}
	}
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite allows a single writer; serialising through one connection
	// avoids SQLITE_BUSY under concurrent requests.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	s.SetClock(func() time.Time { return time.Now().UTC() })
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// OpenMemory opens a private in-memory database, for tests.
func OpenMemory(ctx context.Context) (*Store, error) {
	return Open(ctx, ":memory:")
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// SetClock overrides the time source, for tests.
func (s *Store) SetClock(now func() time.Time) { s.clock.Store(&now) }

func (s *Store) now() time.Time { return (*s.clock.Load())() }

var migrations = []string{
	// 1: initial schema
	`
CREATE TABLE settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
CREATE TABLE users (
	id             INTEGER PRIMARY KEY,
	username       TEXT NOT NULL UNIQUE COLLATE NOCASE,
	password_hash  TEXT NOT NULL,
	totp_secret    TEXT NOT NULL DEFAULT '',
	totp_last_step INTEGER NOT NULL DEFAULT 0,
	recovery_codes TEXT NOT NULL DEFAULT '[]',
	webauthn_id    BLOB NOT NULL,
	role           TEXT NOT NULL DEFAULT 'admin',
	created_at     TIMESTAMP NOT NULL,
	updated_at     TIMESTAMP NOT NULL
);
CREATE TABLE webauthn_credentials (
	id           BLOB PRIMARY KEY,
	user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name         TEXT NOT NULL,
	data         TEXT NOT NULL,
	created_at   TIMESTAMP NOT NULL,
	last_used_at TIMESTAMP
);
CREATE TABLE sessions (
	id_hash      TEXT PRIMARY KEY,
	user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	csrf_token   TEXT NOT NULL,
	created_at   TIMESTAMP NOT NULL,
	last_seen_at TIMESTAMP NOT NULL,
	expires_at   TIMESTAMP NOT NULL,
	auth_at      TIMESTAMP NOT NULL,
	ip           TEXT NOT NULL DEFAULT '',
	user_agent   TEXT NOT NULL DEFAULT '',
	method       TEXT NOT NULL DEFAULT ''
);
CREATE INDEX sessions_user ON sessions(user_id);
CREATE TABLE dns_profiles (
	id            INTEGER PRIMARY KEY,
	name          TEXT NOT NULL UNIQUE COLLATE NOCASE,
	provider      TEXT NOT NULL,
	config        TEXT NOT NULL,
	created_at    TIMESTAMP NOT NULL,
	updated_at    TIMESTAMP NOT NULL,
	last_test_at  TIMESTAMP,
	last_test_ok  INTEGER NOT NULL DEFAULT 0,
	last_test_msg TEXT NOT NULL DEFAULT ''
);
CREATE TABLE domains (
	id             INTEGER PRIMARY KEY,
	name           TEXT NOT NULL UNIQUE COLLATE NOCASE,
	dns_profile_id INTEGER REFERENCES dns_profiles(id) ON DELETE RESTRICT,
	wildcard       INTEGER NOT NULL DEFAULT 1,
	created_at     TIMESTAMP NOT NULL,
	updated_at     TIMESTAMP NOT NULL
);
CREATE TABLE routes (
	id          INTEGER PRIMARY KEY,
	name        TEXT NOT NULL UNIQUE COLLATE NOCASE,
	host        TEXT NOT NULL COLLATE NOCASE,
	path_prefix TEXT NOT NULL DEFAULT '',
	kind        TEXT NOT NULL,
	target      TEXT NOT NULL,
	auth        TEXT NOT NULL DEFAULT 'authelia',
	rate_limit  TEXT NOT NULL DEFAULT '{}',
	enabled     INTEGER NOT NULL DEFAULT 1,
	created_at  TIMESTAMP NOT NULL,
	updated_at  TIMESTAMP NOT NULL,
	UNIQUE(host, path_prefix)
);
CREATE TABLE stacks (
	name        TEXT PRIMARY KEY,
	compose     TEXT NOT NULL,
	env         TEXT NOT NULL DEFAULT '',
	unsafe_ack  INTEGER NOT NULL DEFAULT 0,
	created_at  TIMESTAMP NOT NULL,
	updated_at  TIMESTAMP NOT NULL,
	deployed_at TIMESTAMP
);
CREATE TABLE config_history (
	id         INTEGER PRIMARY KEY,
	component  TEXT NOT NULL,
	created_at TIMESTAMP NOT NULL,
	actor      TEXT NOT NULL,
	reason     TEXT NOT NULL,
	content    TEXT NOT NULL,
	status     TEXT NOT NULL,
	error      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX config_history_component ON config_history(component, id);
CREATE TABLE audit_log (
	id      INTEGER PRIMARY KEY,
	at      TIMESTAMP NOT NULL,
	actor   TEXT NOT NULL,
	ip      TEXT NOT NULL,
	action  TEXT NOT NULL,
	target  TEXT NOT NULL,
	success INTEGER NOT NULL,
	details TEXT NOT NULL DEFAULT ''
);
CREATE INDEX audit_log_at ON audit_log(at);
`,
	// 2: hub (app launcher) metadata and icons
	`
ALTER TABLE routes ADD COLUMN hub_visible INTEGER NOT NULL DEFAULT 1;
ALTER TABLE routes ADD COLUMN hub_title TEXT NOT NULL DEFAULT '';
ALTER TABLE routes ADD COLUMN hub_subtitle TEXT NOT NULL DEFAULT '';
CREATE TABLE route_icons (
	route_id     INTEGER PRIMARY KEY REFERENCES routes(id) ON DELETE CASCADE,
	content_type TEXT NOT NULL,
	data         BLOB NOT NULL,
	updated_at   TIMESTAMP NOT NULL
);
`,
	// 3: uploaded images: branding assets and stack service icons
	`
CREATE TABLE images (
	kind         TEXT NOT NULL,
	key          TEXT NOT NULL,
	content_type TEXT NOT NULL,
	data         BLOB NOT NULL,
	updated_at   TIMESTAMP NOT NULL,
	PRIMARY KEY (kind, key)
);
`,
	// 4: a route's hub icon can link to a stack's or a service's icon
	`
ALTER TABLE routes ADD COLUMN hub_icon_link TEXT NOT NULL DEFAULT '';
`,
	// 5: a user's authenticator is registered in Authelia too
	`
ALTER TABLE users ADD COLUMN authelia_totp TEXT NOT NULL DEFAULT '';
`,
	// 6: users belong to groups instead of having a role; one user is the
	// owner; invites and reset links. Every existing user was an
	// administrator: they all join admins, and the oldest becomes owner.
	`
ALTER TABLE users ADD COLUMN display_name TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN email TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN disabled INTEGER NOT NULL DEFAULT 0;
UPDATE users SET display_name = username;
ALTER TABLE users DROP COLUMN role;
CREATE TABLE groups (
	id         INTEGER PRIMARY KEY,
	name       TEXT NOT NULL UNIQUE COLLATE NOCASE,
	builtin    INTEGER NOT NULL DEFAULT 0,
	created_at TIMESTAMP NOT NULL
);
CREATE TABLE group_members (
	user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	group_id INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
	PRIMARY KEY (user_id, group_id)
);
CREATE INDEX group_members_group ON group_members(group_id);
INSERT INTO groups(name, builtin, created_at) VALUES ('admins', 1, CURRENT_TIMESTAMP), ('proxy-admins', 1, CURRENT_TIMESTAMP);
INSERT INTO group_members(user_id, group_id) SELECT id, (SELECT id FROM groups WHERE name = 'admins') FROM users;
INSERT INTO settings(key, value) SELECT 'owner_user_id', CAST(MIN(id) AS TEXT) FROM users HAVING COUNT(*) > 0;
CREATE TABLE user_links (
	id           INTEGER PRIMARY KEY,
	kind         TEXT NOT NULL CHECK (kind IN ('invite', 'reset')),
	token_hash   TEXT NOT NULL UNIQUE,
	username     TEXT NOT NULL DEFAULT '' COLLATE NOCASE,
	display_name TEXT NOT NULL DEFAULT '',
	email        TEXT NOT NULL DEFAULT '',
	groups       TEXT NOT NULL DEFAULT '[]',
	user_id      INTEGER REFERENCES users(id) ON DELETE CASCADE,
	resets       TEXT NOT NULL DEFAULT '',
	created_by   TEXT NOT NULL,
	created_at   TIMESTAMP NOT NULL,
	expires_at   TIMESTAMP NOT NULL,
	used_at      TIMESTAMP,
	revoked_at   TIMESTAMP
);
CREATE INDEX user_links_user ON user_links(user_id);
`,
	// 7: Restricted routes and their Allow-lists. Each entry names a User or
	// a Group by id, so a Group rename follows and deleting any of them
	// removes the entry. Every admins-only route becomes Restricted to the
	// admins Group: nobody gains or loses access.
	`
CREATE TABLE route_allow (
	id       INTEGER PRIMARY KEY,
	route_id INTEGER NOT NULL REFERENCES routes(id) ON DELETE CASCADE,
	user_id  INTEGER REFERENCES users(id) ON DELETE CASCADE,
	group_id INTEGER REFERENCES groups(id) ON DELETE CASCADE,
	CHECK ((user_id IS NULL) <> (group_id IS NULL)),
	UNIQUE (route_id, user_id),
	UNIQUE (route_id, group_id)
);
CREATE INDEX route_allow_user ON route_allow(user_id);
CREATE INDEX route_allow_group ON route_allow(group_id);
INSERT INTO route_allow(route_id, group_id) SELECT id, (SELECT id FROM groups WHERE name = 'admins') FROM routes WHERE auth = 'admins';
UPDATE routes SET auth = 'restricted' WHERE auth = 'admins';
`,
	// 8: Overrides, one per component, and what each configuration version
	// was made from. Older versions have no inputs ('').
	`
CREATE TABLE overrides (
	component        TEXT PRIMARY KEY,
	text             TEXT NOT NULL,
	updated_by       TEXT NOT NULL,
	updated_at       TIMESTAMP NOT NULL,
	suspended        INTEGER NOT NULL DEFAULT 0,
	suspended_reason TEXT NOT NULL DEFAULT ''
);
ALTER TABLE config_history ADD COLUMN inputs TEXT NOT NULL DEFAULT '';
ALTER TABLE config_history ADD COLUMN overridden INTEGER NOT NULL DEFAULT 0;
`,
	// 9: stored titles follow the rules of package validate (cleanTitles).
	``,
	// 10: the Owner accepts the unsafe settings of a stack one by
	// one: each waits until it is accepted by name.
	`
ALTER TABLE stacks DROP COLUMN unsafe_ack;
ALTER TABLE stacks ADD COLUMN acceptances TEXT NOT NULL DEFAULT '';
`,
	// 11: the Owner has an e-mail of their own (giveOwnerCertificateEmail).
	``,
	// 12: OIDC clients. One whose domain is removed stays, without a domain.
	`
CREATE TABLE oidc_clients (
	id          INTEGER PRIMARY KEY,
	client_id   TEXT NOT NULL UNIQUE COLLATE NOCASE,
	name        TEXT NOT NULL,
	secret_hash TEXT NOT NULL,
	callbacks   TEXT NOT NULL,
	domain_id   INTEGER REFERENCES domains(id) ON DELETE SET NULL,
	enabled     INTEGER NOT NULL DEFAULT 1,
	created_at  TIMESTAMP NOT NULL,
	updated_at  TIMESTAMP NOT NULL
);
CREATE INDEX oidc_clients_domain ON oidc_clients(domain_id);
`,
	// 13: OIDC clients are open to any User or Restricted to an Allow-list,
	// stored as the routes' ones are.
	`
ALTER TABLE oidc_clients ADD COLUMN auth TEXT NOT NULL DEFAULT 'authelia';
CREATE TABLE oidc_client_allow (
	id        INTEGER PRIMARY KEY,
	client_id INTEGER NOT NULL REFERENCES oidc_clients(id) ON DELETE CASCADE,
	user_id   INTEGER REFERENCES users(id) ON DELETE CASCADE,
	group_id  INTEGER REFERENCES groups(id) ON DELETE CASCADE,
	CHECK ((user_id IS NULL) <> (group_id IS NULL)),
	UNIQUE (client_id, user_id),
	UNIQUE (client_id, group_id)
);
CREATE INDEX oidc_client_allow_user ON oidc_client_allow(user_id);
CREATE INDEX oidc_client_allow_group ON oidc_client_allow(group_id);
`,
	// 14: the type and options of an OIDC client.
	`
ALTER TABLE oidc_clients ADD COLUMN public INTEGER NOT NULL DEFAULT 0;
ALTER TABLE oidc_clients ADD COLUMN pkce INTEGER NOT NULL DEFAULT 1;
ALTER TABLE oidc_clients ADD COLUMN id_token_claims INTEGER NOT NULL DEFAULT 0;
ALTER TABLE oidc_clients ADD COLUMN refresh_tokens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE oidc_clients ADD COLUMN secret_method TEXT NOT NULL DEFAULT 'client_secret_basic';
`,
	// 15: an OIDC client may be linked to the route that serves its app, and
	// outlives it. A route has at most one client.
	`
ALTER TABLE oidc_clients ADD COLUMN route_id INTEGER REFERENCES routes(id) ON DELETE SET NULL;
CREATE UNIQUE INDEX oidc_clients_route ON oidc_clients(route_id);
`,
	// 16: the preset an OIDC client was created from.
	`
ALTER TABLE oidc_clients ADD COLUMN preset TEXT NOT NULL DEFAULT '';
`,
	// 17: Trusted addresses, which CrowdSec never bans.
	`
CREATE TABLE trusted_addresses (
	id         INTEGER PRIMARY KEY,
	address    TEXT NOT NULL UNIQUE,
	note       TEXT NOT NULL,
	ends_at    TIMESTAMP,
	created_by TEXT NOT NULL,
	created_at TIMESTAMP NOT NULL,
	updated_at TIMESTAMP NOT NULL
);
`,
	// 18: a route says who finds it on the Hub. Those that were on it are
	// shown to the Users, never to everyone.
	`
ALTER TABLE routes ADD COLUMN hub_visibility TEXT NOT NULL DEFAULT 'users';
UPDATE routes SET hub_visibility = 'hidden' WHERE hub_visible = 0;
ALTER TABLE routes DROP COLUMN hub_visible;
`,
	// 19 (0.2.8): the volumes a stack made under its former names. Updates: the operation of a stack that runs, or its last
	// result, what is remembered of each service, and those chosen for Automatic
	// updates. All follow a renamed stack and go with a deleted one.
	`
CREATE TABLE stack_updates (
	stack   TEXT PRIMARY KEY REFERENCES stacks(name) ON UPDATE CASCADE ON DELETE CASCADE,
	running INTEGER NOT NULL,
	record  TEXT NOT NULL,
	failure TEXT NOT NULL DEFAULT '' -- the record of the last Automatic update that failed, until it is closed
);
CREATE TABLE stack_service_images (
	stack          TEXT NOT NULL REFERENCES stacks(name) ON UPDATE CASCADE ON DELETE CASCADE,
	service        TEXT NOT NULL,
	previous_name  TEXT NOT NULL DEFAULT '',
	previous_image TEXT NOT NULL DEFAULT '',
	previous_at    TIMESTAMP,
	left_name      TEXT NOT NULL DEFAULT '',
	left_digests   TEXT NOT NULL DEFAULT '',
	left_why       TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (stack, service)
);
CREATE TABLE stack_automatic_services (
	stack     TEXT NOT NULL REFERENCES stacks(name) ON UPDATE CASCADE ON DELETE CASCADE,
	service   TEXT NOT NULL,
	knowingly INTEGER NOT NULL,
	PRIMARY KEY (stack, service)
);
-- What the registries last answered, by full image name: stacks share it.
CREATE TABLE image_checks (
	image       TEXT PRIMARY KEY,
	digest      TEXT NOT NULL DEFAULT '',
	reason      TEXT NOT NULL DEFAULT '',
	failure     TEXT NOT NULL DEFAULT '',
	answered_at TIMESTAMP
);
ALTER TABLE stacks ADD COLUMN former_volumes TEXT NOT NULL DEFAULT '{}';
`,
	// 20: alerts (0.2.10). The whole release has this one: it may change until
	// then. The Alerts, open and closed; what was last seen of each container that
	// ran, by ID; the webhooks, with their address and token sealed together; what
	// is sent of the Alerts, and to whom.
	`
CREATE TABLE alerts (
	id        TEXT PRIMARY KEY,
	kind      TEXT NOT NULL,
	subject   TEXT NOT NULL,
	type      TEXT NOT NULL,
	level     TEXT NOT NULL,
	figures   TEXT NOT NULL,
	opened_at TIMESTAMP NOT NULL,
	muted_at  TIMESTAMP,
	muted_by  TEXT NOT NULL DEFAULT '',
	closed_at TIMESTAMP,
	-- One of the Closed codes, and who closed it by hand.
	closed_why TEXT NOT NULL DEFAULT '',
	closed_by  TEXT NOT NULL DEFAULT ''
);
CREATE INDEX alerts_closed ON alerts(closed_at);
CREATE TABLE container_states (
	container     TEXT PRIMARY KEY,
	state         TEXT NOT NULL,
	-- How it ended; all empty while it runs.
	exit_code     INTEGER NOT NULL,
	out_of_memory BOOLEAN NOT NULL,
	unseen        BOOLEAN NOT NULL,
	ended_at      TIMESTAMP
);
-- The number of a deleted webhook is never given again: a Destination is known by it.
CREATE TABLE webhooks (
	id              INTEGER PRIMARY KEY AUTOINCREMENT,
	name            TEXT NOT NULL UNIQUE COLLATE NOCASE,
	format          TEXT NOT NULL,
	target          TEXT NOT NULL,
	last_success_at TIMESTAMP
);
-- What each Destination was told of the Alerts, and what waits to be sent to it.
CREATE TABLE alert_news (
	destination TEXT NOT NULL,
	alert_id    TEXT NOT NULL,
	event       TEXT NOT NULL,
	since       TIMESTAMP NOT NULL,
	sent_at     TIMESTAMP,
	-- How many times it failed, and when it is tried again.
	tries       INTEGER NOT NULL DEFAULT 0,
	retry_at    TIMESTAMP,
	PRIMARY KEY (destination, alert_id)
);
-- How each Destination does. Without a row: nothing failed, and nothing was recalled.
CREATE TABLE alert_destinations (
	destination    TEXT PRIMARY KEY,
	failing_since  TIMESTAMP,
	broken         BOOLEAN NOT NULL,
	failure_status INTEGER NOT NULL,
	failure_why    TEXT NOT NULL,
	reminded_at    TIMESTAMP
);
ALTER TABLE users ADD COLUMN alert_emails INTEGER NOT NULL DEFAULT 1;
-- The Heartbeat: one row while it is on.
CREATE TABLE heartbeat (
	id                  INTEGER PRIMARY KEY CHECK (id = 1),
	target              TEXT NOT NULL,
	last_success_at     TIMESTAMP,
	last_failure_at     TIMESTAMP,
	last_failure_status INTEGER NOT NULL DEFAULT 0,
	last_failure_why    TEXT NOT NULL DEFAULT ''
);
`,
}

// migrationSteps are the parts of migrations, by number, that SQL cannot
// express. Each runs after the SQL of its migration, in its transaction.
var migrationSteps = map[int]func(context.Context, *sql.Tx) error{
	9:  cleanTitles,
	11: giveOwnerCertificateEmail,
}

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return err
	}
	var v int
	err := s.db.QueryRowContext(ctx, `SELECT version FROM schema_version`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO schema_version(version) VALUES (0)`); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("store: database schema version %d is newer than this binary supports (%d)", v, len(migrations))
	}
	for i := v; i < len(migrations); i++ {
		if err := s.tx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
				return fmt.Errorf("migration %d: %w", i+1, err)
			}
			if step := migrationSteps[i+1]; step != nil {
				if err := step(ctx, tx); err != nil {
					return fmt.Errorf("migration %d: %w", i+1, err)
				}
			}
			_, err := tx.ExecContext(ctx, `UPDATE schema_version SET version = ?`, i+1)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// querier is the database, or a transaction on it.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// execer is too, to write.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// isUnique reports whether err is a SQLite unique-constraint violation.
func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func nullTime(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}
