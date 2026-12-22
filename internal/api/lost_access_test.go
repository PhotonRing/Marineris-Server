package api

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

// grantTables are where Authelia 4.39 keeps what a User has granted an app.
var grantTables = []string{
	"oauth2_access_token_session", "oauth2_authorization_code_session", "oauth2_consent_preconfiguration",
	"oauth2_consent_session", "oauth2_device_code_session", "oauth2_openid_connect_session",
	"oauth2_pkce_request_session", "oauth2_refresh_token_session",
}

// autheliaDB gives the server the database of a real Authelia, with its foreign
// keys enforced on this connection only, as Authelia does not. Deleting a User
// then reaches it too.
func (e *env) autheliaDB() *sql.DB {
	e.t.Helper()
	schema, err := os.ReadFile("../authelia/testdata/database-4.39.28.sql")
	if err != nil {
		e.t.Fatal(err)
	}
	dir := e.srv.Config.AutheliaDataDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		e.t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "db.sqlite3")+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { db.Close() })
	e.exec(db, string(schema))
	e.autheliaKeys.deleteUser = e.configs.DeleteAutheliaUser
	return db
}

func (e *env) exec(db *sql.DB, query string, args ...any) {
	e.t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
}

// grant writes what Authelia stores when user signs in to the app: a remembered
// Consent, a code and every kind of token.
func (e *env) grant(db *sql.DB, user, clientID string) {
	e.t.Helper()
	subject, challenge := "subject-of-"+user, clientID+"/"+user
	e.exec(db, `INSERT INTO user_opaque_identifier (service, sector_id, username, identifier) VALUES ('openid', '', ?, ?) ON CONFLICT DO NOTHING`, user, subject)
	e.exec(db, `INSERT INTO oauth2_consent_preconfiguration (client_id, subject, scopes) VALUES (?, ?, 'openid')`, clientID, subject)
	e.exec(db, `INSERT INTO oauth2_consent_session (challenge_id, client_id, subject, authorized, granted, form_data, requested_scopes, granted_scopes, preconfiguration)
		VALUES (?, ?, ?, 1, 1, '', 'openid', 'openid', last_insert_rowid())`, challenge, clientID, subject)
	for _, table := range grantTables {
		if strings.HasPrefix(table, "oauth2_consent") {
			continue
		}
		columns, values := "", ""
		if table == "oauth2_device_code_session" {
			columns, values = ", user_code_signature, status", ", '', 0"
		}
		e.exec(db, `INSERT INTO `+table+` (challenge_id, request_id, client_id, signature, subject, requested_scopes, granted_scopes, form_data, session_data`+columns+`)
			VALUES (?1, ?1, ?2, ?1, ?3, '', '', '', x''`+values+`)`, challenge, clientID, subject)
	}
}

// grants lists what is left in Authelia's database, "client/User", once the
// changes are applied. All the tables must agree.
func (e *env) grants(db *sql.DB) string {
	e.t.Helper()
	e.srv.Wait()
	var first string
	for i, table := range grantTables {
		var got string
		if err := db.QueryRow(`SELECT COALESCE(group_concat(found, ' '), '') FROM
			(SELECT client_id || '/' || COALESCE(replace(subject, 'subject-of-', ''), '') AS found FROM ` + table + ` ORDER BY found)`).Scan(&got); err != nil {
			e.t.Fatal(err)
		}
		if i == 0 {
			first = got
		} else if got != first {
			e.t.Errorf("%s has %q, %s has %q", table, got, grantTables[0], first)
		}
	}
	return first
}

// subjects lists the Users Authelia has an OIDC subject for.
func (e *env) subjects(db *sql.DB) string {
	e.t.Helper()
	e.srv.Wait()
	var got string
	if err := db.QueryRow(`SELECT COALESCE(group_concat(username, ' '), '') FROM (SELECT username FROM user_opaque_identifier ORDER BY username)`).Scan(&got); err != nil {
		e.t.Fatal(err)
	}
	return got
}

