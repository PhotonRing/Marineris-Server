//go:build integration

package integration

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// aLargeHubIsReloaded opens the Hub to people who are not signed in with fifty
// tiles, each with its icon, and reloads the page twenty times without a
// browser's cache, not signed in then signed in: every request is answered, by
// the rate limits a new server has, and CrowdSec notices nothing. Part of
// TestStack, with CrowdSec on and the route "web" served.
func aLargeHubIsReloaded(t *testing.T, a *api, secret string) {
	t.Helper()
	const (
		host    = "home." + zone
		tiles   = 50
		reloads = 20
		// CrowdSec ignores the addresses of private networks. This computer is
		// the gateway of a network of documentation addresses, and reaches
		// Caddy from there.
		network, visitor, caddyIP = "it-reloads", "192.0.2.1", "192.0.2.2"
	)
	freshStepUp(t, a, secret)
	set := func(change map[string]any) {
		t.Helper()
		settings := a.must("GET", "/api/settings", nil)
		delete(settings, "setup_complete")
		for k, v := range change {
			settings[k] = v
		}
		a.must("PUT", "/api/settings", settings)
	}
	const icon = "PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciLz4="
	for i := range tiles {
		rt := a.must("POST", "/api/routes", map[string]any{"name": fmt.Sprintf("tile-%d", i), "host": "tiles." + zone, "path_prefix": fmt.Sprintf("/app-%d", i),
			"kind": "container", "target": map[string]any{"container": "it-web", "port": 8000}, "auth": "none", "enabled": true,
			"hub": map[string]any{"visibility": "everyone"}})
		path := fmt.Sprintf("/api/routes/%.0f", rt["id"])
		defer a.must("DELETE", path, nil)
		a.must("PUT", path+"/icon", map[string]any{"data": icon})
	}
	for _, image := range []string{"favicon", "logo", "background"} {
		a.must("PUT", "/api/branding/"+image, map[string]any{"data": icon})
		defer a.must("DELETE", "/api/branding/"+image, nil)
	}
	set(map[string]any{"ui_host": host, "ui_protect_with_authelia": true, "hub_open_to_visitors": true})
	defer set(map[string]any{"ui_host": "", "hub_open_to_visitors": false})

	remove := func() {
		_ = exec.Command("docker", "network", "disconnect", "-f", network, "marineris-caddy").Run()
		_ = exec.Command("docker", "network", "rm", network).Run()
	}
	remove()
	defer remove()
	docker(t, "network", "create", "--internal", "--subnet", "192.0.2.0/24", "--gateway", visitor, network)
	docker(t, "network", "connect", "--ip", caddyIP, network, "marineris-caddy")

	browser := &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			ForceAttemptHTTP2: true,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, caddyIP+":443")
			},
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // test against Pebble
		},
	}
	signedIn := &http.Client{Timeout: browser.Timeout, CheckRedirect: browser.CheckRedirect, Transport: browser.Transport}
	signedIn.Jar, _ = cookiejar.New(nil)
	get := func(c *http.Client, host, path string) (int, string, error) {
		req, err := http.NewRequest("GET", "https://"+host+path, nil)
		if err != nil {
			return 0, "", err
		}
		req.Header.Set("Accept", "*/*")
		req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0")
		res, err := c.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		return res.StatusCode, string(b), err
	}
	waitFor(t, "the home page for a Visitor", 3*time.Minute, func() error {
		status, body, err := get(browser, host, "/")
		if err == nil && (status != 200 || !strings.Contains(body, `<div id="app">`)) {
			err = fmt.Errorf("%d %q", status, body)
		}
		return err
	})

	files := regexp.MustCompile(`(?:src|href)="(/[^"]+)"`)
	type image struct{ Icon string }
	// reload loads the page as c, twenty times. ask asks for what the page needs
	// first, and gives the addresses of the brand's images and the tiles.
	reload := func(who string, c *http.Client, ask func(want func(path string, status int) string) (map[string]string, []image)) {
		t.Helper()
		want := func(path string, status int) string {
			t.Helper()
			got, body, err := get(c, host, path)
			if err != nil || got != status {
				t.Errorf("%s, GET %s: %d %.100q %v, want %d", who, path, got, body, err, status)
			}
			return body
		}
		for n := range reloads {
			paths := []string{"/branding/theme.json"}
			for _, f := range files.FindAllStringSubmatch(want("/", 200), -1) {
				paths = append(paths, f[1])
			}
			brand, shown := ask(want)
			for _, name := range []string{"favicon", "logo", "background"} {
				paths = append(paths, brand[name])
			}
			icons := 0
			for _, tile := range shown {
				if tile.Icon != "" {
					icons++
					paths = append(paths, tile.Icon)
				}
			}
			if icons < tiles {
				t.Errorf("%s, reload %d: %d icons, want %d", who, n, icons, tiles)
			}
			var wg sync.WaitGroup
			for _, p := range paths {
				wg.Go(func() { want(p, 200) })
			}
			wg.Wait()
			if t.Failed() {
				crowdsecDiagnostics(t)
				t.Fatalf("%s: stopped at reload %d", who, n)
			}
		}
	}
	read := func(body string, v any) {
		t.Helper()
		if err := json.Unmarshal([]byte(body), v); err != nil {
			t.Fatalf("%v: %.200q", err, body)
		}
	}
	reload("a Visitor", browser, func(want func(string, int) string) (map[string]string, []image) {
		want("/api/meta", 302) // the page asks whether someone is signed in
		var hub struct {
			Brand map[string]string
			Tiles []image
		}
		read(want("/api/visitors/hub", 200), &hub)
		return hub.Brand, hub.Tiles
	})

	signInAtPortal(t, signedIn, secret, "https://"+host+"/hub", func() error {
		status, body, err := get(signedIn, host, "/hub")
		if err == nil && status != 200 {
			err = fmt.Errorf("%d %q", status, body)
		}
		return err
	})
	reload("a signed-in User", signedIn, func(want func(string, int) string) (map[string]string, []image) {
		var meta struct{ Brand map[string]string }
		read(want("/api/meta", 200), &meta)
		// Once a reload: twenty a minute is the rate limit of the sign-ins.
		want("/api/auth/session", 200)
		want("/api/settings", 200) // an Administrator's home page
		var hub struct{ Tiles []image }
		read(want("/api/hub", 200), &hub)
		want("/api/system/stats", 200)
		return meta.Brand, hub.Tiles
	})

	// The same address then goes through many pages of an app: CrowdSec has
	// read the requests above once it has noticed these.
	for i := range 60 {
		_, _, _ = get(browser, "web."+zone, fmt.Sprintf("/page-%d", i))
	}
	defer a.must("POST", "/api/crowdsec/bans/lift", map[string]string{"address": visitor})
	waitFor(t, "the Detection of the scan that follows", time.Minute, func() error {
		_, _, raw := a.do("GET", "/api/crowdsec/detections?address="+visitor, nil)
		if strings.Contains(string(raw), host) {
			t.Fatalf("CrowdSec took the reloads for an attack: %s", raw)
		}
		if !strings.Contains(string(raw), `"host":"web.`+zone+`"`) {
			return fmt.Errorf("%s", raw)
		}
		return nil
	})
}
