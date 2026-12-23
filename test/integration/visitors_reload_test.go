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
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// aLargeHubIsReloaded opens the Hub to people who are not signed in with fifty
// tiles, each with its icon, and reloads the page twenty times without a
// browser's cache: every request is answered, by the rate limits a new server
// has, and CrowdSec notices nothing. Part of TestStack, with CrowdSec on and
// the route "web" served.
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
	get := func(host, path string) (int, string, error) {
		req, err := http.NewRequest("GET", "https://"+host+path, nil)
		if err != nil {
			return 0, "", err
		}
		req.Header.Set("Accept", "*/*")
		req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0")
		res, err := browser.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		return res.StatusCode, string(b), err
	}
	waitFor(t, "the home page for a Visitor", 3*time.Minute, func() error {
		status, body, err := get(host, "/")
		if err == nil && (status != 200 || !strings.Contains(body, `<div id="app">`)) {
			err = fmt.Errorf("%d %q", status, body)
		}
		return err
	})

	want := func(path string, status int) string {
		t.Helper()
		got, body, err := get(host, path)
		if err != nil || got != status {
			t.Errorf("GET %s: %d %.100q %v, want %d", path, got, body, err, status)
		}
		return body
	}
	files := regexp.MustCompile(`(?:src|href)="(/[^"]+)"`)
	for n := range reloads {
		var paths []string
		for _, f := range files.FindAllStringSubmatch(want("/", 200), -1) {
			paths = append(paths, f[1])
		}
		paths = append(paths, "/branding/theme.json")
		want("/api/meta", 302) // the page asks whether someone is signed in
		var hub struct {
			Brand map[string]string
			Tiles []struct{ Icon string }
		}
		if err := json.Unmarshal([]byte(want("/api/visitors/hub", 200)), &hub); err != nil {
			t.Fatal(err)
		}
		for _, image := range []string{"favicon", "logo", "background"} {
			paths = append(paths, hub.Brand[image])
		}
		icons := 0
		for _, tile := range hub.Tiles {
			if tile.Icon != "" {
				icons++
			}
			paths = append(paths, tile.Icon)
		}
		if icons != tiles {
			t.Fatalf("reload %d: %d icons, want %d", n, icons, tiles)
		}
		var wg sync.WaitGroup
		for _, p := range paths {
			wg.Go(func() { want(p, 200) })
		}
		wg.Wait()
		if t.Failed() {
			crowdsecDiagnostics(t)
			t.Fatalf("stopped at reload %d", n)
		}
	}

	// The same address then goes through many pages of an app: CrowdSec has
	// read the requests above once it has noticed these.
	for i := range 60 {
		_, _, _ = get("web."+zone, fmt.Sprintf("/page-%d", i))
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