// lostAccess lists the audited deletions, oldest first.
func (e *env) lostAccess() string {
	e.t.Helper()
	out := e.audited("oidc_client.access_ended", "%[1]s %[3]s %[4]v %[5]s")
	slices.Reverse(out)
	return strings.Join(out, "\n")
}

// lostAccessEnv has two clients: nextcloud Restricted to the family Group and
// dave, and photos open to any User. carol (family) and dave have signed in to
// both, the Owner to photos.
func lostAccessEnv(t *testing.T) (e *env, owner *client, db *sql.DB, cloud, photos string) {
	t.Helper()
	e, owner, domain := oidcAccessEnv(t)
	cloud, _ = mustCreateClient(t, owner, cloudClient(domain, restrictedTo([]int64{e.userID("dave")}, "family")))
	photos, _ = mustCreateClient(t, owner, cloudClient(domain, map[string]any{"client_id": "photos", "name": "Photos"}))
	db = e.autheliaDB()
	for _, user := range []string{"carol", "dave"} {
		e.grant(db, user, "nextcloud")
		e.grant(db, user, "photos")
	}
	e.grant(db, testUser, "photos")
	return e, owner, db, cloud, photos
}

const allGrants = "nextcloud/carol nextcloud/dave photos/admin photos/carol photos/dave"

func TestLosingAccessEndsTheTokensAndConsent(t *testing.T) {
	t.Parallel()
	const (
		withoutCarol = "nextcloud/dave photos/admin photos/dave"
		onlyPhotos   = "photos/admin photos/carol photos/dave"
	)
	entry := func(client, id, user, why string) string {
		return fmt.Sprintf("system %s true client ID %s; tokens and Consent of User %s deleted: %s", client, id, user, why)
	}
	for name, c := range map[string]struct {
		change func(t *testing.T, e *env, owner *client, cloud string)
		left   string
		audit  []string
	}{
		"an unrelated change": {func(t *testing.T, e *env, owner *client, _ string) {
			mustRoute(t, owner, "PUT", userPath(e.userID("carol"), ""), map[string]any{"display_name": "Carol", "email": "carol@example.org"})
		}, allGrants, nil},
		"a renamed Group": {func(t *testing.T, e *env, owner *client, _ string) {
			mustRoute(t, owner, "PUT", "/api/groups/family", map[string]any{"name": "home"})
		}, allGrants, nil},
		"User disabled": {func(t *testing.T, e *env, owner *client, _ string) {
			mustRoute(t, owner, "POST", userPath(e.userID("carol"), "/disable"), nil)
		}, withoutCarol, []string{entry("Family cloud", "nextcloud", "carol", "the User is disabled"), entry("Photos", "photos", "carol", "the User is disabled")}},
		"User deleted": {func(t *testing.T, e *env, owner *client, _ string) {
			mustRoute(t, owner, "DELETE", userPath(e.userID("carol"), ""), nil)
		}, withoutCarol, []string{entry("Family cloud", "nextcloud", "carol", "the User was deleted"), entry("Photos", "photos", "carol", "the User was deleted")}},
		"Reset link": {func(t *testing.T, e *env, owner *client, _ string) {
			if r, _ := resetLink(t, owner, e.userID("carol"), "password"); r.Status != 200 {
				t.Fatalf("reset: %d %s", r.Status, r.Raw)
			}
		}, withoutCarol, []string{entry("Family cloud", "nextcloud", "carol", "a Reset link blocks the User"), entry("Photos", "photos", "carol", "a Reset link blocks the User")}},
		"off the Allow-list": {func(t *testing.T, e *env, owner *client, cloud string) {
			mustRoute(t, owner, "PUT", cloud, map[string]any{"name": "Family cloud", "domain_id": owner.do("GET", cloud, nil).Body["domain_id"],
				"auth": store.AuthRestricted, "allow_list": map[string]any{"groups": []string{"family"}}})
		}, "nextcloud/carol photos/admin photos/carol photos/dave", []string{entry("Family cloud", "nextcloud", "dave", "the User is not on the Allow-list")}},
		"out of the Group": {func(t *testing.T, e *env, owner *client, _ string) {
			mustRoute(t, owner, "PUT", userPath(e.userID("carol"), "/groups"), map[string]any{"groups": []string{}})
		}, "nextcloud/dave photos/admin photos/carol photos/dave", []string{entry("Family cloud", "nextcloud", "carol", "the User is not on the Allow-list")}},
		"Group deleted": {func(t *testing.T, e *env, owner *client, _ string) {
			mustRoute(t, owner, "DELETE", "/api/groups/family", nil)
		}, "nextcloud/dave photos/admin photos/carol photos/dave", []string{entry("Family cloud", "nextcloud", "carol", "the User is not on the Allow-list")}},
		"client off": {func(t *testing.T, e *env, owner *client, cloud string) {
			mustRoute(t, owner, "POST", cloud+"/disable", nil)
		}, onlyPhotos, []string{entry("Family cloud", "nextcloud", "carol", "the client is off"), entry("Family cloud", "nextcloud", "dave", "the client is off")}},
		"client deleted": {func(t *testing.T, e *env, owner *client, cloud string) {
			mustRoute(t, owner, "DELETE", cloud, nil)
		}, onlyPhotos, []string{entry("nextcloud", "nextcloud", "carol", "the client was deleted"), entry("nextcloud", "nextcloud", "dave", "the client was deleted")}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, owner, db, cloud, _ := lostAccessEnv(t)
			c.change(t, e, owner, cloud)
			if got := e.grants(db); got != c.left {
				t.Errorf("left: %q, want %q", got, c.left)
			}
			got := strings.Split(e.lostAccess(), "\n")
			slices.Sort(got)
			if want := append([]string{}, c.audit...); strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("audit:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			// Nothing refers to rows that are gone.
			var broken int
			if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&broken); err != nil || broken != 0 {
				t.Errorf("%d rows refer to deleted ones (%v)", broken, err)
			}
			// A second pass finds nothing more to do.
			e.configs.EndLostAccess(context.Background())
			if again := e.lostAccess(); len(strings.Split(again, "\n")) != len(got) || e.grants(db) != c.left {
				t.Errorf("a second pass did something:\n%s", again)
			}
		})
	}
}

