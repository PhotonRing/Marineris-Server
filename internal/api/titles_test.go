package api

import (
	"database/sql"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHubTitleAndBrandNameNeverFormALink(t *testing.T) {
	t.Parallel()
	e, owner := appliedEnv(t)
	if r := owner.do("POST", "/api/domains", map[string]any{"name": "example.com"}); r.Status != 200 {
		t.Fatalf("domain: %d %s", r.Status, r.Raw)
	}
	st := owner.do("GET", "/api/settings", nil).Body
	delete(st, "setup_complete")
	saveTitle := func(title string) resp {
		st["hub_title"] = title
		return owner.do("PUT", "/api/settings", st)
	}
	saveName := func(name string) resp {
		return owner.do("PUT", "/api/branding", map[string]string{"name": name})
	}
	for field, save := range map[string]func(string) resp{"hub_title": saveTitle, "name": saveName} {
		for title, why := range map[string]string{
			"https://example.com": `must not contain ":", "/"`,
			"see example.com":     "must not have a dot between two letters, digits or emoji",
			"Home\u200b":          "must not contain U+200B",
		} {
			if r := save(title); r.Status != http.StatusBadRequest || !strings.HasPrefix(errorMessage(r), field+": "+why) {
				t.Errorf("%s %q: %d %s", field, title, r.Status, r.Raw)
			}
		}
	}

	// The variation selector of a phone's emoji goes without an error.
	if r := saveTitle("❤\ufe0f Home"); r.Status != 200 || r.Body["hub_title"] != "❤ Home" {
		t.Errorf("hub title: %d %s", r.Status, r.Raw)
	}
	if r := saveName("❤\ufe0f Mars"); r.Status != 200 || r.Body["name"] != "❤ Mars" {
		t.Errorf("brand name: %d %s", r.Status, r.Raw)
	}
	// It does not count towards the length.
	if r := saveName(strings.Repeat("❤\ufe0f", 40)); r.Status != 200 {
		t.Errorf("40 emoji: %d %s", r.Status, r.Raw)
	}
	e.srv.Wait()
}

func TestRouteTitlesHoldNoHiddenCharacters(t *testing.T) {
	t.Parallel()
	e, owner := appliedEnv(t)
	if r := owner.do("POST", "/api/domains", map[string]any{"name": "example.com"}); r.Status != 200 {
		t.Fatalf("domain: %d %s", r.Status, r.Raw)
	}
	save := func(title, subtitle string) resp {
		return owner.do("POST", "/api/routes", map[string]any{"name": "docs", "host": "docs.example.com", "kind": "spa",
			"target": map[string]any{"folder": "docs"}, "auth": "none", "enabled": true,
			"hub": map[string]any{"visibility": "users", "title": title, "subtitle": subtitle}})
	}
	for _, tc := range [][3]string{
		{"Do\u200bcs", "", "title must not contain control or invisible characters (U+200B)"},
		{"Docs", "a\u202eb", "subtitle must not contain control or invisible characters (U+202E)"},
	} {
		if r := save(tc[0], tc[1]); r.Status != http.StatusBadRequest || !strings.Contains(errorMessage(r), tc[2]) {
			t.Errorf("%q, %q: %d %s", tc[0], tc[1], r.Status, r.Raw)
		}
	}
	r := save("❤\ufe0f Docs", "at example.com: <all> of it ☀\ufe0f")
	if r.Status != 200 {
		t.Fatalf("route: %d %s", r.Status, r.Raw)
	}
	hub := r.Body["hub"].(map[string]any)
	if hub["title"] != "❤ Docs" || hub["subtitle"] != "at example.com: <all> of it ☀" {
		t.Errorf("stored %v", hub)
	}
	e.srv.Wait()
}

func errorMessage(r resp) string {
	s, _ := r.Body["error"].(string)
	return s
}

// Titles stored by an earlier version are cleaned once, at the upgrade.
func TestUpgradeCleansStoredTitles(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ title, brand, wantTitle, wantBrand string }{
		"cleaned":   {"Home: https://example.com", "mars.example ❤\ufe0f", "Home https example com", "mars example ❤"},
		"kept":      {"Théo's  home", "Olympus", "Théo's  home", "Olympus"},
		"defaulted": {"<//>", "@", "Marineris", "Marineris"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnvWith(t, func(path string) {
				seed01x(t, path)
				db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				now := time.Now().UTC()
				if _, err := db.Exec(`INSERT INTO settings(key, value) VALUES ('global', json_object('setup_complete', json('true'), 'acme_email', 'ops@example.com',
					'ui_host', ?, 'ui_protect_with_authelia', json('true'), 'auth_subdomain', 'auth', 'accent_color', '#112233', 'hub_title', ?, 'brand_name', ?))`, uiHost, tc.title, tc.brand); err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec(`INSERT INTO domains(name, wildcard, created_at, updated_at) VALUES ('example.com', 0, ?, ?)`, now, now); err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec(`INSERT INTO routes(name, host, kind, target, auth, created_at, updated_at, hub_title, hub_subtitle) VALUES ('docs', 'docs.example.com', 'spa', '{"folder":"docs"}', 'none', ?, ?, ?, ?)`,
					now, now, "Do\u200bcs ❤\ufe0f", "at docs.example.com\u2028daily"); err != nil {
					t.Fatal(err)
				}
			})
			bob := e.signedIn("bob")
			st := bob.do("GET", "/api/settings", nil).Body
			if st["hub_title"] != tc.wantTitle || st["accent_color"] != "#112233" {
				t.Errorf("settings after the upgrade: %v", st)
			}
			if b := bob.do("GET", "/api/meta", nil).Body["brand"].(map[string]any); b["name"] != tc.wantBrand {
				t.Errorf("brand after the upgrade: %v", b)
			}
			rt := bob.do("GET", "/api/routes", nil).array()[0]
			hub := rt["hub"].(map[string]any)
			if hub["title"] != "Docs ❤" || hub["subtitle"] != "at docs.example.com daily" {
				t.Errorf("route after the upgrade: %v", hub)
			}
			// Another field of the old route can be changed.
			if r := bob.do("PUT", "/api/routes/1", map[string]any{"name": "manual", "host": "docs.example.com", "kind": "spa",
				"target": map[string]any{"folder": "docs"}, "auth": "none", "enabled": true, "hub": map[string]any{"visibility": "users", "title": hub["title"], "subtitle": hub["subtitle"]}}); r.Status != 200 {
				t.Errorf("edit of an old route: %d %s", r.Status, r.Raw)
			}
			e.srv.Wait()
		})
	}
}
