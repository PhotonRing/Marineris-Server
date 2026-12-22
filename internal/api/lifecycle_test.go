package api

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/store"
)

// Allow-lists through Group and User changes: renames, deletions and
// membership changes keep every Allow-list, Hub and Authelia rule right.

// routeLists maps each route's name to "auth allow_list".
func routeLists(c *client) map[string]string {
	out := map[string]string{}
	for _, rt := range c.do("GET", "/api/routes", nil).array() {
		out[rt["name"].(string)] = fmt.Sprint(rt["auth"], " ", rt["allow_list"])
	}
	return out
}

func TestRenamingAGroupKeepsItOnEveryAllowList(t *testing.T) {
	t.Parallel()
	e, owner := restrictedEnv(t)
	mustRoute(t, owner, "POST", "/api/routes", routeBody("media", store.AuthRestricted, "family"))

	mustRoute(t, owner, "PUT", "/api/groups/family", map[string]any{"name": "kin"})

	if got, want := routeLists(owner)["media"], "restricted map[groups:[map[id:3 name:kin]] users:[]]"; got != want {
		t.Errorf("media: %s, want %s", got, want)
	}
	rules := e.autheliaRules()
	if !slices.Contains(rules, "media.example.com  group:kin two_factor") {
		t.Errorf("Authelia does not use the new name: %v", rules)
	}
	if !slices.Contains(hubTitles(e.autheliaClient("carol").do("GET", "/api/hub", nil)), "media") {
		t.Error("carol lost the app after the rename")
	}
}

// groupRoutes maps each Group's name to the routes its read lists.
func groupRoutes(c *client) map[string]string {
	out := map[string]string{}
	for _, g := range c.do("GET", "/api/groups", nil).array() {
		out[g["name"].(string)] = fmt.Sprint(g["routes"])
	}
	return out
}