// A refused change takes nothing from anyone: the client is still on.
func TestAFailedChangeKeepsTheTokens(t *testing.T) {
	t.Parallel()
	e, owner, db, cloud, _ := lostAccessEnv(t)
	e.unhealthyWhen(func(config string) bool { return !hasNextcloud(config) })
	if r := owner.do("POST", cloud+"/disable", nil); r.Status != 502 {
		t.Fatalf("unhealthy: %d %s", r.Status, r.Raw)
	}
	if got := e.grants(db); got != allGrants || e.lostAccess() != "" {
		t.Errorf("left: %q; audit: %s", got, e.lostAccess())
	}
}

func TestHousekeepingEndsWhatWasIssuedDuringTheChange(t *testing.T) {
	t.Parallel()
	e, owner, db, _, _ := lostAccessEnv(t)
	mustRoute(t, owner, "POST", userPath(e.userID("carol"), "/disable"), nil)
	mustRoute(t, owner, "DELETE", userPath(e.userID("dave"), ""), nil)
	left := "photos/admin"
	if got := e.grants(db); got != left {
		t.Fatalf("after the changes: %q", got)
	}
	// Tokens written just after, one for a User Authelia no longer knows and one
	// whose subject is known to nobody.
	e.grant(db, "carol", "photos")
	e.grant(db, "dave", "photos")
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(context.Background(), `PRAGMA foreign_keys = 0; DELETE FROM user_opaque_identifier WHERE username = 'dave'; PRAGMA foreign_keys = 1`); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	// A sign-in that has just started belongs to nobody yet.
	e.exec(db, `INSERT INTO oauth2_consent_session (challenge_id, client_id, form_data, requested_scopes, granted_scopes) VALUES ('new', 'photos', '', '', '')`)

	e.configs.EndLostAccess(context.Background())
	var started int
	if err := db.QueryRow(`SELECT COUNT(*) FROM oauth2_consent_session WHERE subject IS NULL`).Scan(&started); err != nil || started != 1 {
		t.Errorf("sign-ins under way: %d %v", started, err)
	}
	e.exec(db, `DELETE FROM oauth2_consent_session WHERE subject IS NULL`)
	if got := e.grants(db); got != left {
		t.Errorf("after housekeeping: %q, want %q", got, left)
	}
	if log := e.lostAccess(); !strings.HasSuffix(log, "tokens and Consent of User (unknown) deleted: the User was deleted") {
		t.Errorf("audit:\n%s", log)
	}
}

