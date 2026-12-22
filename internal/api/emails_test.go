package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

// Each User's e-mail address is their own: these tests cover who may have
// which, and what apps get to know through Authelia's users file.

// setEmail edits a User's e-mail as c, keeping their display name.
func (e *env) setEmail(c *client, user, address string) resp {
	e.t.Helper()
	return c.do("PUT", userPath(e.userID(user), ""), map[string]string{"display_name": user, "email": address})
}

func mustEmail(t *testing.T, e *env, c *client, user, address string) {
	t.Helper()
	if r := e.setEmail(c, user, address); r.Status != 200 || r.Body["email"] != address {
		t.Fatalf("%s gets %q: %d %s", user, address, r.Status, r.Raw)
	}
}

// shareEmail stores addresses directly, without the check that each is free.
func (e *env) shareEmail(addresses map[string]string) {
	e.t.Helper()
	db := e.openDB()
	for user, address := range addresses {
		if _, err := db.Exec(`UPDATE users SET email = ? WHERE username = ?`, address, user); err != nil {
			e.t.Fatal(err)
		}
	}
}

// appEmails is the address of each User in Authelia's users file, and so the
// one apps get.
func (e *env) appEmails() string {
	e.t.Helper()
	out := map[string]string{}
	for name, u := range e.autheliaUsers() {
		out[name] = u.Email
	}
	return fmt.Sprint(out)
}

// flagged lists the Users whose address is flagged as shared.
func flagged(c *client) string {
	c.t.Helper()
	var out []string
	for _, u := range c.do("GET", "/api/users", nil).array() {
		if u["email_shared"] == true {
			out = append(out, u["username"].(string))
		}
	}
	return strings.Join(out, " ")
}

func refusedEmail(t *testing.T, what string, r resp, why string) {
	t.Helper()
	details, _ := r.Body["details"].(map[string]any)
	if r.Status != 400 || details["field"] != "email" || !strings.Contains(errorMessage(r), why) {
		t.Errorf("%s: %d %s", what, r.Status, r.Raw)
	}
}

const (
	emailTaken    = "is already used by another User"
	emailReserved = "is reserved by a pending Invite"
)

func TestAppsOnlyGetAUsersOwnEmail(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	owner := e.signedIn(testUser)
	mustEmail(t, e, owner, "bob", "Bob@example.com")
	// The Owner has the certificate address; carol has none.
	if got, want := e.appEmails(), "map[admin:ops@example.com bob:Bob@example.com carol:]"; got != want {
		t.Fatalf("own addresses:\n got  %s\n want %s", got, want)
	}

	// Shared, whatever the case: nobody's.
	e.addUser("dave")
	e.shareEmail(map[string]string{"carol": "family@example.com", "dave": "Family@Example.com"})
	if r := owner.do("POST", "/api/config/apply", nil); r.Status != 200 {
		t.Fatalf("apply: %d %s", r.Status, r.Raw)
	}
	if got, want := e.appEmails(), "map[admin:ops@example.com bob:Bob@example.com carol: dave:]"; got != want {
		t.Fatalf("shared address:\n got  %s\n want %s", got, want)
	}
	if got := flagged(owner); got != "carol dave" {
		t.Errorf("flagged: %s", got)
	}

	// The rest of a flagged User can be edited, in any case of the address.
	for _, same := range []string{"family@example.com", "FAMILY@example.com"} {
		if r := owner.do("PUT", userPath(e.userID("carol"), ""), map[string]string{"display_name": "Carol D.", "email": same}); r.Status != 200 || r.Body["display_name"] != "Carol D." || r.Body["email_shared"] != true {
			t.Errorf("editing the name: %d %s", r.Status, r.Raw)
		}
	}
	// Once one of them has another address, both get their own.
	mustEmail(t, e, owner, "dave", "dave@example.com")
	if got, want := e.appEmails(), "map[admin:ops@example.com bob:Bob@example.com carol:FAMILY@example.com dave:dave@example.com]"; got != want {
		t.Errorf("fixed:\n got  %s\n want %s", got, want)
	}
	if got := flagged(owner); got != "" {
		t.Errorf("still flagged: %s", got)
	}
}

func TestAnEmailBelongsToOneUserOrInvite(t *testing.T) {
	t.Parallel()
	e := inviteEnv(t)
	bob := e.signedIn("bob")
	mustEmail(t, e, bob, "carol", "carol@example.com")
	r, _ := invite(t, bob, map[string]any{"username": "dave", "email": "dave@example.com"})
	if r.Status != 200 {
		t.Fatalf("invite: %d %s", r.Status, r.Raw)
	}
	for address, why := range map[string]string{
		"ops@example.com":   emailTaken,
		"carol@example.com": emailTaken,
		"Carol@Example.COM": emailTaken,
		"dave@example.com":  emailReserved,
		"DAVE@example.com":  emailReserved,
	} {
		refusedEmail(t, "User with "+address, e.setEmail(bob, "bob", address), why)
		r, _ := invite(t, bob, map[string]any{"username": "erin", "email": address})
		refusedEmail(t, "Invite with "+address, r, why)
	}
	if u, _ := e.store.GetUserByName(t.Context(), "bob"); u.Email != "" {
		t.Errorf("bob got %q", u.Email)
	}

	// Several Users and Invites may have none.
	mustEmail(t, e, bob, "bob", "")
	for _, name := range []string{"frank", "grace"} {
		if r, _ := invite(t, bob, map[string]any{"username": name}); r.Status != 200 {
			t.Errorf("invite without an e-mail: %d %s", r.Status, r.Raw)
		}
	}
	// A revoked Invite holds its address no more.
	if r := bob.do("DELETE", "/api/links/"+jsonID(r.Body["id"]), nil); r.Status != 200 {
		t.Fatalf("revoke: %d %s", r.Status, r.Raw)
	}
	mustEmail(t, e, bob, "bob", "dave@example.com")
	// Nor does an expired one.
	if r, _ := invite(t, bob, map[string]any{"username": "heidi", "email": "heidi@example.com"}); r.Status != 200 {
		t.Fatalf("invite: %d %s", r.Status, r.Raw)
	}
	e.store.SetClock(func() time.Time { return time.Now().UTC().Add(store.LinkTTL + time.Minute) })
	defer e.store.SetClock(func() time.Time { return time.Now().UTC() })
	if r, _ := invite(t, bob, map[string]any{"username": "ivan", "email": "heidi@example.com"}); r.Status != 200 {
		t.Errorf("address of an expired Invite: %d %s", r.Status, r.Raw)
	}
}

