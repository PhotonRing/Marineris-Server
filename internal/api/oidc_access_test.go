package api

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/store"
)

// oidcAccessEnv is oidcEnv with carol in the family Group and dave in friends.
func oidcAccessEnv(t *testing.T) (*env, *client, int64) {
	t.Helper()
	e, owner, domain := oidcEnv(t)
	e.addUser("dave", "friends")
	return e, owner, domain
}

// restrictedTo is the access of a client Restricted to these Users and Groups.
func restrictedTo(users []int64, groups ...string) map[string]any {
	return map[string]any{"auth": store.AuthRestricted, "allow_list": map[string]any{"users": users, "groups": groups}}
}

func anyUser() map[string]any { return map[string]any{"auth": store.AuthAuthelia} }

// updateWith is a general update of cloudClient's client with changes.
func updateWith(domain int64, changes map[string]any) map[string]any {
	b := map[string]any{"name": "Family cloud", "domain_id": domain}
	for k, v := range changes {
		b[k] = v
	}
	return b
}

// clientPolicy reads back what Authelia enforces for a client: the policy of
// any User, or its own one, as "default; rule; ...".
func (e *env) clientPolicy(id string) string {
	e.t.Helper()
	e.srv.Wait()
	oidc := e.autheliaDoc()["identity_providers"].(map[string]any)["oidc"].(map[string]any)
	policies, _ := oidc["authorization_policies"].(map[string]any)
	for _, c := range oidc["clients"].([]any) {
		c := c.(map[string]any)
		if c["client_id"] != id {
			continue
		}
		name := c["authorization_policy"].(string)
		if name == "two_factor" {
			return name
		}
		p := policies[name].(map[string]any)
		out := []string{fmt.Sprint(p["default_policy"])}
		for _, r := range p["rules"].([]any) {
			out = append(out, fmt.Sprint(r))
		}
		return strings.Join(out, "; ")
	}
	e.t.Fatalf("no client %s", id)
	return ""
}

const admitsNobody = "deny; map[networks:[0.0.0.0/0 ::/0] policy:deny]"

func TestARestrictedOIDCClientHasItsOwnPolicy(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcAccessEnv(t)
	dave := e.userID("dave")
	path, _ := mustCreateClient(t, owner, cloudClient(domain, restrictedTo([]int64{dave}, "family")))
	mustCreateClient(t, owner, cloudClient(domain, map[string]any{"client_id": "two_factor", "name": "Photos"}))

	// The Owner and Administrators are not on it: no implicit access.
	if got, want := e.clientPolicy("nextcloud"), "deny; map[policy:two_factor subject:[group:family user:dave]]"; got != want {
		t.Errorf("policy %q, want %q", got, want)
	}
	if got := e.clientPolicy("two_factor"); got != "two_factor" {
		t.Errorf("a client open to any User: %q", got)
	}
	r := owner.do("GET", path, nil)
	want := fmt.Sprintf("restricted map[groups:[map[id:3 name:family]] users:[map[display_name:dave id:%d username:dave]]]", dave)
	if got := fmt.Sprint(r.Body["auth"], " ", r.Body["allow_list"]); got != want {
		t.Errorf("read: %s, want %s", got, want)
	}

	// A Group's new name reaches the policy; the list follows its id.
	mustRoute(t, owner, "PUT", "/api/groups/family", map[string]any{"name": "home"})
	if got := e.clientPolicy("nextcloud"); !strings.Contains(got, "[group:home user:dave]") {
		t.Errorf("after the rename: %q", got)
	}

	// Without its last entries, the client admits nobody and stays Restricted.
	mustRoute(t, owner, "DELETE", "/api/groups/home", nil)
	mustRoute(t, owner, "DELETE", fmt.Sprintf("/api/users/%d", dave), nil)
	if got := e.clientPolicy("nextcloud"); got != admitsNobody {
		t.Errorf("empty Allow-list: %q, want %q", got, admitsNobody)
	}
	r = owner.do("GET", path, nil)
	if got := fmt.Sprint(r.Body["auth"], " ", r.Body["allow_list"]); got != "restricted map[groups:[] users:[]]" {
		t.Errorf("empty Allow-list: %s", got)
	}
	if got := clientWarnings(r); !slices.Equal(got, []string{"empty_allow_list []"}) {
		t.Errorf("warnings with an empty Allow-list: %q", got)
	}
	if r := mustRoute(t, owner, "PUT", path, updateWith(domain, anyUser())); len(clientWarnings(r)) != 0 {
		t.Errorf("warnings once open to any User: %q", clientWarnings(r))
	}
	log := strings.Join(append(e.audited("group.delete", "%[5]s"), e.audited("user.delete", "%[5]s")...), "\n")
	if want := "removed from the Allow-list of the OIDC client Family cloud"; log != want+"\n"+want {
		t.Errorf("audit: %s", log)
	}
}