func TestDeletingAGroupRemovesItFromEveryAllowList(t *testing.T) {
	t.Parallel()
	e, owner := restrictedEnv(t)
	media := mustRoute(t, owner, "POST", "/api/routes", routeBody("media", store.AuthRestricted, "family", "friends"))
	solo := mustRoute(t, owner, "POST", "/api/routes", routeBody("solo", store.AuthRestricted, "family"))
	mustRoute(t, owner, "POST", "/api/routes", routeBody("photos", store.AuthAuthelia))

	// The Groups page tells which Restricted routes allow family, and where
	// it is the only entry (that route will refuse everyone without it).
	want := fmt.Sprintf("[map[id:%v last:false name:media] map[id:%v last:true name:solo]]", media.Body["id"], solo.Body["id"])
	if got := groupRoutes(owner)["family"]; got != want {
		t.Errorf("family's routes: %s, want %s", got, want)
	}
	if got := groupRoutes(owner)["admins"]; got != "[]" {
		t.Errorf("admins' routes: %s", got)
	}

	mustRoute(t, e.signedIn(testUser), "DELETE", "/api/groups/family", nil)

	lists := routeLists(owner)
	if want := "restricted map[groups:[map[id:4 name:friends]] users:[]]"; lists["media"] != want {
		t.Errorf("media: %s, want %s", lists["media"], want)
	}
	// Left with an empty Allow-list, solo stays Restricted and refuses everyone.
	if want := "restricted map[groups:[] users:[]]"; lists["solo"] != want {
		t.Errorf("solo: %s, want %s", lists["solo"], want)
	}
	rules := e.autheliaRules()
	for _, rule := range rules {
		if strings.Contains(rule, "group:family") {
			t.Errorf("rule still names the deleted Group: %s", rule)
		}
		if strings.HasPrefix(rule, "solo.example.com ") && rule != "solo.example.com   deny" {
			t.Errorf("solo admits someone: %s", rule)
		}
	}
	if !slices.Contains(rules, "media.example.com  group:friends two_factor") || !slices.Contains(rules, "solo.example.com   deny") {
		t.Errorf("rules after: %v", rules)
	}
	if got := fmtList(hubTitles(e.autheliaClient("carol").do("GET", "/api/hub", nil))); got != "[photos]" {
		t.Errorf("carol's tiles: %s", got)
	}
	assertAudit(t, e, "group.delete family true")
	entries, err := e.store.ListAudit(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range entries {
		if a.Action == "group.delete" && a.Details != "removed from the Allow-list of media, solo" {
			t.Errorf("audit details: %q", a.Details)
		}
	}
}

func TestMembershipChangesTakeEffectOnTheNextRequest(t *testing.T) {
	t.Parallel()
	e, owner := restrictedEnv(t)
	r := mustRoute(t, owner, "POST", "/api/routes", routeBody("media", store.AuthRestricted, "family"))
	id := strconv.Itoa(int(r.Body["id"].(float64)))
	svg := "PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciLz4="
	mustRoute(t, owner, "PUT", "/api/routes/"+id+"/icon", map[string]any{"data": svg})
	rules := e.autheliaRules()

	// dave's session stays open throughout.
	dave := e.autheliaClient("dave")
	opens := func() (tile bool, icon int) {
		return slices.Contains(hubTitles(dave.do("GET", "/api/hub", nil)), "media"), dave.do("GET", "/api/hub/icons/"+id, nil).Status
	}
	if tile, icon := opens(); tile || icon != 404 {
		t.Fatalf("before: tile %v, icon %d", tile, icon)
	}
	member := "/api/groups/family/members/" + strconv.FormatInt(e.userID("dave"), 10)

	mustRoute(t, owner, "PUT", member, nil)
	if tile, icon := opens(); !tile || icon != 200 {
		t.Errorf("added to family: tile %v, icon %d", tile, icon)
	}
	if got := e.autheliaUsers()["dave"].Groups; !slices.Contains(got, "family") {
		t.Errorf("Authelia's users file: dave in %v", got)
	}

	mustRoute(t, owner, "DELETE", member, nil)
	if tile, icon := opens(); tile || icon != 404 {
		t.Errorf("removed from family: tile %v, icon %d", tile, icon)
	}
	if got := e.autheliaUsers()["dave"].Groups; slices.Contains(got, "family") {
		t.Errorf("Authelia's users file: dave in %v", got)
	}
	// The rules name the Group, not its members: they do not change.
	if got := e.autheliaRules(); !slices.Equal(got, rules) {
		t.Errorf("rules changed:\n%v\nwas\n%v", got, rules)
	}
}

func TestAUsersPageListsTheRestrictedRoutesThatAllowThem(t *testing.T) {
	t.Parallel()
	e, owner := restrictedEnv(t)
	dave := e.userID("dave")
	media := mustRoute(t, owner, "POST", "/api/routes", withUsers(routeBody("media", store.AuthRestricted, "family"), dave))
	notes := routeBody("notes", store.AuthRestricted, "friends", "family")
	notes["enabled"] = false
	notesID := mustRoute(t, owner, "POST", "/api/routes", notes).Body["id"]
	mustRoute(t, owner, "POST", "/api/routes", routeBody("photos", store.AuthAuthelia))
	mustRoute(t, owner, "PUT", "/api/groups/family/members/"+strconv.FormatInt(dave, 10), nil)

	routesOf := func(id int64) string {
		return fmt.Sprint(mustRoute(t, owner, "GET", "/api/users/"+strconv.FormatInt(id, 10), nil).Body["routes"])
	}
	want := fmt.Sprintf("[map[direct:true enabled:true groups:[family] id:%v name:media] map[direct:false enabled:false groups:[family friends] id:%v name:notes]]", media.Body["id"], notesID)
	if got := routesOf(dave); got != want {
		t.Errorf("dave:\n%s\nwant\n%s", got, want)
	}
	want = fmt.Sprintf("[map[direct:false enabled:true groups:[family] id:%v name:media] map[direct:false enabled:false groups:[family] id:%v name:notes]]", media.Body["id"], notesID)
	if got := routesOf(e.userID("carol")); got != want {
		t.Errorf("carol:\n%s\nwant\n%s", got, want)
	}
	// No implicit access: the Owner is on no Allow-list.
	if got := routesOf(e.userID(testUser)); got != "[]" {
		t.Errorf("Owner: %s", got)
	}
}
