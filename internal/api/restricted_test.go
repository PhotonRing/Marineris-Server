package api

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/photonring/marineris-server/internal/store"
)

// restrictedEnv: setup done, the UI behind Authelia, carol in the family
// Group, dave in friends, and the Owner (testUser) in admins only. It
// returns the Owner's client.
func restrictedEnv(t *testing.T) (*env, *client) {
	t.Helper()
	e := newEnv(t)
	e.completeSetup()
	if err := e.store.CreateDomain(context.Background(), &store.Domain{Name: "example.com"}); err != nil {
		t.Fatal(err)
	}
	e.setAutheliaProtection(true)
	e.addUser("carol", "family")
	e.addUser("dave", "friends")
	owner := e.autheliaClient(testUser)
	owner.do("GET", "/api/auth/session", nil)
	return e, owner
}

// routeBody is a route create/update payload for an SPA on name.example.com.
func routeBody(name, auth string, groups ...string) map[string]any {
	b := map[string]any{"name": name, "host": name + ".example.com", "kind": "spa",
		"target": map[string]any{"folder": name}, "auth": auth, "enabled": true}
	if groups != nil {
		b["allow_list"] = map[string]any{"groups": groups}
	}
	return b
}

func mustRoute(t *testing.T, c *client, method, path string, body map[string]any) resp {
	t.Helper()
	r := c.do(method, path, body)
	if r.Status != 200 {
		t.Fatalf("%s %s: %d %s", method, path, r.Status, r.Raw)
	}
	return r
}

func TestRestrictedRouteIsOnlyOnTheHubOfItsGroupsMembers(t *testing.T) {
	t.Parallel()
	e, owner := restrictedEnv(t)
	mustRoute(t, owner, "POST", "/api/routes", routeBody("jellyfin", store.AuthRestricted, "family"))
	mustRoute(t, owner, "POST", "/api/routes", routeBody("photos", store.AuthAuthelia))

	for user, want := range map[string]string{
		"carol": "[jellyfin photos]",
		"dave":  "[photos]",
		// No implicit access: the Owner is not on the Allow-list.
		testUser: "[photos]",
	} {
		if got := hubTitles(e.autheliaClient(user).do("GET", "/api/hub", nil)); fmtList(got) != want {
			t.Errorf("%s's tiles: %v, want %s", user, got, want)
		}
	}
}

func fmtList(s []string) string {
	out := "["
	for i, x := range s {
		if i > 0 {
			out += " "
		}
		out += x
	}
	return out + "]"
}

func TestHubIconOfARestrictedRouteIsOnlyForItsGroupsMembers(t *testing.T) {
	t.Parallel()
	e, owner := restrictedEnv(t)
	id := int(mustRoute(t, owner, "POST", "/api/routes", routeBody("jellyfin", store.AuthRestricted, "family")).Body["id"].(float64))
	path := "/api/routes/" + strconv.Itoa(id)
	svg := "PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciLz4="
	mustRoute(t, owner, "PUT", path+"/icon", map[string]any{"data": svg})
	icon := "/api/hub/icons/" + strconv.Itoa(id)
	if r := e.autheliaClient("carol").do("GET", icon, nil); r.Status != 200 {
		t.Errorf("carol (family): %d", r.Status)
	}
	if r := e.autheliaClient("dave").do("GET", icon, nil); r.Status != 404 {
		t.Errorf("dave (friends): %d, want 404", r.Status)
	}
	// Administrators manage every route: the Routes page shows its icon.
	if r := owner.do("GET", icon, nil); r.Status != 200 {
		t.Errorf("Owner: %d", r.Status)
	}
}