// A later User with the same Username must not get the OIDC subject of a deleted
// one, even when a sign-in under way made it again.
func TestTheOIDCSubjectOfADeletedUserGoes(t *testing.T) {
	t.Parallel()
	e, owner, db, _, _ := lostAccessEnv(t)
	mustRoute(t, owner, "POST", userPath(e.userID("dave"), "/disable"), nil)
	mustRoute(t, owner, "DELETE", userPath(e.userID("carol"), ""), nil)
	if got := e.subjects(db); got != "admin dave" { // a Disabled User may come back
		t.Fatalf("after the changes: %q", got)
	}
	pass := func(step, grants, subjects string) {
		t.Helper()
		e.configs.EndLostAccess(context.Background())
		if g, s := e.grants(db), e.subjects(db); g != grants || s != subjects {
			t.Errorf("%s: grants %q, subjects %q; want %q, %q", step, g, s, grants, subjects)
		}
	}
	e.grant(db, "carol", "photos")
	// While something of theirs cannot be deleted, it stays known as theirs.
	e.exec(db, `CREATE TRIGGER stuck BEFORE DELETE ON oauth2_consent_session BEGIN SELECT RAISE(ABORT, 'stuck'); END`)
	pass("a deletion that fails", "photos/admin photos/carol", "admin carol dave")
	e.exec(db, `DROP TRIGGER stuck`)
	pass("the next pass", "photos/admin", "admin dave")
	// A subject alone, as a sign-in that stops at the Consent leaves it.
	e.exec(db, `INSERT INTO user_opaque_identifier (service, sector_id, username, identifier) VALUES ('openid', '', 'carol', 'x')`)
	pass("a subject alone", "photos/admin", "admin dave")
}

// A User or client that cannot be read must cost nobody their tokens.
func TestUnreadableUsersOrClientsKeepEveryToken(t *testing.T) {
	t.Parallel()
	for name, damage := range map[string]string{
		"a User":            `UPDATE users SET recovery_codes = '{' WHERE username = 'carol'`,
		"no User at all":    `PRAGMA foreign_keys = 0; DELETE FROM users`,
		"a client":          `UPDATE oidc_clients SET callbacks = '{' WHERE client_id = 'photos'`,
		"the Allow-lists":   `DROP TABLE oidc_client_allow`,
		"the OIDC clients":  `ALTER TABLE oidc_clients RENAME TO gone`,
		"the Group members": `ALTER TABLE group_members RENAME TO gone`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, _, db, _, _ := lostAccessEnv(t)
			e.srv.Wait()
			e.exec(db, `INSERT INTO user_opaque_identifier (service, sector_id, username, identifier) VALUES ('openid', '', 'erased', 'x')`)
			e.exec(e.openDB(), damage)
			for range 2 { // the same failure is logged once
				e.configs.EndLostAccess(context.Background())
			}
			if got := e.grants(db); got != allGrants {
				t.Errorf("left: %q", got)
			}
			if got := e.subjects(db); got != "admin carol dave erased" {
				t.Errorf("subjects left: %q", got)
			}
			if n := strings.Count(e.log.String(), "not all deleted yet"); n != 1 {
				t.Errorf("logged %d times:\n%s", n, e.log)
			}
		})
	}
}

