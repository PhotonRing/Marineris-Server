//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/auth"
)

// changeSettings saves the general settings with these changes. It needs a fresh
// step-up.
func changeSettings(t *testing.T, a *api, change map[string]any) {
	t.Helper()
	settings := a.must("GET", "/api/settings", nil)
	delete(settings, "setup_complete")
	maps.Copy(settings, change)
	a.must("PUT", "/api/settings", settings)
}

// hubIsOpenedToVisitors puts the web interface behind Authelia, then opens its
// Hub: people who are not signed in get the home page and the apps shown to
// everyone, and so does someone who gave only their password; everything else
// goes to the portal. Closing it closes it. Part of TestStack.
func hubIsOpenedToVisitors(t *testing.T, a *api, secret string) {
	t.Helper()
	const host = "home." + zone
	freshStepUp(t, a, secret)
	// The requests below are more than the sign-in's rate limit allows.
	limit := a.must("GET", "/api/settings", nil)["login_rate_limit"]
	changeSettings(t, a, map[string]any{"ui_host": host, "ui_protect_with_authelia": true, "login_rate_limit": map[string]any{"events": 1000, "window": "1m"}})
	defer changeSettings(t, a, map[string]any{"ui_host": "", "hub_open_to_visitors": false, "login_rate_limit": limit})
	shown := a.must("POST", "/api/routes", map[string]any{"name": "shown", "host": "shown." + zone, "kind": "container",
		"target": map[string]any{"container": "it-web", "port": 8000}, "auth": "none", "enabled": true,
		"hub": map[string]any{"visibility": "everyone", "title": "Shown app"}})
	defer a.must("DELETE", fmt.Sprintf("/api/routes/%.0f", shown["id"]), nil)
	unseen := a.must("POST", "/api/routes", map[string]any{"name": "unseen", "host": "unseen." + zone, "kind": "container",
		"target": map[string]any{"container": "it-web", "port": 8000}, "auth": "none", "enabled": true})
	defer a.must("DELETE", fmt.Sprintf("/api/routes/%.0f", unseen["id"]), nil)
	for _, rt := range []map[string]any{shown, unseen} {
		a.must("PUT", fmt.Sprintf("/api/routes/%.0f/icon", rt["id"]), map[string]any{"data": "PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciLz4="})
	}
	icon := func(rt map[string]any) string { return fmt.Sprintf("/api/visitors/icons/%.0f/image", rt["id"]) }

	do := func(c *http.Client, method, path string) (int, string, http.Header) {
		t.Helper()
		req, err := http.NewRequest(method, "https://"+host+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		// As a browser's fetch: Authelia answers 401 without it.
		req.Header.Set("Accept", "*/*")
		res, err := c.Do(req)
		if err != nil {
			return 0, err.Error(), nil
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b), res.Header
	}
	toPortal := func(c *http.Client, who, method, path string) {
		t.Helper()
		status, body, h := do(c, method, path)
		if (status != 302 && status != 303 && status != 401) || !strings.HasPrefix(h.Get("Location"), "https://auth."+zone) {
			t.Errorf("%s, %s %s: %d %.200q, want the portal", who, method, path, status, body)
		}
	}
	served := func(what string, check func() error) {
		t.Helper()
		waitFor(t, what, 3*time.Minute, check)
	}
	visitor := edgeClient()
	const hub = "/api/visitors/hub"

	served("the web interface behind Authelia", func() error {
		if status, body, h := do(visitor, "GET", "/"); status != 302 || !strings.HasPrefix(h.Get("Location"), "https://auth."+zone) {
			return fmt.Errorf("%d %q", status, body)
		}
		return nil
	})
	toPortal(visitor, "closed", "GET", hub)

	changeSettings(t, a, map[string]any{"hub_open_to_visitors": true})
	page := ""
	served("the home page for a Visitor", func() error {
		status, body, h := do(visitor, "GET", "/")
		if status != 200 || !strings.Contains(body, `<div id="app">`) {
			return fmt.Errorf("%d %q", status, body)
		}
		if got := h.Get("X-Robots-Tag"); got != "noindex" {
			t.Errorf("X-Robots-Tag of the home page: %q", got)
		}
		page = body
		return nil
	})
	files := regexp.MustCompile(`(?:src|href)="(/[^"]+)"`).FindAllStringSubmatch(page, -1)
	if len(files) < 4 {
		t.Errorf("files of the page: %v", files)
	}
	paths := []string{"/?from=portal", "/branding/theme.json", "/branding/background.webp", "/branding/wordmark.svg"}
	for _, f := range files {
		paths = append(paths, f[1])
	}
	for _, p := range paths {
		for _, method := range []string{"GET", "HEAD"} {
			if status, _, _ := do(visitor, method, p); status != 200 {
				t.Errorf("a Visitor, %s %s: %d", method, p, status)
			}
		}
	}
	_, answer, _ := do(visitor, "GET", hub)
	if !strings.Contains(answer, `"tiles":[{"id":`) || strings.Count(answer, `"url"`) != 1 || !strings.Contains(answer, `"url":"https://shown.`+zone+`/"`) {
		t.Errorf("the Visitors' Hub: %s", answer)
	}
	if !strings.Contains(answer, `"icon":"`+icon(shown)+`?v=`) {
		t.Errorf("no icon on the Visitors' Hub: %s", answer)
	}
	if status, _, h := do(visitor, "GET", icon(shown)); status != 200 || h.Get("Content-Type") != "image/svg+xml" {
		t.Errorf("the icon of a tile: %d %s", status, h.Get("Content-Type"))
	}
	if status, body, _ := do(visitor, "GET", icon(unseen)); status != 404 {
		t.Errorf("the icon of a route shown to Users only: %d %s", status, body)
	}

	// Every endpoint of the API, whatever the method, and pages of the UI.
	table, err := os.ReadFile("../../internal/api/testdata/routes.golden")
	if err != nil {
		t.Fatal(err)
	}
	allElseToPortal := func(c *http.Client, who string) {
		t.Helper()
		for _, line := range strings.Split(strings.TrimSpace(string(table)), "\n") {
			f := strings.Fields(line)
			// Ticket pages are on the portal's host.
			if f[2] == "visitors" || f[2] == "ticket" {
				continue
			}
			toPortal(c, who, f[0], regexp.MustCompile(`\{[a-z]+\}`).ReplaceAllString(f[1], "1"))
		}
		for _, p := range []string{"/hub", "/dashboard", "/settings", "/account", "/stacks/x", "/assets/", "/branding/logo-full.svg", "/api/visitors", hub + "/x",
			hub + "/../../auth/session", hub + "/%2e%2e/%2e%2e/auth/session", "/assets/..%2fapi%2fauth%2fsession", "//api//auth/session", hub + "%0a"} {
			toPortal(c, who, "GET", p)
		}
		for _, method := range []string{"POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
			toPortal(c, who, method, "/")
			toPortal(c, who, method, hub)
		}
	}
	allElseToPortal(visitor, "a Visitor")

	// Only the password: Authelia gives Marineris the name, which counts for
	// nothing.
	halfway := edgeClient()
	halfway.Jar, _ = cookiejar.New(nil)
	b, _ := json.Marshal(map[string]any{"username": "admin", "password": password, "keepMeLoggedIn": false, "targetURL": "https://" + host + "/"})
	req, _ := http.NewRequest("POST", "https://auth."+zone+"/api/firstfactor", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	res, err := halfway.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("first factor: %d", res.StatusCode)
	}
	nobody := func(path string, want int) string {
		t.Helper()
		status, body, h := do(halfway, "GET", path)
		if status != want || strings.Contains(strings.Join(h.Values("Set-Cookie"), " "), auth.SessionCookie) {
			t.Errorf("after the password alone, GET %s: %d %.200q, cookies %q", path, status, body, h.Values("Set-Cookie"))
		}
		return body
	}
	nobody("/", 200)
	if got := nobody(hub, 200); got != answer {
		t.Errorf("after the password alone: %s, want what a Visitor gets: %s", got, answer)
	}
	// Other spellings of a path on the list: Authelia lets them through.
	for _, p := range []string{"/api/stacks/%2e%2e%2fvisitors%2fhub", "/api/hub/icons/%2e%2e%2f%2e%2e%2fvisitors%2fhub", "/api%2fvisitors%2fhub", "//api/visitors/hub", "/%3f/api/auth/session"} {
		if body := nobody(p, 400); !strings.Contains(body, "invalid path") {
			t.Errorf("%s: %s", p, body)
		}
	}
	nobody(icon(shown), 200)
	nobody(icon(unseen), 404)
	allElseToPortal(halfway, "after the password alone")

	changeSettings(t, a, map[string]any{"hub_open_to_visitors": false})
	served("the closed Hub", func() error {
		for _, p := range []string{"/", hub} {
			if status, body, h := do(visitor, "GET", p); status != 302 || !strings.HasPrefix(h.Get("Location"), "https://auth."+zone) {
				return fmt.Errorf("%s: %d %q", p, status, body)
			}
		}
		return nil
	})
	toPortal(halfway, "closed, after the password alone", "GET", hub)
}
