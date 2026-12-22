package caddy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

// Every server that refuses visitors for CrowdSec answers them with the same
// page, those an Override adds included; without CrowdSec, none has it.
func TestEveryServerWithCrowdSecHasTheBannedPage(t *testing.T) {
	in := baseInput()
	m := overridden(t, in, fullOverride)
	if at(m, "apps", "crowdsec", "enable_caddy_error") != true {
		t.Error("CrowdSec does not hand its refusals to the page")
	}
	servers := at(m, "apps", "http", "servers").(map[string]any)
	page := at(servers, "edge", "errors")
	if page == nil {
		t.Fatal("no page on the server of every site")
	}
	for name, s := range servers {
		if strings.Contains(mustJSON(s), `"handler":"crowdsec"`) != (at(s, "errors") != nil) {
			t.Errorf("%s: the page and the CrowdSec handler do not go together", name)
		}
		if e := at(s, "errors"); e != nil && !reflect.DeepEqual(e, page) {
			t.Errorf("%s has another page: %s", name, mustJSON(e))
		}
	}

	in.Settings.CrowdSecEnabled = false
	off := mustJSON(overridden(t, in, strings.Replace(fullOverride, `{"handler": "crowdsec"},`, "", 1)))
	for _, s := range []string{`"errors"`, "crowdsec", "temporarily blocked"} {
		if strings.Contains(off, s) {
			t.Errorf("CrowdSec is off, but the configuration has %s", s)
		}
	}
}

// The page loads nothing and inserts one value.
func TestTheBannedPageInsertsOnlyTheAddress(t *testing.T) {
	if n := strings.Count(bannedPage, "{http."); n != 1 || strings.Count(bannedPage, bannedAddress) != 1 {
		t.Errorf("%d values inserted", n)
	}
	for _, s := range []string{"src=", "href=", "url(", "@import", "<script", "//"} {
		if strings.Contains(bannedPage, s) {
			t.Errorf("the page has %s", s)
		}
	}
}

// caddyServer is a real Caddy running a generated configuration.
type caddyServer struct {
	t     *testing.T
	ports map[string]string // by the port of the configuration
	log   *lockedBuffer
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return port
}

// startCaddy runs a configuration without its certificates, on free ports.
// dials gives upstreams another address.
func startCaddy(t *testing.T, bin string, config []byte, dials map[string]string) *caddyServer {
	t.Helper()
	for from, to := range dials {
		config = bytes.ReplaceAll(config, []byte(`"dial": "`+from+`"`), []byte(`"dial": "`+to+`"`))
	}
	var cfg map[string]any
	if err := json.Unmarshal(config, &cfg); err != nil {
		t.Fatal(err)
	}
	apps := cfg["apps"].(map[string]any)
	delete(apps, "tls")
	delete(apps, "pki")
	c := &caddyServer{t: t, ports: map[string]string{}, log: &lockedBuffer{}}
	for _, s := range at(apps, "http", "servers").(map[string]any) {
		srv := s.(map[string]any)
		port := strings.TrimPrefix(srv["listen"].([]any)[0].(string), ":")
		c.ports[port] = freePort(t)
		srv["listen"] = []string{":" + c.ports[port]}
		srv["automatic_https"] = map[string]any{"disable": true}
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "caddy.json")
	if err := os.WriteFile(file, []byte(mustJSON(cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "run", "--config", file)
	cmd.Env = append(os.Environ(), "HOME="+dir, "XDG_CONFIG_HOME="+dir, "XDG_DATA_HOME="+dir)
	cmd.Stdout, cmd.Stderr = c.log, c.log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("Caddy's log:\n%s", c.log)
		}
	})
	return c
}

// get asks for a site as the visitor of a local address.
func (c *caddyServer) get(visitor, port, host, path string) (*http.Response, string, error) {
	from := net.ParseIP(visitor)
	to := "127.0.0.1"
	if from.To4() == nil {
		to = visitor
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		DialContext: (&net.Dialer{LocalAddr: &net.TCPAddr{IP: from}}).DialContext}}
	req, _ := http.NewRequestWithContext(context.Background(), "GET", "http://"+net.JoinHostPort(to, c.ports[port])+path, nil)
	req.Host = host
	req.Header.Set("X-Forwarded-For", "<b>198.51.100.1</b>")
	res, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	return res, string(b), err
}