// The deletion failing does not undo the change; the next pass does the rest.
func TestAFailedDeletionOfTokensIsRetried(t *testing.T) {
	t.Parallel()
	e, owner, db, _, _ := lostAccessEnv(t)
	e.exec(db, `CREATE TRIGGER stuck BEFORE DELETE ON oauth2_consent_session WHEN OLD.client_id = 'photos' BEGIN SELECT RAISE(ABORT, 'stuck'); END`)
	mustRoute(t, owner, "POST", userPath(e.userID("carol"), "/disable"), nil)
	// Whole or not at all, and the other client's are gone all the same.
	if got := e.grants(db); got != "nextcloud/dave photos/admin photos/carol photos/dave" {
		t.Errorf("after the failure: %q", got)
	}
	if u := e.autheliaUsers()["carol"]; !u.Disabled {
		t.Error("the User is not disabled in Authelia")
	}
	if !strings.Contains(e.log.String(), "stuck") || strings.Contains(e.lostAccess(), "Photos") {
		t.Errorf("audit: %s\nlog: %s", e.lostAccess(), e.log)
	}
	e.exec(db, `DROP TRIGGER stuck`)
	e.configs.EndLostAccess(context.Background())
	if got := e.grants(db); got != "nextcloud/dave photos/admin photos/dave" || !strings.Contains(e.lostAccess(), "Photos") {
		t.Errorf("after the next pass: %q", got)
	}
}

func TestTablesAutheliaDoesNotHaveAreSkipped(t *testing.T) {
	t.Parallel()
	e, owner, db, _, _ := lostAccessEnv(t)
	e.exec(db, `DROP TABLE oauth2_device_code_session`)
	mustRoute(t, owner, "POST", userPath(e.userID("carol"), "/disable"), nil)
	mustRoute(t, owner, "DELETE", userPath(e.userID("dave"), ""), nil)
	e.srv.Wait()
	for _, table := range grantTables {
		if table == "oauth2_device_code_session" {
			continue
		}
		var left string
		if err := db.QueryRow(`SELECT group_concat(client_id || '/' || subject) FROM ` + table).Scan(&left); err != nil || left != "photos/subject-of-admin" {
			t.Errorf("%s: %q %v", table, left, err)
		}
	}

	// Nobody can tell whose tokens these are: they stay.
	e.exec(db, `PRAGMA foreign_keys = 0; ALTER TABLE user_opaque_identifier RENAME TO elsewhere`)
	e.configs.EndLostAccess(context.Background())
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM oauth2_refresh_token_session`).Scan(&n); err != nil || n != 1 {
		t.Errorf("without the table of subjects: %d left, %v", n, err)
	}
	// Deleting a User says so, and deletes the rest all the same.
	e.exec(db, `INSERT INTO totp_configurations (username, secret) VALUES ('carol', x'01')`)
	if r := owner.do("DELETE", userPath(e.userID("carol"), ""), nil); r.Status != 200 || r.Body["warning"] == nil {
		t.Errorf("deletion without the table of subjects: %d %s", r.Status, r.Raw)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM totp_configurations`).Scan(&n); err != nil || n != 0 {
		t.Errorf("authenticators left: %d %v", n, err)
	}
}

// Authelia writes to its database all the time: its lock is waited for.
func TestABusyAutheliaDatabaseIsWaitedFor(t *testing.T) {
	t.Parallel()
	e, owner, db, cloud, _ := lostAccessEnv(t)
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), `BEGIN IMMEDIATE; UPDATE oauth2_refresh_token_session SET active = 1`); err != nil {
		t.Fatal(err)
	}
	released := make(chan error, 1)
	time.AfterFunc(300*time.Millisecond, func() {
		_, err := conn.ExecContext(context.Background(), `COMMIT`)
		released <- err
	})
	mustRoute(t, owner, "POST", cloud+"/disable", nil)
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	if got := e.grants(db); got != "photos/admin photos/carol photos/dave" {
		t.Errorf("left: %q\n%s", got, e.log)
	}
}
