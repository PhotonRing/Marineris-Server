package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/auth"
	"github.com/photonring/marineris-server/internal/caddy"
	"github.com/photonring/marineris-server/internal/store"
)

const noindex = `[{"handler": "headers", "response": {"set": {"X-Robots-Tag": ["noindex"]}}}]`

// suspendedOf is what the session of c says of Suspended Overrides, by
// component; nil when it says nothing.
func suspendedOf(t *testing.T, c *client) map[string]string {
	t.Helper()
	r := c.do("GET", "/api/auth/session", nil)
	if r.Status != 200 {
		t.Fatalf("session: %d %s", r.Status, r.Raw)
	}
	list, ok := r.Body["suspended_overrides"].([]any)
	if !ok {
		return nil
	}
	out := map[string]string{}
	for _, x := range list {
		o := x.(map[string]any)
		out[o["component"].(string)] = o["reason"].(string)
	}
	return out
}

func (e *env) routeID(name string) string {
	e.t.Helper()
	list, err := e.store.ListRoutes(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	for _, r := range list {
		if r.Name == name {
			return fmt.Sprint(r.ID)
		}
	}
	e.t.Fatalf("no route %s", name)
	return ""
}

// overrideAudit is the audit log of Overrides, newest first.
func (e *env) overrideAudit() string {
	e.t.Helper()
	entries, err := e.store.ListAudit(context.Background(), 200)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, a := range entries {
		if strings.HasPrefix(a.Action, "override.") {
			out = append(out, fmt.Sprintf("%s %s %s: %s", a.Actor, a.Action, a.Target, a.Details))
		}
	}
	return strings.Join(out, "\n")
}

func TestRemovingTheSiteOfAnOverrideSuspendsIt(t *testing.T) {
	e, owner := caddyEnv(t)
	bob := e.signedIn("bob")
	mustSaveCaddy(t, owner, ops(op("add_handlers", "site:docs.example.com", noindex)))
	mustSave(t, owner, "theme: light")
	if !strings.Contains(asJSON(e.loaded()), "noindex") || len(suspendedOf(t, owner)) != 0 {
		t.Fatal("the Override is not applied")
	}

	if r := bob.do("DELETE", "/api/routes/"+e.routeID("docs"), nil); r.Status != 200 {
		t.Fatalf("delete: %d %s", r.Status, r.Raw)
	}
	if cfg := asJSON(e.loaded()); strings.Contains(cfg, "docs.example.com") || strings.Contains(cfg, "noindex") || !strings.Contains(cfg, "app.example.com") {
		t.Errorf("Caddy runs %s", cfg)
	}
	got := suspendedOf(t, owner)
	if len(got) != 1 || !strings.Contains(got["caddy"], "operation 1 (add_handlers on site:docs.example.com): no such site") {
		t.Errorf("suspended: %v", got)
	}
	if !strings.Contains(e.autheliaFile(), "theme: light") {
		t.Error("the Authelia Override went too")
	}
	for _, c := range []*client{owner, bob} {
		o, _ := c.do("GET", "/api/config/summary", nil).Body["overrides"].(map[string]any)["caddy"].(map[string]any)
		if o["set"] != true || o["suspended"] != true || len(o) != 4 {
			t.Errorf("summary: %v", o)
		}
	}

	// The site is back: the Override waits for someone to save it.
	mustRoute(t, bob, "POST", "/api/routes", routeTo("docs", "spa", map[string]any{"folder": "docs"}))
	if strings.Contains(asJSON(e.loaded()), "noindex") || len(suspendedOf(t, owner)) != 1 {
		t.Error("reinstated silently")
	}
	if cur := owner.do("GET", "/api/config/components/caddy/current", nil); strings.Contains(string(cur.Raw), "noindex") {
		t.Error("the current configuration shows a Suspended Override")
	}
	text := owner.do("GET", caddyOverridePath, nil).Body["text"].(string)
	mustSaveCaddy(t, owner, text)
	if !strings.Contains(asJSON(e.loaded()), "noindex") || len(suspendedOf(t, owner)) != 0 {
		t.Error("not applied again")
	}

	// Suspended again, then deleted.
	if r := bob.do("DELETE", "/api/routes/"+e.routeID("docs"), nil); r.Status != 200 || len(suspendedOf(t, owner)) != 1 {
		t.Fatalf("delete: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("DELETE", caddyOverridePath, nil); r.Status != 200 || len(suspendedOf(t, owner)) != 0 {
		t.Errorf("delete the Override: %d %s", r.Status, r.Raw)
	}
	want := `admin override.delete caddy: 
admin override.unsuspend caddy: deleted
bob override.suspend caddy: after: route docs removed
admin override.save caddy: 
admin override.unsuspend caddy: saved again
bob override.suspend caddy: after: route docs removed
admin override.save authelia: 
admin override.save caddy: `
	if got := e.overrideAudit(); got != want {
		t.Errorf("audit:\n%s\nwant:\n%s", got, want)
	}
}

func TestWhoIsToldOfASuspendedOverride(t *testing.T) {
	e, owner := caddyEnv(t)
	e.addUser("erin", store.GroupAdmins)
	e.addUser("dave")
	bob, erin, dave := e.signedIn("bob"), e.signedIn("erin"), e.signedIn("dave")
	member := fmt.Sprintf("/api/groups/proxy-admins/members/%d", e.userID("erin"))
	if r := owner.do("PUT", member, nil); r.Status != 200 {
		t.Fatalf("proxy-admins: %d %s", r.Status, r.Raw)
	}
	mustSaveCaddy(t, owner, ops(op("add_handlers", "site:docs.example.com", noindex)))
	if r := bob.do("DELETE", "/api/routes/"+e.routeID("docs"), nil); r.Status != 200 {
		t.Fatalf("delete: %d %s", r.Status, r.Raw)
	}
	if len(suspendedOf(t, owner)) != 1 || len(suspendedOf(t, erin)) != 1 {
		t.Error("the Owner and Proxy & SSO Administrators are not told")
	}
	for name, c := range map[string]*client{"bob": bob, "dave": dave} {
		if r := c.do("GET", "/api/auth/session", nil); strings.Contains(string(r.Raw), "suspend") {
			t.Errorf("%s is told: %s", name, r.Raw)
		}
	}
	if r := owner.do("DELETE", member, nil); r.Status != 200 {
		t.Fatalf("out of proxy-admins: %d %s", r.Status, r.Raw)
	}
	if suspendedOf(t, erin) != nil {
		t.Error("erin is still told")
	}
}

// A change that is undone takes its suspensions back with it.
func TestAnUndoneChangeLeavesTheOverrideAsItWas(t *testing.T) {
	e, owner := caddyEnv(t)
	mustSave(t, owner, "totp: {issuer: Olympus}")
	route := func(name string) resp {
		r := routeTo(name, "spa", map[string]any{"folder": name})
		r["auth"] = "authelia"
		return owner.do("POST", "/api/routes", r)
	}

	// Authelia refuses the Override once new is there; Caddy is down.
	e.autheliaRefuses("issuer is odd", "Olympus", "new.example.com")
	e.caddyRefuses("new.example.com", errors.New("caddy: admin API unreachable"))
	if r := route("new"); r.Status != 502 {
		t.Fatalf("new: %d %s", r.Status, r.Raw)
	}
	if len(suspendedOf(t, owner)) != 0 || !strings.Contains(e.autheliaFile(), "Olympus") || strings.Contains(e.autheliaFile(), "new.example.com") {
		t.Errorf("not as before: %v\n%s", suspendedOf(t, owner), e.autheliaFile())
	}
	if got := e.overrideAudit(); !strings.HasPrefix(got, "admin override.unsuspend authelia: the change was undone\nadmin override.suspend authelia: after: route new added\n") {
		t.Errorf("audit:\n%s", got)
	}

	// Suspended by a change that stands: another one, undone, changes nothing.
	e.caddyRefuses("", nil)
	if r := route("new"); r.Status != 200 || len(suspendedOf(t, owner)) != 1 {
		t.Fatalf("new: %d %s", r.Status, r.Raw)
	}
	e.caddyRefuses("other.example.com", errors.New("caddy: admin API unreachable"))
	if r := route("other"); r.Status != 502 {
		t.Fatalf("other: %d %s", r.Status, r.Raw)
	}
	if len(suspendedOf(t, owner)) != 1 || strings.Contains(e.autheliaFile(), "Olympus") {
		t.Error("an older suspension was undone")
	}
}

// Another Administrator learns that an Override is suspended, never why.
func TestTheReasonOfASuspensionReachesOnlyThoseWhoSeeOverrides(t *testing.T) {
	const marker = "olympus-marker"
	e, owner := caddyEnv(t)
	bob := e.signedIn("bob")
	check := func(step, component string, r resp) {
		t.Helper()
		e.srv.Wait()
		seen := func(what string, raw []byte) {
			if strings.Contains(string(raw), marker) {
				t.Errorf("%s: %s shows it: %s", step, what, raw)
			}
		}
		if r.Status != 200 {
			t.Errorf("%s: %d %s", step, r.Status, r.Raw)
		}
		seen("the answer", r.Raw)
		if why := suspendedOf(t, owner)[component]; !strings.Contains(why, marker) {
			t.Errorf("%s: the Owner reads %q", step, why)
		}
		for _, rt := range e.srv.Routes() {
			for _, c := range []string{"caddy", "authelia"} {
				if path := strings.ReplaceAll(rt.Pattern, "{component}", c); rt.Method == "GET" && !strings.Contains(path, "{") {
					seen(path, bob.do("GET", path, nil).Raw)
				}
			}
		}
		for _, c := range []string{"caddy", "authelia"} {
			for _, v := range bob.do("GET", "/api/config/components/"+c+"/history", nil).array() {
				path := fmt.Sprintf("/api/config/versions/%v", v["id"])
				seen(path, bob.do("GET", path, nil).Raw)
			}
		}
		seen("the server log", []byte(e.log.String()))
		if alerts := string(owner.do("GET", "/api/overview", nil).Raw); strings.Contains(alerts, "configuration change failed") {
			t.Errorf("%s: the Dashboard reports a failure: %s", step, alerts)
		}
	}
	spa := func(name string) map[string]any { return routeTo(name, "spa", map[string]any{"folder": name}) }

	// A route takes the host of an added site.
	if r := owner.do("POST", "/api/domains", map[string]any{"name": "other.org"}); r.Status != 200 {
		t.Fatalf("domain: %d %s", r.Status, r.Raw)
	}
	mustSaveCaddy(t, owner, ops(addSite("a.other.org"), op("add_handlers", "site:docs.example.com", strings.ReplaceAll(noindex, "noindex", marker))))
	clash := spa("clash")
	clash["host"] = "a.other.org"
	r := bob.do("POST", "/api/routes", clash)
	if r.Status != 200 || !strings.Contains(suspendedOf(t, owner)["caddy"], `used by the route "clash"`) {
		t.Errorf("clash: %d %s, %v", r.Status, r.Raw, suspendedOf(t, owner))
	}

	// Caddy refuses it.
	mustSaveCaddy(t, owner, ops(addSite(marker+".test")))
	e.caddyRefuses(marker, &caddy.LoadError{Status: 400, Message: "bad host " + marker})
	check("refused by Caddy", "caddy", bob.do("POST", "/api/routes", spa("one")))
	e.caddyRefuses("", nil)

	// validate-config refuses it.
	mustSave(t, owner, "totp: {issuer: "+marker+"}")
	e.autheliaRefuses("issuer '"+marker+"' is odd", marker)
	signedIn := spa("two")
	signedIn["auth"] = "authelia"
	check("refused by Authelia", "authelia", bob.do("POST", "/api/routes", signedIn))
	e.autheliaRefuses("")

	// Authelia does not start with it.
	mustSave(t, owner, "totp: {issuer: "+marker+"}")
	e.configs.AutheliaHealth = func(context.Context) error {
		if strings.Contains(mustRead(t, e), marker) {
			return errors.New("no answer from " + marker)
		}
		return nil
	}
	signedIn = spa("three")
	signedIn["auth"] = "authelia"
	check("not healthy", "authelia", bob.do("POST", "/api/routes", signedIn))
	if why := suspendedOf(t, owner)["authelia"]; !strings.Contains(why, "valid, but Authelia did not start with it") {
		t.Errorf("reason: %s", why)
	}
	db, err := os.ReadFile(e.srv.Config.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(db), "did not start with it") {
		t.Error("the reason is stored in clear")
	}
}

// Until a regeneration has suspended it, an Override that no longer fits (as
// after an upgrade) does not keep its editors from the page.
func TestAnOverrideThatNoLongerFitsDoesNotBreakThePage(t *testing.T) {
	const marker = "olympus-marker"
	e, owner := caddyEnv(t)
	sealed, err := testBox().Seal([]byte(ops(op(marker, "admin", "{}"))), "override:caddy")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.PutOverride(context.Background(), "caddy", sealed, testUser); err != nil {
		t.Fatal(err)
	}
	if r := owner.do("GET", "/api/config/components/caddy/current", nil); r.Status != 200 || !strings.Contains(string(r.Raw), "app.example.com") {
		t.Errorf("current: %d %s", r.Status, r.Raw)
	}
	if strings.Contains(e.log.String(), marker) {
		t.Error("the server log quotes it")
	}
}

// A suspension can take minutes: longer than the server's read timeout, which
// must not cut the request, and longer than some people wait.
func TestASlowChangeIsAppliedAndAnswered(t *testing.T) {
	e, owner := caddyEnv(t)
	srv := httptest.NewUnstartedServer(e.srv.Handler(Edge))
	srv.Config.ReadTimeout = 100 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)
	slow := *owner
	slow.base = srv.URL
	e.configs.AutheliaHealth = func(ctx context.Context) error {
		select {
		case <-ctx.Done():
		case <-time.After(300 * time.Millisecond):
		}
		return ctx.Err()
	}
	r := slow.do("PUT", autheliaOverridePath, text("theme: light"))
	if r.Status != 200 || r.Body["text"] != "theme: light" {
		t.Errorf("save: %d %q", r.Status, r.Raw)
	}

	// The browser gives up in the middle.
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "DELETE", srv.URL+autheliaOverridePath, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", owner.origin)
	req.Header.Set("X-CSRF-Token", owner.csrf)
	req.Header.Set("Cookie", auth.SessionCookie+"="+owner.cookie)
	for k, v := range owner.header {
		req.Header.Set(k, v)
	}
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
		t.Fatalf("answered %d before giving up", resp.StatusCode)
	}
	srv.Close() // waits for the request
	if r := owner.do("GET", autheliaOverridePath, nil); r.Body["set"] != false || strings.Contains(e.autheliaFile(), "theme: light") {
		t.Errorf("stopped midway: %s", r.Raw)
	}
}
