package api

import (
	"fmt"
	"testing"

	"github.com/photonring/marineris-server/internal/store"
)

// What "/" shows without Authelia in front follows from two facts /api/meta
// tells: whether the request has a session, and whether the Hub is open.
func TestMetaTellsWhatTheHomePageShows(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	expect := func(what string, c *client, signedIn, open bool) {
		t.Helper()
		r := c.do("GET", "/api/meta", nil)
		got := fmt.Sprint(r.Status, r.Body["signed_in"], r.Body["hub_open_to_visitors"])
		if want := fmt.Sprint(200, signedIn, open); got != want || r.Header.Get("Set-Cookie") != "" {
			t.Errorf("%s: %s, want %s; cookies %q", what, got, want, r.Header.Get("Set-Cookie"))
		}
	}
	openTo := func(on bool) {
		t.Helper()
		if _, err := e.store.UpdateSettings(t.Context(), func(s *store.Settings) error { s.HubOpenToVisitors = on; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	openTo(true)
	expect("before setup", e.edgeClient(), false, false)
	openTo(false)
	_, secret := e.completeSetup()
	expect("closed", e.edgeClient(), false, false)
	openTo(true)
	expect("open", e.edgeClient(), false, true)
	expect("a name without Authelia in front", e.autheliaClient(testUser), false, true)

	c := e.edgeClient()
	if r := e.login(c, secret); r.Status != 200 {
		t.Fatalf("login: %d %s", r.Status, r.Raw)
	}
	expect("signed in", c, true, true)
	// Never open on the break-glass listener, signed in or not.
	expect("the local listener", e.localClient(), false, false)
	local := e.localClient()
	local.cookie = c.cookie
	expect("the local listener, signed in", local, true, false)

	// A session that no longer opens anything is none.
	if _, err := e.openDB().Exec(`UPDATE users SET disabled = 1`); err != nil {
		t.Fatal(err)
	}
	expect("disabled", c, false, true)
	if _, err := e.openDB().Exec(`DELETE FROM sessions`); err != nil {
		t.Fatal(err)
	}
	expect("signed out", c, false, true)

	// With Authelia in front, only who signed in there gets an answer; their
	// session is made by the first request that needs one, not by this one.
	e.setAutheliaProtection(true)
	expect("behind Authelia", e.autheliaClient(testUser), true, true)
	var sessions int
	if err := e.openDB().QueryRow(`SELECT count(*) FROM sessions`).Scan(&sessions); err != nil || sessions != 0 {
		t.Errorf("sessions: %d %v, want 0", sessions, err)
	}
}

// Without Authelia in front, an Invite or a Reset link ends on /hub: "/" is
// the Visitors' Hub while it is open to them. So does the link of the page
// that says the sign-in is not ready yet.
func TestALinkEndsOnTheHubWithoutAutheliaInFront(t *testing.T) {
	t.Parallel()
	e := inviteEnv(t)
	owner := e.signedIn(testUser)
	_, dave := invite(t, owner, map[string]any{"username": "dave"})
	_, erin := invite(t, owner, map[string]any{"username": "erin"})
	_, reset := resetLink(t, owner, e.userID("carol"), "password")
	e.setAutheliaProtection(false)
	ends := func(what string, r resp, ready bool) {
		t.Helper()
		if r.Status != 200 || r.Body["ready"] != ready || r.Body["redirect_url"] != "https://"+uiHost+"/hub" {
			t.Errorf("%s: %d %s", what, r.Status, r.Raw)
		}
	}
	r, _ := e.accept(dave, invitedPassword)
	ends("an Invite", r, true)
	r, _ = e.useReset(reset, newPassword, false)
	ends("a Reset link", r, true)

	e.srv.Wait()
	e.srv.linkWait = 0
	r, _ = e.accept(erin, invitedPassword)
	ends("an Invite, the sign-in not ready", r, false)
}
