package api

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/store"
)

// linkedEnv is oidcAccessEnv with the route "cloud" (Signed-in), its path and
// its id.
func linkedEnv(t *testing.T) (e *env, owner *client, domain int64, route string, routeID any) {
	t.Helper()
	e, owner, domain = oidcAccessEnv(t)
	routeID = mustRoute(t, owner, "POST", "/api/routes", routeBody("cloud", store.AuthAuthelia)).Body["id"]
	return e, owner, domain, fmt.Sprintf("/api/routes/%v", routeID), routeID
}

// linkedTo is the route of a client as the API gives it: "<id> <name>", or "none".
func linkedTo(r resp) string {
	rt, _ := r.Body["route"].(map[string]any)
	if rt == nil {
		return "none"
	}
	return fmt.Sprint(rt["id"], " ", rt["name"])
}

// clientWarnings are a client's as "<code> <values>".
func clientWarnings(r resp) []string {
	out := []string{}
	for _, w := range r.Body["warnings"].([]any) {
		w := w.(map[string]any)
		out = append(out, strings.TrimSpace(fmt.Sprint(w["code"], " ", w["values"])))
	}
	return out
}

func TestAnOIDCClientIsLinkedToARoute(t *testing.T) {
	t.Parallel()
	e, owner, domain, route, id := linkedEnv(t)
	other := mustRoute(t, owner, "POST", "/api/routes", routeBody("photos", store.AuthNone)).Body["id"]
	linked := fmt.Sprint(id, " cloud")
	before := owner.do("GET", "/api/routes", nil).array()

	path, _ := mustCreateClient(t, owner, cloudClient(domain, map[string]any{"route_id": id}))
	if got := linkedTo(owner.do("GET", path, nil)); got != linked {
		t.Fatalf("linked to %q, want %q", got, linked)
	}
	if got := e.audited("oidc_client.create", "%[5]s")[0]; !strings.Contains(got, "; domain example.com; route cloud; Callback addresses: ") {
		t.Errorf("audit: %s", got)
	}
	// Linking changes nothing of the route, which names its client.
	for i, rt := range owner.do("GET", "/api/routes", nil).array() {
		want := "<nil>"
		if rt["name"] == "cloud" {
			want = fmt.Sprintf("map[id:%s name:Family cloud]", path[len(clientsPath)+1:])
		}
		if got := fmt.Sprint(rt["client"]); got != want {
			t.Errorf("client of %v: %s, want %s", rt["name"], got, want)
		}
		delete(rt, "client")
		delete(before[i], "client")
		if fmt.Sprint(rt) != fmt.Sprint(before[i]) {
			t.Errorf("the route changed: %v, was %v", rt, before[i])
		}
	}

	// A route has at most one client, and is one that exists.
	free, _ := mustCreateClient(t, owner, cloudClient(domain, map[string]any{"client_id": "photos", "name": "Photos"}))
	for route, why := range map[any]string{id: "this route already has a client: Family cloud", 999: "no such route"} {
		for step, r := range map[string]resp{
			"create": owner.do("POST", clientsPath, cloudClient(domain, map[string]any{"client_id": "third", "route_id": route})),
			"change": owner.do("PUT", free, updateWith(domain, map[string]any{"route_id": route})),
		} {
			details, _ := r.Body["details"].(map[string]any)
			if r.Status != 400 || details["field"] != "route_id" || !strings.Contains(string(r.Raw), why) {
				t.Errorf("%s with route %v: %d %s", step, route, r.Status, r.Raw)
			}
		}
	}

	// An update without the route keeps it; its other values stay as they are.
	for _, tc := range []struct {
		changes map[string]any
		want    string
	}{
		{map[string]any{"name": "Cloud"}, linked},
		{map[string]any{"route_id": id}, linked},
		{map[string]any{"route_id": other}, fmt.Sprint(other, " photos")},
		{map[string]any{"route_id": nil}, "none"},
		{map[string]any{"route_id": id}, linked},
	} {
		if r := owner.do("PUT", path, updateWith(domain, tc.changes)); r.Status != 200 || linkedTo(r) != tc.want || r.Body["auth"] != store.AuthAuthelia {
			t.Errorf("update with %v: %d %s, want %s", tc.changes, r.Status, r.Raw, tc.want)
		}
	}
	if got := e.audited("oidc_client.update", "%[5]s")[0]; got != "client ID nextcloud; route: none → cloud" {
		t.Errorf("audit: %s", got)
	}

	// Without the route, the client stays, and the answer says which one.
	r := mustRoute(t, owner, "DELETE", route, nil)
	if r.Body["unlinked_client"] != "Family cloud" {
		t.Errorf("deletion: %s", r.Raw)
	}
	if r := owner.do("GET", path, nil); r.Status != 200 || linkedTo(r) != "none" || r.Body["enabled"] != true {
		t.Errorf("client after its route: %d %s", r.Status, r.Raw)
	}
	if got := e.audited("route.delete", "%[5]s")[0]; got != "cloud.example.com; its OIDC client Family cloud is kept, without a route" {
		t.Errorf("audit: %s", got)
	}
}