func TestChangingWhoMaySignInToAnOIDCClient(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcAccessEnv(t)
	dave := e.userID("dave")
	path, _ := mustCreateClient(t, owner, cloudClient(domain, nil))
	bob := e.signedIn("bob") // an Administrator
	for _, access := range []map[string]any{
		restrictedTo(nil, "friends", "family"), restrictedTo([]int64{dave}, "family"),
		restrictedTo([]int64{dave}, "family"), anyUser(), // the third changes nothing
	} {
		if r := bob.do("PUT", path, updateWith(domain, access)); r.Status != 200 || r.Body["auth"] != access["auth"] || r.Body["issuer"] != "https://auth.example.com" {
			t.Fatalf("change to %v: %d %s", access, r.Status, r.Raw)
		}
		want := map[string]string{store.AuthAuthelia: "two_factor", store.AuthRestricted: "deny; map[policy:two_factor"}[access["auth"].(string)]
		if got := e.clientPolicy("nextcloud"); !strings.HasPrefix(got, want) {
			t.Errorf("policy after %v: %q", access, got)
		}
	}
	// Without an access, an update keeps it.
	bob.do("PUT", path, updateWith(domain, restrictedTo([]int64{dave})))
	if r := bob.do("PUT", path, updateWith(domain, map[string]any{"name": "Cloud"})); r.Status != 200 || r.Body["auth"] != store.AuthRestricted || !strings.Contains(e.clientPolicy("nextcloud"), "[user:dave]") {
		t.Errorf("an update without the access: %d %s", r.Status, r.Raw)
	}
	bob.do("PUT", path, updateWith(domain, anyUser()))
	log := e.audited("oidc_client.", "%[1]s %[2]s %[4]v %[5]s")
	slices.Reverse(log)
	want := []string{
		"bob oidc_client.update true client ID nextcloud; access: any User → Restricted to Group family, Group friends",
		"bob oidc_client.update true client ID nextcloud; access: Restricted to Group family, Group friends → Restricted to Group family, User dave",
		"bob oidc_client.update true client ID nextcloud; access: Restricted to Group family, User dave → any User",
	}
	if !strings.HasSuffix(log[0], "; access: any User") || !slices.Equal(log[1:4], want) {
		t.Errorf("audit:\n%s", strings.Join(log, "\n"))
	}

	// A change Authelia does not run with is undone.
	config := e.autheliaFile()
	e.unhealthyWhen(func(config string) bool { return strings.Contains(config, "authorization_policies") })
	if r := bob.do("PUT", path, updateWith(domain, restrictedTo(nil, "family"))); r.Status != 502 {
		t.Errorf("unhealthy: %d %s", r.Status, r.Raw)
	}
	if r := bob.do("GET", path, nil); r.Body["auth"] != store.AuthAuthelia || e.autheliaFile() != config {
		t.Errorf("after a change that failed: %s", r.Raw)
	}
	if got := e.audited("oidc_client.update", "%[4]v %[5]s")[0]; got != "false client ID nextcloud; access: any User → Restricted to Group family" {
		t.Errorf("audit of the failure: %s", got)
	}
}

