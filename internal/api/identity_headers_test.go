package api

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/store"
)

// siteChain is the handlers of a site in the JSON last loaded into Caddy.
func (e *env) siteChain(anchor string) []map[string]any {
	e.t.Helper()
	e.srv.Wait()
	e.caddy.mu.Lock()
	defer e.caddy.mu.Unlock()
	var cfg struct {
		Apps struct {
			HTTP struct {
				Servers map[string]struct {
					Routes []struct {
						ID     string `json:"@id"`
						Handle []struct {
							Routes []struct {
								Handle []map[string]any `json:"handle"`
							} `json:"routes"`
						} `json:"handle"`
					} `json:"routes"`
				} `json:"servers"`
			} `json:"http"`
		} `json:"apps"`
	}
	if err := json.Unmarshal(e.caddy.running, &cfg); err != nil {
		e.t.Fatal(err)
	}
	for _, r := range cfg.Apps.HTTP.Servers["edge"].Routes {
		if r.ID == anchor {
			return r.Handle[0].Routes[0].Handle
		}
	}
	e.t.Fatalf("no site %s in %s", anchor, e.caddy.running)
	return nil
}

// removesIdentity tells whether a handler removes every identity header of
// the request.
func removesIdentity(h map[string]any) bool {
	req, _ := h["request"].(map[string]any)
	del, _ := req["delete"].([]any)
	for _, name := range []string{"Remote-User", "Remote-Groups", "Remote-Email", "Remote-Name"} {
		if !slices.Contains(del, any(name)) {
			return false
		}
	}
	return h["handler"] == "headers"
}

func routeTo(name, kind string, target map[string]any) map[string]any {
	return map[string]any{"name": name, "host": name + ".example.com", "kind": kind, "target": target, "auth": "none", "enabled": true}
}

func TestPublicRoutesRemoveIdentityHeaders(t *testing.T) {
	t.Parallel()
	e, _ := restrictedEnv(t)
	e.addUser("bob", store.GroupAdmins)
	bob := e.signedIn("bob")
	mustDo(t, bob, "POST", "/api/routes", routeTo("app", "container", map[string]any{"container": "web", "port": 80}))
	mustDo(t, bob, "POST", "/api/routes", routeTo("nas", "external", map[string]any{"url": "http://10.0.0.9:5000"}))
	mustDo(t, bob, "POST", "/api/routes", routeTo("docs", "spa", map[string]any{"folder": "docs"}))
	// Saved by an earlier version: still rendered, and protected.
	if err := e.store.CreateRoute(context.Background(), &store.Route{Name: "old", Host: "old.example.com", Kind: store.RouteContainer,
		Target: store.RouteTarget{Container: "marineris", Port: 8080}, Auth: store.AuthNone, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if r := bob.do("POST", "/api/config/apply", nil); r.Status != 200 {
		t.Fatalf("apply: %d %s", r.Status, r.Raw)
	}
	for _, name := range []string{"app", "nas", "docs", "old"} {
		chain := e.siteChain("site:" + name + ".example.com")
		if len(chain) < 2 || !slices.ContainsFunc(chain[:len(chain)-1], removesIdentity) {
			t.Errorf("%s passes the client's identity headers on: %v", name, chain)
		}
	}
}

func TestRoutesCannotTargetMarinerisItself(t *testing.T) {
	t.Parallel()
	e, _ := restrictedEnv(t)
	e.addUser("bob", store.GroupAdmins)
	bob := e.signedIn("bob")
	id := mustDo(t, bob, "POST", "/api/routes", routeTo("app", "container", map[string]any{"container": "web", "port": 80})).Body["id"]
	loads := e.settledLoads()
	container := func(name string) map[string]any {
		return routeTo("own", "container", map[string]any{"container": name, "port": 8080})
	}
	url := func(u string) map[string]any { return routeTo("own", "external", map[string]any{"url": u}) }
	for _, body := range []map[string]any{
		container("marineris"), container("/marineris"), container("Marineris"), container("marineris.marineris_ui"),
		container("marineris-authelia"), container("authelia"), container("marineris-crowdsec"), container("marineris-caddy"),
		container("marineris-socket-proxy"), container("marineris-valkey"),
		url("http://marineris:8080"), url("http://marineris-ui:8080"), url("http://marineris-crowdsec-side:8080"), url("http://authelia:9091"), url("http://socket-proxy:2375"), url("http://crowdsec:8080"),
		url("http://marineris-caddy.marineris-apps"),
		// Docker also resolves the ID of a container.
		container("0123456789ab"), container(strings.Repeat("0a", 32)), container("0123456789ab.marineris_ui"), url("http://0123456789ab:8080"),
	} {
		for method, path := range map[string]string{"POST": "/api/routes", "PUT": fmt.Sprintf("/api/routes/%v", id)} {
			r := bob.do(method, path, body)
			details, _ := r.Body["details"].(map[string]any)
			if r.Status != 400 || details["field"] != "target" {
				t.Errorf("%s %v: %d %s", method, body["target"], r.Status, r.Raw)
			}
		}
	}
	if n := e.settledLoads(); n != loads {
		t.Errorf("%d configurations loaded", n-loads)
	}
	// Names that only look alike.
	mustDo(t, bob, "POST", "/api/routes", routeTo("three", "external", map[string]any{"url": "http://0123456789ab.lan"}))
	mustDo(t, bob, "POST", "/api/routes", routeTo("one", "container", map[string]any{"container": "marineris-backup", "port": 80}))
	mustDo(t, bob, "POST", "/api/routes", routeTo("two", "external", map[string]any{"url": "https://marineris.example.org"}))
}