func (c *caddyServer) must(visitor, port, host, path string) (*http.Response, string) {
	c.t.Helper()
	res, body, err := c.get(visitor, port, host, path)
	if err != nil {
		c.t.Fatal(err)
	}
	return res, body
}

// TestCaddyServesTheBannedPage runs the generated configuration in the real
// Caddy (CADDY_BIN, as TestCaddyValidate) with a stand-in for CrowdSec: a
// banned visitor gets the page everywhere, and every other answer is the one
// Caddy gives without the page.
func TestCaddyServesTheBannedPage(t *testing.T) {
	bin := os.Getenv("CADDY_BIN")
	if bin == "" {
		t.Skip("CADDY_BIN not set")
	}
	const visitor, banned, throttled = "127.0.0.1", "127.0.0.2", "127.0.0.3"
	decision := func(id int, kind, address string) string {
		return fmt.Sprintf(`{"id": %d, "origin": "cscli", "type": %q, "scope": "Ip", "value": %q, "duration": "3h", "scenario": "secret-reason"}`, id, kind, address)
	}
	lapi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasPrefix(r.URL.Path, "/v1/decisions/stream") {
			_, _ = io.WriteString(w, `{}`)
			return
		}
		_, _ = io.WriteString(w, `{"deleted": [], "new": [`+strings.Join([]string{
			decision(1, "ban", banned), decision(2, "throttle", throttled), decision(3, "ban", "::1")}, ",")+`]}`)
	}))
	defer lapi.Close()
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/forbidden" {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, "the app's own 403")
			return
		}
		_, _ = io.WriteString(w, "hello")
	}))
	defer app.Close()

	in := baseInput()
	in.Env.AdminListen = "localhost:" + freePort(t)
	in.Env.AccessLog = filepath.Join(t.TempDir(), "access.log")
	in.Env.CrowdSecURL = lapi.URL
	in.Routes[1].RateLimit = nil
	in.Routes = append(in.Routes,
		&store.Route{ID: 6, Name: "limited", Host: "limited.example.com", Kind: store.RouteContainer, Target: store.RouteTarget{Container: "api", Port: 3000}, Auth: store.AuthNone, Enabled: true, RateLimit: &store.RateLimit{Events: 1, Window: "1h"}},
		&store.Route{ID: 7, Name: "down", Host: "down.example.com", Kind: store.RouteContainer, Target: store.RouteTarget{Container: "down", Port: 80}, Auth: store.AuthNone, Enabled: true})
	// Sites on both kinds of server, one with errors of its own.
	config, err := BuildOverridden(in, `[
	 {"action": "add_handlers", "anchor": "site:media.example.com/api", "payload": [
	  {"handler": "headers", "response": {"set": {"X-Added": ["1"]}}},
	  {"handler": "subroute", "routes": [{"match": [{"path": ["/api/refused"]}], "handle": [{"handler": "error", "status_code": 403, "error": "no"}]}]}]},
	 {"action": "add_route", "anchor": "server:edge", "payload": {"match": [{"host": ["added.other.org"]}], "handle": [
	  {"handler": "error", "status_code": 403, "error": "no"}]}},
	 {"action": "add_server", "anchor": "app:http", "payload": {"listen": [":8443"], "routes": [{"match": [{"host": ["alt.other.org"]}], "handle": [
	  {"handler": "static_response", "body": "alt"}]}]}}]`)
	if err != nil {
		t.Fatal(err)
	}
	upstream := strings.TrimPrefix(app.URL, "http://")
	c := startCaddy(t, bin, config, map[string]string{"api:3000": upstream, "marineris:8080": upstream, "authelia:9091": upstream, "down:80": "127.0.0.1:" + freePort(t)})

	// Caddy is up, then has the Bans.
	deadline := time.Now().Add(30 * time.Second)
	for {
		res, _, err := c.get(banned, "443", "media.example.com", "/api")
		if err == nil && res.StatusCode == http.StatusForbidden {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the Ban is not enforced: %v %v", res, err)
		}
		time.Sleep(100 * time.Millisecond)
	}

	for _, s := range []struct{ port, host, path string }{
		{"443", "media.example.com", "/api"},
		{"443", "media.example.com", "/"}, // behind the sign-in
		{"443", "www.plain.net", "/"},
		{"443", "marineris.example.com", "/"},
		{"443", "marineris.example.com", "/api/auth/login"},
		{"443", "auth.example.com", "/"},
		{"443", "auth.example.com", PortalPasskeyPath},
		{"443", "auth.example.com", PortalLinkPath},
		{"443", "added.other.org", "/"},
		{"8443", "alt.other.org", "/"},
	} {
		res, body := c.must(banned, s.port, s.host, s.path)
		if want := strings.Replace(bannedPage, bannedAddress, banned, 1); res.StatusCode != http.StatusForbidden || body != want {
			t.Errorf("%s:%s%s: %d %q", s.host, s.port, s.path, res.StatusCode, body)
		}
		if h := res.Header; h.Get("Cache-Control") != "no-store" || h.Get("Content-Type") != "text/html; charset=utf-8" || !strings.HasPrefix(h.Get("Content-Security-Policy"), "default-src 'none'") {
			t.Errorf("%s: headers %v", s.host, h)
		}
	}
	if l, err := net.Listen("tcp", "[::1]:0"); err == nil { // no IPv6 on some machines
		l.Close()
		if res, body := c.must("::1", "443", "media.example.com", "/api"); res.StatusCode != http.StatusForbidden || !strings.Contains(body, ">::1<") {
			t.Errorf("IPv6: %d %q", res.StatusCode, body)
		}
	}

	// Everything else is answered as before.
	other := func(from, port, host, path string, status int, body string) http.Header {
		t.Helper()
		res, got := c.must(from, port, host, path)
		if res.StatusCode != status || got != body {
			t.Errorf("%s%s for %s: %d %q, want %d %q", host, path, from, res.StatusCode, got, status, body)
		}
		return res.Header
	}
	other(visitor, "443", "media.example.com", "/api", 200, "hello")
	other(visitor, "443", "media.example.com", "/api/refused", 403, "") // an Override's own error
	other(visitor, "443", "added.other.org", "/", 403, "")
	other(visitor, "8443", "alt.other.org", "/", 200, "alt")
	other(visitor, "443", "limited.example.com", "/forbidden", 403, "the app's own 403")
	if h := other(visitor, "443", "limited.example.com", "/", 429, ""); h.Get("Retry-After") == "" {
		t.Error("the rate limit's answer lost Retry-After")
	}
	if h := other(throttled, "443", "media.example.com", "/api", 429, ""); h.Get("Retry-After") == "" {
		t.Error("CrowdSec's throttling lost Retry-After")
	}
	other(visitor, "443", "unknown.example.com", "/", 404, "")
	other(visitor, "443", "down.example.com", "/", 502, "")
	// The reason of a 502 stays in Caddy's log.
	if log := c.log.String(); !strings.Contains(log, `"level":"error"`) || !strings.Contains(log, "connection refused") {
		t.Error("the log does not say why the app cannot be reached")
	}
}

// The demo shows a recorded configuration: its page is the one Build writes.
func TestTheDemoShowsTheBannedPage(t *testing.T) {
	b, err := os.ReadFile("../../web/src/demo/configs.json")
	if err != nil {
		t.Fatal(err)
	}
	var files struct{ Caddy string }
	if err := json.Unmarshal(b, &files); err != nil {
		t.Fatal(err)
	}
	var demo map[string]any
	if err := json.Unmarshal([]byte(files.Caddy), &demo); err != nil {
		t.Fatal(err)
	}
	m := build(t, baseInput())
	for _, path := range [][]string{{"apps", "http", "servers", "edge", "errors"}, {"apps", "crowdsec", "enable_caddy_error"}} {
		if want := at(m, path...); !reflect.DeepEqual(at(demo, path...), want) {
			t.Errorf("web/src/demo/configs.json: %v must be %s", path, mustJSON(want))
		}
	}
}
