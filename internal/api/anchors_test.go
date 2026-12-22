package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"

	"github.com/photonring/marineris-server/internal/store"
)

// loadedAnchors returns every object carrying an @id in the configuration
// the fake Caddy runs, by anchor. A duplicate anchor fails the test, as
// Caddy refuses it.
func (e *env) loadedAnchors() map[string]map[string]any {
	e.t.Helper()
	e.settledLoads()
	e.caddy.mu.Lock()
	running := e.caddy.running
	e.caddy.mu.Unlock()
	var cfg any
	if err := json.Unmarshal(running, &cfg); err != nil {
		e.t.Fatalf("configuration loaded into Caddy: %v", err)
	}
	found := map[string]map[string]any{}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if id, has := v["@id"]; has {
				s, isString := id.(string)
				if !isString || s == "" {
					e.t.Fatalf("anchor %v is not a name", id)
				}
				if found[s] != nil {
					e.t.Fatalf("anchor %q is used twice", s)
				}
				found[s] = v
			}
			for _, x := range v {
				walk(x)
			}
		case []any:
			for _, x := range v {
				walk(x)
			}
		}
	}
	walk(cfg)
	return found
}

func anchorNames(m map[string]map[string]any) []string {
	out := []string{}
	for id := range m {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

var staticRoot = regexp.MustCompile(`"root":"[^"]*/([^/"]+)"`)

// servedFolder is the static folder a site serves ("" when there is none).
func servedFolder(site map[string]any) string {
	b, _ := json.Marshal(site)
	if m := staticRoot.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

func TestEverySiteServerAndAppLoadedIntoCaddyHasAnAnchor(t *testing.T) {
	t.Parallel()
	e, owner := restrictedEnv(t)
	mustRoute(t, owner, "POST", "/api/routes", routeBody("jellyfin", store.AuthAuthelia))
	api := routeBody("photos", store.AuthNone)
	api["host"], api["path_prefix"] = "jellyfin.example.com", "/photos"
	mustRoute(t, owner, "POST", "/api/routes", api)
	off := routeBody("blog", store.AuthNone)
	off["enabled"] = false
	mustRoute(t, owner, "POST", "/api/routes", off)

	want := []string{"app:http", "app:tls", "authelia-portal", "marineris-ui", "server:edge", "server:probe",
		"site:jellyfin.example.com", "site:jellyfin.example.com/photos"}
	if got := anchorNames(e.loadedAnchors()); !slices.Equal(got, want) {
		t.Errorf("anchors loaded into Caddy:\n got %v\nwant %v", got, want)
	}
}

func TestSiteAnchorStaysWhenOtherRoutesChange(t *testing.T) {
	t.Parallel()
	e, owner := restrictedEnv(t)
	create := func(name string) string {
		t.Helper()
		id := mustRoute(t, owner, "POST", "/api/routes", routeBody(name, store.AuthAuthelia)).Body["id"].(float64)
		return "/api/routes/" + strconv.Itoa(int(id))
	}
	const anchor = "site:jellyfin.example.com"
	check := func(after string) {
		t.Helper()
		if got := servedFolder(e.loadedAnchors()[anchor]); got != "jellyfin" {
			t.Errorf("after %s: %s serves %q, want jellyfin", after, anchor, got)
		}
	}
	jellyfin := create("jellyfin")
	check("its creation")
	blog := create("blog") // sorts before it
	check("adding a route")
	moved := routeBody("blog", store.AuthNone)
	moved["host"] = "zine.example.com" // now sorts after it
	mustRoute(t, owner, "PUT", blog, moved)
	check("moving the other route")
	mustRoute(t, owner, "DELETE", blog, nil)
	check("removing the other route")

	renamed := routeBody("jellyfin", store.AuthNone)
	renamed["name"] = "films"
	mustRoute(t, owner, "PUT", jellyfin, renamed)
	check("renaming its own route")

	// SQLite gives the new route the id of the deleted one: the anchor must
	// not move to it.
	mustRoute(t, owner, "DELETE", jellyfin, nil)
	if again := create("photos"); again != jellyfin {
		t.Fatalf("the new route is %s, want the freed %s", again, jellyfin)
	}
	if e.loadedAnchors()[anchor] != nil {
		t.Errorf("%s is still there after its route was removed", anchor)
	}
}

func TestConfigSummaryListsTheAnchors(t *testing.T) {
	t.Parallel()
	e, owner := restrictedEnv(t)
	// With its key, Caddy also gets the CrowdSec app.
	key := e.srv.Config.BouncerKeyPath()
	if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte("bouncer-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustRoute(t, owner, "POST", "/api/routes", routeBody("jellyfin", store.AuthAuthelia))
	off := routeBody("blog", store.AuthNone)
	off["enabled"] = false
	mustRoute(t, owner, "POST", "/api/routes", off)

	r := mustRoute(t, owner, "GET", "/api/config/summary", nil)
	var body struct {
		Caddy struct {
			Anchors []struct {
				ID, Kind, Name, Address string
				Protected               bool
			}
		}
	}
	if err := json.Unmarshal(r.Raw, &body); err != nil {
		t.Fatal(err)
	}
	listed := []string{}
	for _, a := range body.Caddy.Anchors {
		listed = append(listed, a.ID)
		if own := a.ID == "marineris-ui" || a.ID == "authelia-portal"; a.Protected != own {
			t.Errorf("%s: protected is %v", a.ID, a.Protected)
		}
		if a.ID == "site:jellyfin.example.com" && (a.Kind != "site" || a.Name != "jellyfin" || a.Address != "jellyfin.example.com") {
			t.Errorf("site anchor does not name its route and host: %+v", a)
		}
	}
	slices.Sort(listed)
	if !slices.Contains(listed, "app:crowdsec") {
		t.Errorf("app:crowdsec is not listed: %v", listed)
	}
	if loaded := anchorNames(e.loadedAnchors()); !slices.Equal(listed, loaded) {
		t.Errorf("anchors listed and loaded into Caddy differ:\nlisted %v\nloaded %v", listed, loaded)
	}
	if r := e.autheliaClient("carol").do("GET", "/api/config/summary", nil); r.Status != 403 {
		t.Errorf("carol, not an Administrator: %d, want 403", r.Status)
	}
}