func TestRouteAccessRefusals(t *testing.T) {
	t.Parallel()
	_, owner := restrictedEnv(t)
	for name, c := range map[string]struct {
		body  map[string]any
		field string
	}{
		"empty Allow-list":        {routeBody("a", store.AuthRestricted, []string{}...), "allow_list"},
		"no Allow-list":           {routeBody("b", store.AuthRestricted), "allow_list"},
		"unknown Group":           {routeBody("c", store.AuthRestricted, "family", "nobody"), "allow_list"},
		"Allow-list on Signed-in": {routeBody("d", store.AuthAuthelia, "family"), "allow_list"},
		"Allow-list on Public":    {routeBody("e", store.AuthNone, "family"), "allow_list"},
		"legacy admins":           {routeBody("f", "admins"), "auth"},
		"unknown level":           {routeBody("g", "everyone"), "auth"},
		"unknown User":            {withUsers(routeBody("h", store.AuthRestricted, "family"), 9999), "allow_list"},
		"Users on Signed-in":      {withUsers(routeBody("i", store.AuthAuthelia), 1), "allow_list"},
		"Users on Public":         {withUsers(routeBody("j", store.AuthNone), 1), "allow_list"},
	} {
		r := owner.do("POST", "/api/routes", c.body)
		if r.Status != 400 || r.code() != "invalid" {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
			continue
		}
		if d, _ := r.Body["details"].(map[string]any); d["field"] != c.field {
			t.Errorf("%s: field %v, want %s", name, d["field"], c.field)
		}
		if name == "legacy admins" && !strings.Contains(string(r.Raw), "restricted") {
			t.Errorf("legacy admins: the message does not point to Restricted: %s", r.Raw)
		}
	}
	if rs := owner.do("GET", "/api/routes", nil).array(); len(rs) != 0 {
		t.Errorf("refused routes were saved: %v", rs)
	}
}