// The address is checked when the Invite is accepted too.
func TestAcceptingAnInviteNeedsAnUnusedEmail(t *testing.T) {
	t.Parallel()
	e := inviteEnv(t)
	bob := e.signedIn("bob")
	_, token := invite(t, bob, map[string]any{"username": "dave", "email": "dave@example.com"})
	e.shareEmail(map[string]string{"carol": "Dave@example.com"})
	if r, _ := e.accept(token, invitedPassword); r.Status != 409 || r.code() != "email_taken" {
		t.Fatalf("accepted: %d %s", r.Status, r.Raw)
	}
	if u, err := e.store.GetUserByName(t.Context(), "dave"); err == nil {
		t.Fatalf("dave exists: %+v", u)
	}
	assertAudit(t, e, "invite.accept dave false")
	// Free again, the same link works.
	mustEmail(t, e, bob, "carol", "")
	if r, _ := e.accept(token, invitedPassword); r.Status != 200 {
		t.Fatalf("once free: %d %s", r.Status, r.Raw)
	}
	if got := e.autheliaUsers()["dave"].Email; got != "dave@example.com" {
		t.Errorf("dave's address: %q", got)
	}
}

// The files of a version made before 0.2.3 come back as they were, with the
// present e-mails.
func TestRestoringAnOldVersionKeepsThePresentEmails(t *testing.T) {
	t.Parallel()
	e, owner := appliedEnv(t)
	bundle, err := json.Marshal(map[string][]byte{"config": []byte("theme: dark\n"),
		"users": []byte("users:\n  admin: {email: old@example.com, displayname: Boss}\n  carol: {email: ops@example.com}\n  gone: {email: ops@example.com}\n")})
	if err != nil {
		t.Fatal(err)
	}
	mustRestore(t, owner, e.oldVersion("authelia", string(bundle), nil, ""))
	if got := e.appEmails(); got != "map[admin:ops@example.com carol: gone:]" {
		t.Errorf("restored addresses: %s", got)
	}
	if got := e.autheliaUsers()["admin"].DisplayName; got != "Boss" {
		t.Errorf("restored display name: %q", got)
	}
}

// seed024 writes a Marineris 0.2.4 database: the Owner testUser and the User
// carol, with these e-mails and this certificate address.
func seed024(t *testing.T, path, ownerEmail, carolEmail, certificate string) {
	t.Helper()
	schema, err := os.ReadFile("testdata/schema-0.2.4.sql")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(string(schema))
	// The Owner is neither the first User nor the only Administrator.
	exec(`INSERT INTO users(id, username, display_name, email, password_hash, webauthn_id, created_at, updated_at) VALUES (1, 'carol', 'Carol', ?, 'h', 'c', ?, ?), (2, ?, 'Admin', ?, 'h', 'a', ?, ?)`,
		carolEmail, now, now, testUser, ownerEmail, now, now)
	exec(`INSERT INTO group_members(user_id, group_id) SELECT u.id, g.id FROM users u, groups g WHERE g.name = 'admins'`)
	exec(`INSERT INTO settings(key, value) VALUES ('owner_user_id', '2'), ('global', json_object('setup_complete', json('true'), 'acme_email', ?, 'ui_host', ?, 'ui_protect_with_authelia', json('true'), 'auth_subdomain', 'auth'))`,
		certificate, uiHost)
}

func TestUpgradeFrom024GivesTheOwnerTheCertificateEmail(t *testing.T) {
	t.Parallel()
	const ops = "ops@example.com"
	for name, tc := range map[string]struct{ owner, carol, certificate, want, flagged string }{
		"none of their own":          {"", "", ops, "map[admin:ops@example.com carol:]", ""},
		"their own":                  {"me@example.com", "", ops, "map[admin:me@example.com carol:]", ""},
		"another User has it":        {"", "OPS@example.com", ops, "map[admin: carol:OPS@example.com]", ""},
		"shared":                     {"us@example.com", "Us@example.com", ops, "map[admin: carol:]", "carol admin"},
		"not one a User may have":    {"", "", `"o ps"@example.com`, "map[admin: carol:]", ""},
		"no certificate address yet": {"", "", "", "map[admin: carol:]", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnvWith(t, func(path string) { seed024(t, path, tc.owner, tc.carol, tc.certificate) })
			owner := e.signedIn(testUser)
			// What the server does when it starts; Caddy needs the
			// certificate address, Authelia does not.
			if err := e.configs.ApplyAuthelia(t.Context(), "system", "startup"); err != nil {
				t.Fatal(err)
			}
			if got := e.appEmails(); got != tc.want {
				t.Errorf("addresses given to apps:\n got  %s\n want %s", got, tc.want)
			}
			if got := flagged(owner); got != tc.flagged {
				t.Errorf("flagged: %q", got)
			}
		})
	}
}
