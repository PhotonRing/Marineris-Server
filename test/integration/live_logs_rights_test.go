//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/auth"
)

// logsOfCaddyAndAutheliaAreRefused asks for the logs of Caddy and Authelia through the
// real ones: the Owner reads them, and an Administrator who may not see the Overrides
// is refused, live and by download, whatever they call the container. Part of
// TestStack.
func logsOfCaddyAndAutheliaAreRefused(t *testing.T, a *api, secret string) {
	const host, username = "home." + zone, "it-logs-bob"
	freshStepUp(t, a, secret)
	changeSettings(t, a, map[string]any{"ui_host": host, "ui_protect_with_authelia": true})
	defer changeSettings(t, a, map[string]any{"ui_host": ""})

	// A User who accepts an Invite, as its page does, then becomes an Administrator.
	link := a.must("POST", "/api/invites", map[string]any{"username": username, "groups": []string{}})["url"].(string)
	page, token, _ := strings.Cut(link, "#")
	join := func(path string, body any) (int, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", page+"api/"+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://auth."+zone)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("X-Marineris-Link", token)
		c := edgeClient()
		c.Timeout = 2 * time.Minute // Authelia is given the new User
		res, err := c.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		defer res.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(res.Body).Decode(&m)
		return res.StatusCode, m
	}
	status, given := join("totp", nil)
	bobs, _ := given["totp_secret"].(string)
	if status != http.StatusOK || bobs == "" {
		t.Fatalf("the Invite: HTTP %d %v", status, given)
	}
	code, _ := auth.TOTPCode(bobs, auth.TOTPStep(time.Now()))
	if status, m := join("finish", map[string]string{"password": password, "totp_code": code}); status != http.StatusOK {
		t.Fatalf("accepting the Invite: HTTP %d %v", status, m)
	}
	_, _, raw := a.do("GET", "/api/users", nil)
	var users []struct {
		ID       int
		Username string
	}
	if err := json.Unmarshal(raw, &users); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	for _, u := range users {
		if u.Username == username {
			defer a.must("DELETE", fmt.Sprintf("/api/users/%d", u.ID), nil)
			a.must("PUT", fmt.Sprintf("/api/groups/admins/members/%d", u.ID), nil)
		}
	}

	// begins gives the status of an answer and its first bytes: a live log has no end.
	begins := func(c *http.Client, path string) (int, string) {
		t.Helper()
		res, err := c.Get("https://" + host + path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		defer res.Body.Close()
		some := make([]byte, 300)
		n, _ := io.ReadAtLeast(res.Body, some, 20)
		return res.StatusCode, string(some[:n])
	}
	signedIn := func(name, secret string) *http.Client {
		c := edgeClient()
		c.Jar, _ = cookiejar.New(nil)
		signInAtPortalAs(t, c, name, secret, "https://"+host+"/containers", func() error {
			if status, out := begins(c, "/api/containers"); status != http.StatusOK {
				return fmt.Errorf("%s: HTTP %d %s", name, status, out)
			}
			return nil
		})
		return c
	}
	owner, bob := signedIn("admin", secret), signedIn(username, bobs)

	refusals := 0
	for _, name := range []string{"marineris-caddy", "marineris-authelia"} {
		id := strings.TrimSpace(docker(t, "inspect", "--format", "{{.Id}}", name))
		for _, ref := range []string{name, id, id[:12]} {
			for _, way := range []string{"live", "download"} {
				path := "/api/containers/" + ref + "/logs/" + way
				if status, out := begins(owner, path); status != http.StatusOK || out == "" {
					t.Errorf("the Owner, %s: HTTP %d %q", path, status, out)
				}
				if status, out := begins(bob, path); status != http.StatusForbidden || !strings.Contains(out, "may quote an Override") {
					t.Errorf("another Administrator, %s: HTTP %d %q", path, status, out)
				}
				refusals++
			}
		}
	}
	// What they may read, they do.
	for _, way := range []string{"live", "download"} {
		if status, out := begins(bob, "/api/containers/marineris/logs/"+way); status != http.StatusOK || out == "" {
			t.Errorf("another Administrator, the log of Marineris, %s: HTTP %d %q", way, status, out)
		}
	}

	_, _, raw = a.do("GET", "/api/audit", nil)
	var entries []struct{ Action, Target, Actor string }
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	audited := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Target, "GET /api/containers/{id}/logs/") {
			audited++
			if e.Actor != username || e.Action != "not_allowed" {
				t.Errorf("audited: %+v", e)
			}
		}
	}
	if audited != refusals {
		t.Errorf("%d lines in the audit log for %d refusals", audited, refusals)
	}
}