// autheliaRules reads back the access rules the last apply wrote, one line
// per rule: "domains resources subjects policy".
func (e *env) autheliaRules() []string {
	e.t.Helper()
	e.srv.Wait()
	b, err := os.ReadFile(filepath.Join(e.srv.Config.AutheliaDir(), "configuration.yml"))
	if err != nil {
		e.t.Fatal(err)
	}
	var doc struct {
		AccessControl struct {
			DefaultPolicy string `yaml:"default_policy"`
			Rules         []struct {
				Domain    []string `yaml:"domain"`
				Resources []string `yaml:"resources"`
				Subject   []string `yaml:"subject"`
				Policy    string   `yaml:"policy"`
			} `yaml:"rules"`
		} `yaml:"access_control"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		e.t.Fatal(err)
	}
	if doc.AccessControl.DefaultPolicy != "deny" {
		e.t.Fatalf("default policy %q", doc.AccessControl.DefaultPolicy)
	}
	out := []string{}
	for _, r := range doc.AccessControl.Rules {
		out = append(out, strings.Join(r.Domain, ",")+" "+strings.Join(r.Resources, ",")+" "+strings.Join(r.Subject, ",")+" "+r.Policy)
	}
	return out
}

func TestAutheliaEnforcesTheAllowList(t *testing.T) {
	t.Parallel()
	e, owner := restrictedEnv(t)
	media := mustRoute(t, owner, "POST", "/api/routes", routeBody("media", store.AuthRestricted, "family", "friends"))
	photos := routeBody("photos", store.AuthAuthelia)
	photos["host"] = "media.example.com"
	photos["path_prefix"] = "/photos"
	mustRoute(t, owner, "POST", "/api/routes", photos)
	want := []string{
		"marineris.example.com   two_factor", // the UI: every User, the API decides the rest
		"media.example.com ^/photos([/?#].*)?$  two_factor",
		"media.example.com  group:family,group:friends two_factor",
		"media.example.com   deny",
	}
	if got := e.autheliaRules(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rules:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// Changing only the Allow-list reaches Authelia.
	path := "/api/routes/" + strconv.Itoa(int(media.Body["id"].(float64)))
	mustRoute(t, owner, "PUT", path, routeBody("media", store.AuthRestricted, "admins"))
	if got := e.autheliaRules(); !slices.Contains(got, "media.example.com  group:admins two_factor") || slices.Contains(got, "media.example.com  group:family,group:friends two_factor") {
		t.Fatalf("after the Allow-list change: %v", got)
	}
	for _, rt := range owner.do("GET", "/api/routes", nil).array() {
		if rt["name"] == "media" {
			if al := fmt.Sprint(rt["allow_list"]); al != "map[groups:[map[id:1 name:admins]] users:[]]" {
				t.Errorf("route read: allow_list %s", al)
			}
		}
	}

	// Back to Public: Caddy and Authelia drop the route's rules.
	mustRoute(t, owner, "PUT", path, routeBody("media", store.AuthNone))
	for _, rule := range e.autheliaRules() {
		if strings.HasPrefix(rule, "media.example.com  ") {
			t.Errorf("rule left for a Public route: %s", rule)
		}
	}
}

func TestRouteAccessChangesAreAudited(t *testing.T) {
	t.Parallel()
	e, owner := restrictedEnv(t)
	r := mustRoute(t, owner, "POST", "/api/routes", routeBody("media", store.AuthAuthelia))
	path := "/api/routes/" + strconv.Itoa(int(r.Body["id"].(float64)))
	mustRoute(t, owner, "PUT", path, routeBody("media", store.AuthRestricted, "friends", "family"))
	mustRoute(t, owner, "PUT", path, routeBody("media", store.AuthRestricted, "family"))
	mustRoute(t, owner, "PUT", path, withUsers(routeBody("media", store.AuthRestricted, "family"), e.userID("dave")))
	entries, err := e.store.ListAudit(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range entries {
		if a.Action == "route.access" {
			got = append(got, a.Actor+" "+a.Target+": "+a.Details)
		}
	}
	slices.Reverse(got)
	want := []string{
		testUser + " media: Signed-in",
		testUser + " media: from Signed-in to Restricted to Group family, Group friends",
		testUser + " media: from Restricted to Group family, Group friends to Restricted to Group family",
		testUser + " media: from Restricted to Group family to Restricted to Group family, User dave",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("audit:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestARouteAccessChangeThatFailsToApplyIsNotAudited(t *testing.T) {
	t.Parallel()
	e, owner := restrictedEnv(t)
	r := mustRoute(t, owner, "POST", "/api/routes", routeBody("media", store.AuthAuthelia))
	path := "/api/routes/" + strconv.Itoa(int(r.Body["id"].(float64)))
	e.caddy.fail = fmt.Errorf("simulated Caddy failure")
	if r := owner.do("PUT", path, routeBody("media", store.AuthRestricted, "family")); r.Status != http.StatusBadGateway {
		t.Fatalf("expected an apply failure, got %d %s", r.Status, r.Raw)
	}
	entries, err := e.store.ListAudit(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range entries {
		if a.Action == "route.update" || a.Action == "route.access" && strings.Contains(a.Details, "Restricted") {
			t.Errorf("audited although the change was rolled back: %s %s", a.Action, a.Details)
		}
	}
	if got := routeLists(owner)["media"]; !strings.HasPrefix(got, "authelia ") {
		t.Errorf("media after the failed apply: %s", got)
	}
}

// withUsers adds User ids to a route payload's Allow-list.
func withUsers(b map[string]any, ids ...int64) map[string]any {
	al, _ := b["allow_list"].(map[string]any)
	if al == nil {
		al = map[string]any{}
		b["allow_list"] = al
	}
	al["users"] = ids
	return b
}

func TestAUserListedDirectlyOpensARestrictedRoute(t *testing.T) {
	t.Parallel()
	e, owner := restrictedEnv(t)
	e.addUser("erin")
	dave := e.userID("dave")
	r := mustRoute(t, owner, "POST", "/api/routes", withUsers(routeBody("media", store.AuthRestricted, "family"), dave))
	id := strconv.Itoa(int(r.Body["id"].(float64)))
	svg := "PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciLz4="
	mustRoute(t, owner, "PUT", "/api/routes/"+id+"/icon", map[string]any{"data": svg})

	for user, want := range map[string]bool{"carol": true, "dave": true, "erin": false, testUser: false} {
		c := e.autheliaClient(user)
		if got := slices.Contains(hubTitles(c.do("GET", "/api/hub", nil)), "media"); got != want {
			t.Errorf("%s has the tile: %v, want %v", user, got, want)
		}
		if user == testUser {
			continue // Administrators see every route's icon on the Routes page
		}
		status := c.do("GET", "/api/hub/icons/"+id, nil).Status
		if (status == 200) != want {
			t.Errorf("%s's icon: %d", user, status)
		}
	}

	// Reads give the User's id and name.
	for _, rt := range owner.do("GET", "/api/routes", nil).array() {
		got := fmt.Sprint(rt["allow_list"])
		if want := fmt.Sprintf("map[groups:[map[id:3 name:family]] users:[map[display_name:dave id:%d username:dave]]]", dave); got != want {
			t.Errorf("allow_list %s, want %s", got, want)
		}
	}

	// Authelia admits the Group and the User, then denies everyone else.
	rules := e.autheliaRules()
	want := []string{"media.example.com  group:family,user:dave two_factor", "media.example.com   deny"}
	if i := slices.Index(rules, want[0]); i < 0 || i+1 >= len(rules) || rules[i+1] != want[1] {
		t.Errorf("rules: %v", rules)
	}
}

func TestDeletingAUserRemovesThemFromEveryAllowList(t *testing.T) {
	t.Parallel()
	e, owner := restrictedEnv(t)
	dave := e.userID("dave")
	mustRoute(t, owner, "POST", "/api/routes", withUsers(routeBody("media", store.AuthRestricted, "family"), dave))
	mustRoute(t, owner, "POST", "/api/routes", withUsers(routeBody("notes", store.AuthRestricted), dave))
	// dave opens photos through friends only: deleting him leaves its Allow-list as is.
	mustRoute(t, owner, "POST", "/api/routes", routeBody("photos", store.AuthRestricted, "friends"))
	if got := e.autheliaRules(); !slices.Contains(got, "notes.example.com  user:dave two_factor") {
		t.Fatalf("rules before: %v", got)
	}

	mustRoute(t, e.signedIn(testUser), "DELETE", "/api/users/"+strconv.FormatInt(dave, 10), nil)

	lists := map[string]string{}
	for _, rt := range owner.do("GET", "/api/routes", nil).array() {
		lists[rt["name"].(string)] = fmt.Sprint(rt["auth"], " ", rt["allow_list"])
	}
	if want := "restricted map[groups:[map[id:3 name:family]] users:[]]"; lists["media"] != want {
		t.Errorf("media: %s, want %s", lists["media"], want)
	}
	// Left with an empty Allow-list, the route stays Restricted and refuses everyone.
	if want := "restricted map[groups:[] users:[]]"; lists["notes"] != want {
		t.Errorf("notes: %s, want %s", lists["notes"], want)
	}
	rules := e.autheliaRules()
	for _, rule := range rules {
		if strings.Contains(rule, "user:dave") {
			t.Errorf("rule still names the deleted User: %s", rule)
		}
		if strings.HasPrefix(rule, "notes.example.com ") && rule != "notes.example.com   deny" {
			t.Errorf("notes admits someone: %s", rule)
		}
	}
	if !slices.Contains(rules, "media.example.com  group:family two_factor") || !slices.Contains(rules, "notes.example.com   deny") {
		t.Errorf("rules after: %v", rules)
	}
	// The audit records the Allow-lists the User was removed from.
	entries, err := e.store.ListAudit(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range entries {
		if a.Action == "user.delete" {
			found = true
			if want := "removed from the Allow-list of media, notes"; a.Details != want {
				t.Errorf("audit details: %q, want %q", a.Details, want)
			}
		}
	}
	if !found {
		t.Error("no user.delete audit entry")
	}
	// A later User with the same name is not let in.
	e.addUser("dave")
	if slices.Contains(hubTitles(e.autheliaClient("dave").do("GET", "/api/hub", nil)), "notes") {
		t.Error("a new dave sees notes")
	}
}