func TestOIDCClientAccessIsChecked(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcAccessEnv(t)
	path, _ := mustCreateClient(t, owner, cloudClient(domain, restrictedTo(nil, "family")))
	installed := e.autheliaFile()
	for name, tc := range map[string]struct {
		access     map[string]any
		field, why string
	}{
		"empty Allow-list":     {restrictedTo(nil), "allow_list", "a Restricted client admits at least one User or Group"},
		"no Allow-list":        {map[string]any{"auth": store.AuthRestricted}, "allow_list", "at least one"},
		"unknown Group":        {restrictedTo(nil, "family", "nobody"), "allow_list", `unknown Group \"nobody\"`},
		"unknown User":         {restrictedTo([]int64{9999}), "allow_list", "unknown User 9999"},
		"list for any User":    {map[string]any{"auth": store.AuthAuthelia, "allow_list": map[string]any{"groups": []string{"family"}}}, "allow_list", "only a Restricted client"},
		"Public":               {map[string]any{"auth": store.AuthNone}, "auth", "must be authelia (any User) or restricted"},
		"a list alone":         {map[string]any{"auth": "", "allow_list": map[string]any{"groups": []string{"family"}}}, "auth", "must be"},
		"an access of its own": {map[string]any{"auth": "one_factor"}, "auth", "must be"},
	} {
		create := cloudClient(domain, map[string]any{"client_id": "other", "name": "Other"})
		delete(create, "auth")
		for k, v := range tc.access {
			create[k] = v
		}
		for step, r := range map[string]resp{"create": owner.do("POST", clientsPath, create), "change": owner.do("PUT", path, updateWith(domain, tc.access))} {
			details, _ := r.Body["details"].(map[string]any)
			if r.Status != 400 || details["field"] != tc.field || !strings.Contains(string(r.Raw), tc.why) {
				t.Errorf("%s, %s: %d %s", name, step, r.Status, r.Raw)
			}
		}
	}
	noAccess := cloudClient(domain, map[string]any{"client_id": "other"})
	delete(noAccess, "auth")
	if r := owner.do("POST", clientsPath, noAccess); r.Status != 400 || !strings.Contains(string(r.Raw), "must be authelia") {
		t.Errorf("a new client without an access: %d %s", r.Status, r.Raw)
	}
	if len(owner.do("GET", clientsPath, nil).array()) != 1 || e.autheliaFile() != installed {
		t.Error("a refused access changed something")
	}
	if r := e.signedIn("carol").do("PUT", path, updateWith(domain, anyUser())); r.Status != 403 || r.code() != "not_allowed" {
		t.Errorf("a User who is not an Administrator: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("PUT", clientsPath+"/999", updateWith(domain, anyUser())); r.Status != 404 {
		t.Errorf("unknown client: %d %s", r.Status, r.Raw)
	}
}

// The pages of a User and of a Group list the clients that admit them.
func TestUsersAndGroupsListTheOIDCClientsAdmittingThem(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcAccessEnv(t)
	dave := e.userID("dave")
	for id, access := range map[string]map[string]any{
		"both": restrictedTo([]int64{dave}, "family", "friends"), "family": restrictedTo(nil, "family"), "open": anyUser(),
	} {
		access["client_id"], access["name"] = id, id
		mustCreateClient(t, owner, cloudClient(domain, access))
	}

	for user, want := range map[string]string{
		"dave":   "both direct=true [friends] any=false, open direct=false [] any=true",
		"carol":  "both direct=false [family] any=false, family direct=false [family] any=false, open direct=false [] any=true",
		testUser: "open direct=false [] any=true",
	} {
		var got []string
		for _, c := range owner.do("GET", fmt.Sprintf("/api/users/%d", e.userID(user)), nil).Body["clients"].([]any) {
			c := c.(map[string]any)
			if c["enabled"] != true {
				t.Errorf("%v is off", c["name"])
			}
			got = append(got, fmt.Sprintf("%v direct=%v %v any=%v", c["name"], c["direct"], c["groups"], c["any_user"]))
		}
		if strings.Join(got, ", ") != want {
			t.Errorf("%s: %s\nwant %s", user, strings.Join(got, ", "), want)
		}
	}
	for _, g := range owner.do("GET", "/api/groups", nil).array() {
		var got []string
		for _, c := range g["clients"].([]any) {
			c := c.(map[string]any)
			got = append(got, fmt.Sprintf("%v last=%v", c["name"], c["last"]))
		}
		want := map[string]string{"family": "both last=false, family last=true", "friends": "both last=false"}[g["name"].(string)]
		if strings.Join(got, ", ") != want {
			t.Errorf("Group %s: %v, want %s", g["name"], got, want)
		}
	}
}

// A Group and a User may have the same name: one instead of the other is a
// change, of a client and of a route.
func TestAUserInsteadOfTheGroupOfTheSameName(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcAccessEnv(t)
	e.addUser("lea", "lea")
	lea := []int64{e.userID("lea")}
	client, _ := mustCreateClient(t, owner, cloudClient(domain, restrictedTo(nil, "lea")))
	route := fmt.Sprintf("/api/routes/%v", mustRoute(t, owner, "POST", "/api/routes", routeBody("media", store.AuthRestricted, "lea")).Body["id"])
	mustRoute(t, owner, "PUT", client, updateWith(domain, restrictedTo(lea)))
	mustRoute(t, owner, "PUT", route, withUsers(routeBody("media", store.AuthRestricted), lea...))
	if got := e.clientPolicy("nextcloud"); got != "deny; map[policy:two_factor subject:[user:lea]]" {
		t.Errorf("client: %s", got)
	}
	if rules := e.autheliaRules(); !slices.Contains(rules, "media.example.com  user:lea two_factor") {
		t.Errorf("route: %v", rules)
	}
	for action, want := range map[string]string{
		"oidc_client.update": "client ID nextcloud; access: Restricted to Group lea → Restricted to User lea",
		"route.access":       "from Restricted to Group lea to Restricted to User lea",
	} {
		if got := e.audited(action, "%[5]s")[0]; got != want {
			t.Errorf("audit of %s: %q, want %q", action, got, want)
		}
	}
}
