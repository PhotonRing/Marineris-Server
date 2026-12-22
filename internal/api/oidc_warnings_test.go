package api

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// namesIn are the names of the clients listed under key.
func namesIn(item map[string]any, key string) string {
	list, ok := item[key].([]any)
	if !ok {
		return fmt.Sprintf("no list: %v", item[key])
	}
	var out []string
	for _, c := range list {
		out = append(out, c.(map[string]any)["name"].(string))
	}
	return strings.Join(out, ", ")
}

// Renaming a Group concerns every client that admits one of its members, also
// through something else than this Group.
func TestAGroupNamesTheOIDCClientsAdmittingItsMembers(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcAccessEnv(t)
	if r := owner.do("POST", "/api/groups", map[string]any{"name": "nobody"}); r.Status != 201 {
		t.Fatalf("Group: %d %s", r.Status, r.Raw)
	}
	memberClients := func(group string) string {
		t.Helper()
		for _, g := range owner.do("GET", "/api/groups", nil).array() {
			if g["name"] == group {
				return namesIn(g, "member_clients")
			}
		}
		t.Fatalf("no Group %s", group)
		return ""
	}
	if got := memberClients("family"); got != "" {
		t.Errorf("without a client: %s", got)
	}
	// carol is in family, dave in friends.
	for id, access := range map[string]map[string]any{
		"direct": restrictedTo([]int64{e.userID("dave")}), "family": restrictedTo(nil, "family"),
		"empty": restrictedTo(nil, "nobody"),
	} {
		access["client_id"], access["name"] = id, id
		mustCreateClient(t, owner, cloudClient(domain, access))
	}
	check := func(want map[string]string) {
		t.Helper()
		for group, names := range want {
			if got := memberClients(group); got != names {
				t.Errorf("Group %s: %q, want %q", group, got, names)
			}
		}
	}
	check(map[string]string{"family": "family", "friends": "direct", "nobody": ""})

	// One that is off keeps its setup, and one open to any User admits them all.
	open, _ := mustCreateClient(t, owner, cloudClient(domain, map[string]any{"client_id": "open", "name": "open"}))
	mustRoute(t, owner, "POST", open+"/disable", nil)
	check(map[string]string{"family": "family, open", "friends": "direct, open", "nobody": ""})

	// dave joins family: what admits him now concerns it.
	r := mustRoute(t, owner, "PUT", fmt.Sprintf("/api/groups/family/members/%d", e.userID("dave")), nil)
	if got := namesIn(r.Body, "member_clients"); got != "direct, family, open" {
		t.Errorf("once dave is a member: %s", got)
	}
	// The warning does not block.
	mustRoute(t, owner, "PUT", "/api/groups/family", map[string]any{"name": "home"})
	check(map[string]string{"home": "direct, family, open"})
}

func TestADomainNamesItsOIDCClients(t *testing.T) {
	t.Parallel()
	_, owner, domain := oidcEnv(t)
	other := int64(mustRoute(t, owner, "POST", "/api/domains", map[string]any{"name": "other.org"}).Body["id"].(float64))
	path, _ := mustCreateClient(t, owner, cloudClient(domain, nil))
	mustCreateClient(t, owner, cloudClient(other, map[string]any{"client_id": "wiki", "name": "Wiki"}))
	mustCreateClient(t, owner, cloudClient(other, map[string]any{"client_id": "git", "name": "Git"}))
	domains := func() (out []string) {
		for _, d := range owner.do("GET", "/api/domains", nil).array() {
			out = append(out, fmt.Sprintf("%v: %s", d["name"], namesIn(d, "clients")))
		}
		slices.Sort(out)
		return out
	}
	if got, want := domains(), []string{"example.com: Family cloud", "other.org: Git, Wiki"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	// Without its domain, a client stays until it gets another.
	mustRoute(t, owner, "DELETE", fmt.Sprintf("/api/domains/%d", other), nil)
	if got, want := domains(), []string{"example.com: Family cloud"}; !slices.Equal(got, want) {
		t.Errorf("after the removal: %q, want %q", got, want)
	}
	if got := len(owner.do("GET", clientsPath, nil).array()); got != 3 {
		t.Errorf("%d clients left", got)
	}
	mustRoute(t, owner, "PUT", path, updateWith(domain, map[string]any{"name": "Cloud"}))
	if got := domains(); !slices.Equal(got, []string{"example.com: Cloud"}) {
		t.Errorf("after the change: %q", got)
	}
}