// Without a domain, a new client gets that of its route.
func TestANewOIDCClientTakesTheDomainOfItsRoute(t *testing.T) {
	t.Parallel()
	_, owner, _, _, id := linkedEnv(t)
	mustRoute(t, owner, "POST", "/api/domains", map[string]any{"name": "other.org"})
	photos := routeBody("photos", store.AuthNone)
	photos["host"] = "photos.other.org"
	photosID := mustRoute(t, owner, "POST", "/api/routes", photos).Body["id"]
	create := func(clientID string, changes map[string]any) resp {
		b := cloudClient(0, map[string]any{"client_id": clientID, "name": clientID})
		delete(b, "domain_id")
		for k, v := range changes {
			b[k] = v
		}
		return owner.do("POST", clientsPath, b)
	}
	for clientID, tc := range map[string]struct {
		route any
		want  string
	}{"cloud": {id, "example.com"}, "photos": {photosID, "other.org"}} {
		if r := create(clientID, map[string]any{"route_id": tc.route}); r.Status != 200 || r.Body["domain"] != tc.want || r.Body["issuer"] != "https://auth."+tc.want {
			t.Errorf("%s: %d %s, want the domain %s", clientID, r.Status, r.Raw, tc.want)
		}
	}
	for name, tc := range map[string]struct {
		changes map[string]any
		field   string
	}{
		"no route either": {nil, "domain_id"},
		"no such route":   {map[string]any{"route_id": 999}, "route_id"},
	} {
		r := create("other", tc.changes)
		if details, _ := r.Body["details"].(map[string]any); r.Status != 400 || details["field"] != tc.field {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}
}

// A deletion of the route that is undone brings the link back.
func TestARouteThatCannotBeDeletedKeepsItsOIDCClient(t *testing.T) {
	t.Parallel()
	e, owner, domain, route, id := linkedEnv(t)
	path, _ := mustCreateClient(t, owner, cloudClient(domain, map[string]any{"route_id": id}))
	e.unhealthyWhen(func(config string) bool { return !strings.Contains(config, "cloud.example.com\n") })
	if r := owner.do("DELETE", route, nil); r.Status < 400 {
		t.Fatalf("deletion: %d %s", r.Status, r.Raw)
	}
	if got := linkedTo(owner.do("GET", path, nil)); !strings.HasSuffix(got, " cloud") {
		t.Errorf("linked to %q", got)
	}
}

func TestTheHubShowsWhatTheRouteAndItsOIDCClientBothAdmit(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcAccessEnv(t)
	e.addUser("erin", "family", "friends")
	e.addUser("frank")
	id := mustRoute(t, owner, "POST", "/api/routes", routeBody("cloud", store.AuthRestricted, "family")).Body["id"]
	icon := fmt.Sprintf("/api/hub/icons/%v", id)
	mustRoute(t, owner, "PUT", fmt.Sprintf("/api/routes/%v/icon", id), map[string]any{"data": "PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciLz4="})
	users := map[string]*client{}
	for _, u := range []string{"carol", "dave", "erin", "frank"} {
		users[u] = e.signedIn(u)
	}
	check := func(step string, want ...string) {
		t.Helper()
		for u, c := range users {
			shown := slices.Contains(want, u)
			status := map[bool]int{true: 200, false: 404}[shown]
			if got := slices.Contains(hubTitles(c.do("GET", "/api/hub", nil)), "cloud"); got != shown {
				t.Errorf("%s: tile for %s: %v", step, u, got)
			}
			if got := c.do("GET", icon, nil).Status; got != status {
				t.Errorf("%s: icon for %s: %d, want %d", step, u, got, status)
			}
		}
	}
	// carol is admitted by the route, dave by the client, erin by both, frank by neither.
	access := restrictedTo(nil, "friends")
	path, _ := mustCreateClient(t, owner, cloudClient(domain, access))
	check("not linked", "carol", "erin")
	access["route_id"] = id
	mustRoute(t, owner, "PUT", path, updateWith(domain, access))
	check("linked", "erin")
	mustRoute(t, owner, "POST", path+"/disable", nil)
	check("client off", "carol", "erin")
	mustRoute(t, owner, "POST", path+"/enable", nil)
	check("client on again", "erin")
	// Administrators manage every route: the Routes page shows its icon.
	if r := owner.do("GET", icon, nil); r.Status != 200 {
		t.Errorf("the Owner's icon: %d", r.Status)
	}
	mustRoute(t, owner, "DELETE", path, nil)
	check("client deleted", "carol", "erin")
}

func TestAnOIDCClientSaysWhatItsRouteMeansForIt(t *testing.T) {
	t.Parallel()
	_, owner, domain := oidcAccessEnv(t)
	b, err := os.ReadFile("testdata/callback_routes.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Host       string   `json:"host"`
		PathPrefix string   `json:"path_prefix"`
		AtTheRoute []string `json:"at_the_route"`
		Elsewhere  []string `json:"elsewhere"`
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	body := routeBody("cloud", store.AuthNone)
	body["host"], body["path_prefix"] = cases.Host, cases.PathPrefix
	r := mustRoute(t, owner, "POST", "/api/routes", body)
	route := fmt.Sprintf("/api/routes/%v", r.Body["id"])
	path, _ := mustCreateClient(t, owner, cloudClient(domain, map[string]any{"callback_addresses": append(slices.Clone(cases.Elsewhere), cases.AtTheRoute...)}))
	check := func(step string, want ...string) {
		t.Helper()
		if got := clientWarnings(owner.do("GET", path, nil)); !slices.Equal(got, want) {
			t.Errorf("%s: %q\nwant %q", step, got, want)
		}
	}
	mismatch := func(addresses []string) string { return "address_mismatch " + fmt.Sprint(addresses) }
	check("without a route")
	mustRoute(t, owner, "PUT", path, updateWith(domain, map[string]any{"route_id": r.Body["id"]}))
	check("linked", mismatch(cases.Elsewhere))
	mustRoute(t, owner, "PUT", path+"/callback-addresses", map[string]any{"callback_addresses": cases.AtTheRoute})
	check("every address at the route")

	// The route moves, and is no longer Public.
	body["host"], body["auth"] = "files.example.com", store.AuthAuthelia
	mustRoute(t, owner, "PUT", route, body)
	check("moved", mismatch(cases.AtTheRoute[:3]), "route_access []")
	mustRoute(t, owner, "DELETE", route, nil)
	check("route deleted")
}
