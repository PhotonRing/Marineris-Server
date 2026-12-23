-- The database schema of Marineris 0.2.7 (store migrations 1 to 18), frozen
-- for the upgrade test. Never edit: it stands for databases in the field.
CREATE TABLE schema_version (version INTEGER NOT NULL);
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
	created_at     TIMESTAMP NOT NULL,
	updated_at     TIMESTAMP NOT NULL
, authelia_totp TEXT NOT NULL DEFAULT '', display_name TEXT NOT NULL DEFAULT '', email TEXT NOT NULL DEFAULT '', disabled INTEGER NOT NULL DEFAULT 0);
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
	updated_at  TIMESTAMP NOT NULL, hub_title TEXT NOT NULL DEFAULT '', hub_subtitle TEXT NOT NULL DEFAULT '', hub_icon_link TEXT NOT NULL DEFAULT '', hub_visibility TEXT NOT NULL DEFAULT 'users',
	UNIQUE(host, path_prefix)
);
CREATE TABLE stacks (
	name        TEXT PRIMARY KEY,
	compose     TEXT NOT NULL,
	env         TEXT NOT NULL DEFAULT '',
	created_at  TIMESTAMP NOT NULL,
	updated_at  TIMESTAMP NOT NULL,
	deployed_at TIMESTAMP
, acceptances TEXT NOT NULL DEFAULT '');
CREATE TABLE config_history (
	id         INTEGER PRIMARY KEY,
	component  TEXT NOT NULL,
	created_at TIMESTAMP NOT NULL,
	actor      TEXT NOT NULL,
	reason     TEXT NOT NULL,
	content    TEXT NOT NULL,
	status     TEXT NOT NULL,
	error      TEXT NOT NULL DEFAULT ''
, inputs TEXT NOT NULL DEFAULT '', overridden INTEGER NOT NULL DEFAULT 0);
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
CREATE TABLE route_icons (
	route_id     INTEGER PRIMARY KEY REFERENCES routes(id) ON DELETE CASCADE,
	content_type TEXT NOT NULL,
	data         BLOB NOT NULL,
	updated_at   TIMESTAMP NOT NULL
);
CREATE TABLE images (
	kind         TEXT NOT NULL,
	key          TEXT NOT NULL,
	content_type TEXT NOT NULL,
	data         BLOB NOT NULL,
	updated_at   TIMESTAMP NOT NULL,
	PRIMARY KEY (kind, key)
);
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
CREATE TABLE overrides (
	component        TEXT PRIMARY KEY,
	text             TEXT NOT NULL,
	updated_by       TEXT NOT NULL,
	updated_at       TIMESTAMP NOT NULL,
	suspended        INTEGER NOT NULL DEFAULT 0,
	suspended_reason TEXT NOT NULL DEFAULT ''
);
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
, auth TEXT NOT NULL DEFAULT 'authelia', public INTEGER NOT NULL DEFAULT 0, pkce INTEGER NOT NULL DEFAULT 1, id_token_claims INTEGER NOT NULL DEFAULT 0, refresh_tokens INTEGER NOT NULL DEFAULT 0, secret_method TEXT NOT NULL DEFAULT 'client_secret_basic', route_id INTEGER REFERENCES routes(id) ON DELETE SET NULL, preset TEXT NOT NULL DEFAULT '');
CREATE INDEX oidc_clients_domain ON oidc_clients(domain_id);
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
CREATE UNIQUE INDEX oidc_clients_route ON oidc_clients(route_id);
CREATE TABLE trusted_addresses (
	id         INTEGER PRIMARY KEY,
	address    TEXT NOT NULL UNIQUE,
	note       TEXT NOT NULL,
	ends_at    TIMESTAMP,
	created_by TEXT NOT NULL,
	created_at TIMESTAMP NOT NULL,
	updated_at TIMESTAMP NOT NULL
);
INSERT INTO schema_version(version) VALUES (18);
INSERT INTO groups(name, builtin, created_at) VALUES ('admins', 1, CURRENT_TIMESTAMP), ('proxy-admins', 1, CURRENT_TIMESTAMP);
