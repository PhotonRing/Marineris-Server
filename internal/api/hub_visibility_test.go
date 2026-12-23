package api

import (
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

const svgIcon = "PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciLz4=" // <svg xmlns=…/>

// withHub sets the Hub visibility of a route payload.
func withHub(b map[string]any, visibility any) map[string]any {
	b["hub"] = map[string]any{"visibility": visibility}
	return b
}

// visibilityOf is the Hub visibility of a route, as the API gives it.
func visibilityOf(t *testing.T, c *client, name string) any {
	t.Helper()
	for _, rt := range c.do("GET", "/api/routes", nil).array() {
		if rt["name"] == name {
			return rt["hub"].(map[string]any)["visibility"]
		}
	}
	t.Fatalf("no route %s", name)
	return nil
}

func TestWhoSeesATileAndItsIcon(t *testing.T) {
	t.Parallel()
	e, owner := restrictedEnv(t)
	// carol is in family, dave and the Owner are not.
	carol, dave := e.autheliaClient("carol"), e.autheliaClient("dave")
	all, family, none := []string{"carol", "dave", testUser}, []string{"carol"}, []string{}
	for i, tc := range []struct {
		auth, visibility string
		sees             []string
	}{
		{store.AuthNone, "hidden", none},
		{store.AuthNone, "users", all},
		{store.AuthNone, "everyone", all},
		{store.AuthAuthelia, "hidden", none},
		{store.AuthAuthelia, "users", all},
		{store.AuthRestricted, "hidden", none},
		{store.AuthRestricted, "users", family},
	} {
		for _, enabled := range []bool{true, false} {
			name := fmt.Sprintf("app-%d-%v", i, enabled)
			what := fmt.Sprintf("%s, %s, on: %v", tc.auth, tc.visibility, enabled)
			var groups []string
			if tc.auth == store.AuthRestricted {
				groups = []string{"family"}
			}
			body := withHub(routeBody(name, tc.auth, groups...), tc.visibility)
			body["enabled"] = enabled
			id := mustDo(t, owner, "POST", "/api/routes", body).Body["id"]
			mustDo(t, owner, "PUT", fmt.Sprintf("/api/routes/%v/icon", id), map[string]any{"data": svgIcon})
			for user, c := range map[string]*client{"carol": carol, "dave": dave, testUser: owner} {
				sees := enabled && slices.Contains(tc.sees, user)
				if got := slices.Contains(hubTitles(c.do("GET", "/api/hub", nil)), name); got != sees {
					t.Errorf("%s: tile for %s: %v", what, user, got)
				}
				// The Routes page shows every icon to the Administrators.
				status := http.StatusNotFound
				if sees || user == testUser {
					status = http.StatusOK
				}
				if got := c.do("GET", fmt.Sprintf("/api/hub/icons/%v/image", id), nil).Status; got != status {
					t.Errorf("%s: icon for %s: %d, want %d", what, user, got, status)
				}
			}
		}
	}
}

func TestHubVisibilityIsChecked(t *testing.T) {
	t.Parallel()
	_, owner := restrictedEnv(t)
	mustDo(t, owner, "POST", "/api/routes", routeBody("blog", store.AuthNone))
	if got := visibilityOf(t, owner, "blog"); got != "users" {
		t.Errorf("a new route: %v, want users", got)
	}
	const notPublic = "only a Public route can be shown to everyone on the Hub"
	for name, tc := range map[string]struct {
		body map[string]any
		why  string
	}{
		"unknown value":          {withHub(routeBody("blog", store.AuthNone), "visitors"), "must be hidden, users or everyone"},
		"no value":               {withHub(routeBody("blog", store.AuthNone), ""), "must be hidden, users or everyone"},
		"everyone on Signed-in":  {withHub(routeBody("blog", store.AuthAuthelia), "everyone"), notPublic},
		"everyone on Restricted": {withHub(routeBody("blog", store.AuthRestricted, "family"), "everyone"), notPublic},
	} {
		for method, path := range map[string]string{"POST": "/api/routes", "PUT": "/api/routes/1"} {
			r := owner.do(method, path, tc.body)
			details, _ := r.Body["details"].(map[string]any)
			if r.Status != 400 || details["field"] != "visibility" || !strings.Contains(errorMessage(r), tc.why) {
				t.Errorf("%s, %s: %d %s", name, method, r.Status, r.Raw)
			}
		}
	}
	// The yes/no of before is refused, not ignored.
	old := routeBody("blog", store.AuthNone)
	old["hub"] = map[string]any{"visible": true}
	if r := owner.do("PUT", "/api/routes/1", old); r.Status != 400 {
		t.Errorf("visible: %d %s", r.Status, r.Raw)
	}
	if got := visibilityOf(t, owner, "blog"); got != "users" {
		t.Errorf("after the refusals: %v", got)
	}
}

func TestARouteThatStopsBeingPublicIsNoLongerShownToEveryone(t *testing.T) {
	t.Parallel()
	_, owner := restrictedEnv(t)
	mustDo(t, owner, "POST", "/api/routes", withHub(routeBody("blog", store.AuthNone), "everyone"))
	mustDo(t, owner, "POST", "/api/routes", withHub(routeBody("ops", store.AuthNone), "hidden"))
	for _, tc := range []struct{ auth, blog string }{
		{store.AuthNone, "everyone"},
		{store.AuthAuthelia, "users"},
		{store.AuthNone, "users"}, // announcing it again is a decision
	} {
		mustDo(t, owner, "PUT", "/api/routes/1", routeBody("blog", tc.auth))
		mustDo(t, owner, "PUT", "/api/routes/2", routeBody("ops", tc.auth))
		if blog, ops := visibilityOf(t, owner, "blog"), visibilityOf(t, owner, "ops"); blog != tc.blog || ops != "hidden" {
			t.Errorf("%s: blog %v, want %s; ops %v, want hidden", tc.auth, blog, tc.blog, ops)
		}
	}
}

func TestHubVisibilityChangesAreAudited(t *testing.T) {
	t.Parallel()
	e, owner := restrictedEnv(t)
	mustDo(t, owner, "POST", "/api/routes", routeBody("blog", store.AuthNone))
	mustDo(t, owner, "PUT", "/api/routes/1", withHub(routeBody("blog", store.AuthNone), "everyone"))
	mustDo(t, owner, "PUT", "/api/routes/1", routeBody("blog", store.AuthNone)) // no change, no entry
	mustDo(t, owner, "PUT", "/api/routes/1", routeBody("blog", store.AuthAuthelia))
	mustDo(t, owner, "PUT", "/api/routes/1", withHub(routeBody("blog", store.AuthAuthelia), "hidden"))
	e.caddy.fail = fmt.Errorf("simulated Caddy failure")
	if r := owner.do("PUT", "/api/routes/1", withHub(routeBody("blog", store.AuthAuthelia), "users")); r.Status != http.StatusBadGateway {
		t.Fatalf("expected an apply failure, got %d %s", r.Status, r.Raw)
	}
	if got := visibilityOf(t, owner, "blog"); got != "hidden" {
		t.Errorf("after the failed apply: %v", got)
	}
	got := e.audited("route.hub_visibility", "%[1]s %[3]s: %[5]s")
	slices.Reverse(got)
	want := []string{
		testUser + " blog: Users",
		testUser + " blog: from Users to everyone",
		testUser + " blog: from everyone to Users",
		testUser + " blog: from Users to no one",
	}
	if !slices.Equal(got, want) {
		t.Errorf("audit:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Upgrading from 0.2.6: what was on the Hub stays there for the Users, what was
// not stays off it, and nothing is shown to everyone.
func TestUpgradeFrom026KeepsWhoSeesTheRoutes(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, func(path string) {
		schema, err := os.ReadFile("testdata/schema-0.2.6.sql")
		if err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(string(schema)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO settings(key, value) VALUES ('global', '{"setup_complete":true,"hub_title":"Olympus"}')`); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		for name, rt := range map[string]struct {
			auth    string
			visible bool
		}{"blog": {"none", true}, "photos": {"authelia", true}, "ops": {"none", false}} {
			if _, err := db.Exec(`INSERT INTO routes(name, host, kind, target, auth, created_at, updated_at, hub_visible, hub_title) VALUES (?, ?, 'spa', '{"folder":"x"}', ?, ?, ?, ?, ?)`,
				name, name+".example.com", rt.auth, now, now, rt.visible, "The "+name); err != nil {
				t.Fatal(err)
			}
		}
	})
	routes, err := e.store.ListRoutes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, rt := range routes {
		got = append(got, rt.Hub.Title+": "+rt.Hub.Visibility)
	}
	if want := []string{"The blog: users", "The ops: hidden", "The photos: users"}; !slices.Equal(got, want) {
		t.Errorf("after the upgrade: %q, want %q", got, want)
	}
	if st, err := e.store.GetSettings(t.Context()); err != nil || st.HubTitle != "Olympus" || st.HubOpenToVisitors {
		t.Errorf("after the upgrade: %+v, %v; want the Hub closed to Visitors", st, err)
	}
	if r := e.edgeClient().do("GET", "/api/visitors/hub", nil); r.Status != 404 {
		t.Errorf("a Visitor after the upgrade: %d", r.Status)
	}
}
