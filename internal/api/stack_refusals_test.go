package api

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/updates"
)

const (
	refusedMeanwhile = true
	allowedMeanwhile = false
)

// whileUpdating says, for every route about stacks and containers, whether it is
// refused while an Update of the stack waits or runs. {name} is a stack of the
// service "app", {id} its container.
var whileUpdating = []struct {
	route   string
	refused bool
	body    any
}{
	{"GET /api/containers", allowedMeanwhile, nil},
	{"GET /api/containers/{id}", allowedMeanwhile, nil},
	{"GET /api/containers/{id}/logs/live", allowedMeanwhile, nil},
	{"GET /api/containers/{id}/logs/download", allowedMeanwhile, nil},
	{"GET /api/containers/{id}/measurements", allowedMeanwhile, nil},
	{"POST /api/containers/{id}/start", refusedMeanwhile, nil},
	{"POST /api/containers/{id}/stop", refusedMeanwhile, nil},
	{"POST /api/containers/{id}/restart", refusedMeanwhile, nil},
	{"DELETE /api/containers/{id}", refusedMeanwhile, nil},

	{"GET /api/stacks", allowedMeanwhile, nil},
	{"GET /api/stack-icons", allowedMeanwhile, nil},
	{"POST /api/stacks", allowedMeanwhile, map[string]any{"name": "another", "compose": namedCompose}},
	{"POST /api/stacks/check", allowedMeanwhile, stackBody(namedCompose, "")},
	{"GET /api/stacks/{name}", allowedMeanwhile, nil},
	{"GET /api/stacks/{name}/services", allowedMeanwhile, nil},
	{"GET /api/stacks/{name}/volumes", allowedMeanwhile, nil},
	{"POST /api/stacks/{name}/automatic-failure/close", allowedMeanwhile, map[string]any{"started_at": "2026-12-23T04:00:00Z"}},
	{"PUT /api/stacks/{name}", refusedMeanwhile, stackBody(namedCompose, "")},
	{"POST /api/stacks/{name}/accept", refusedMeanwhile, map[string]any{"version": "x", "settings": []any{}}},
	{"POST /api/stacks/{name}/deploy", refusedMeanwhile, nil},
	{"POST /api/stacks/{name}/down", refusedMeanwhile, nil},
	{"POST /api/stacks/{name}/restart", refusedMeanwhile, nil},
	{"POST /api/stacks/{name}/start", refusedMeanwhile, nil},
	{"POST /api/stacks/{name}/rename", refusedMeanwhile, map[string]any{"name": "other"}},
	{"POST /api/stacks/{name}/update", refusedMeanwhile, nil},
	{"DELETE /api/stacks/{name}", refusedMeanwhile, nil},

	{"GET /api/stacks/{name}/logs/live", allowedMeanwhile, nil},
	{"GET /api/stacks/{name}/services/{service}/logs/live", allowedMeanwhile, nil},
	{"GET /api/stacks/{name}/services/{service}/measurements", allowedMeanwhile, nil},
	{"PUT /api/stacks/{name}/services/{service}", refusedMeanwhile, map[string]any{"image": "y"}},
	{"POST /api/stacks/{name}/services/{service}/start", refusedMeanwhile, nil},
	{"POST /api/stacks/{name}/services/{service}/stop", refusedMeanwhile, nil},
	{"POST /api/stacks/{name}/services/{service}/restart", refusedMeanwhile, nil},
	{"POST /api/stacks/{name}/services/{service}/recreate", refusedMeanwhile, nil},
	{"POST /api/stacks/{name}/services/{service}/update", refusedMeanwhile, nil},
	{"POST /api/stacks/{name}/services/{service}/return", refusedMeanwhile, nil},
	{"PUT /api/stacks/{name}/services/{service}/automatic", refusedMeanwhile, map[string]any{"automatic": true}},

	{"PUT /api/stacks/{name}/icons/{service}", allowedMeanwhile, map[string]any{"data": base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000"))}},
	{"GET /api/stacks/{name}/icons/{service}/image", allowedMeanwhile, nil},
	{"DELETE /api/stacks/{name}/icons/{service}", allowedMeanwhile, nil},

	{"GET /api/updates/check", allowedMeanwhile, nil},
	{"POST /api/updates/check", allowedMeanwhile, nil},
}

func TestEveryActionOnAStackSaysWhetherAnUpdateRefusesIt(t *testing.T) {
	t.Parallel()
	answered := map[string]bool{}
	for _, a := range whileUpdating {
		answered[a.route] = true
	}
	for _, rt := range newEnv(t).srv.Routes() {
		route := rt.Method + " " + rt.Pattern
		if (strings.HasPrefix(rt.Pattern, "/api/stack") || strings.HasPrefix(rt.Pattern, "/api/container") || strings.HasPrefix(rt.Pattern, "/api/updates")) && !answered[route] {
			t.Errorf("%s: whileUpdating does not say whether it is refused during an update", route)
		}
		delete(answered, route)
	}
	for route := range answered {
		t.Errorf("%s: no such route", route)
	}
}

// deployedHome is acceptEnv with the stack deployed, without unsafe settings:
// "app" runs the image older, and the registry has the image newer.
func deployedHome(t *testing.T) (e *env, owner, bob *client) {
	t.Helper()
	e, owner, bob = acceptEnv(t)
	e.engine.has(appImage, older, staysUp)
	e.engine.publishes(appImage, newer, staysUp)
	mustSaveStack(t, bob, homeCompose, "")
	mustDo(t, bob, "POST", "/api/stacks/home/deploy", nil)
	return e, owner, bob
}

const homeCompose = "services:\n  app:\n    image: " + appImage + "\n"

// Each request arrives while another change has the turn, and an Update is
// recorded before that turn ends: there is no gap between the two.
func TestNothingChangesAStackDuringItsUpdate(t *testing.T) {
	t.Parallel()
	e, owner, _ := deployedHome(t)
	fill := strings.NewReplacer("{name}", "home", "{service}", "app", "{id}", "home-app-1")
	ask := func(route string, body any) resp {
		method, path, _ := strings.Cut(fill.Replace(route), " ")
		if strings.HasSuffix(path, "/measurements") {
			path += "?period=1h"
		}
		return owner.do(method, path, body)
	}
	before, err := e.store.GetStack(t.Context(), "home")
	if err != nil {
		t.Fatal(err)
	}
	calls := len(reached(e))
	for _, a := range whileUpdating {
		if !a.refused {
			continue
		}
		end, err := e.srv.stackChanges.begin(t.Context(), "home")
		if err != nil {
			t.Fatal(err)
		}
		answer := queued(t, e, func() resp { return ask(a.route, a.body) })
		u := &store.Update{Stack: "home", Step: updates.StepDownloading}
		if err := e.store.BeginUpdate(t.Context(), u); err != nil {
			t.Error(err)
		}
		end()
		if r := <-answer; r.Status != http.StatusConflict || r.code() != "update_running" {
			t.Errorf("%s: %d %s", a.route, r.Status, r.Raw)
		}
		if err := e.store.EndUpdate(t.Context(), u, nil); err != nil {
			t.Error(err)
		}
	}
	if got := reached(e)[calls:]; len(got) != 0 {
		t.Errorf("reached Docker: %v", got)
	}
	if after, err := e.store.GetStack(t.Context(), "home"); err != nil || after.Compose != before.Compose || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("the stack changed: %+v %v", after, err)
	}

	if err := e.store.BeginUpdate(t.Context(), &store.Update{Stack: "home", Step: updates.StepDownloading}); err != nil {
		t.Fatal(err)
	}
	for _, a := range whileUpdating {
		if a.refused {
			continue
		}
		if r := ask(a.route, a.body); r.Status != http.StatusOK && r.Status != http.StatusAccepted {
			t.Errorf("%s: %d %s", a.route, r.Status, r.Raw)
		}
	}
	// The other stacks and containers are not concerned.
	mustDo(t, owner, "POST", "/api/containers/web/restart", nil)
	mustDo(t, owner, "PUT", "/api/stacks/another", map[string]any{"name": "another", "compose": homeCompose})
}

func TestTheListsSayWhichStackIsBeingUpdated(t *testing.T) {
	t.Parallel()
	e, owner, _ := deployedHome(t)
	listed := func() (out []string) {
		for _, path := range []string{"/api/stacks", "/api/containers"} {
			for _, i := range owner.do("GET", path, nil).array() {
				if i["update_running"] == true {
					out = append(out, fmt.Sprint(i["name"]))
				}
			}
		}
		return out
	}
	if got := listed(); len(got) != 0 {
		t.Errorf("before: %q", got)
	}
	var during []string
	e.engine.onDownload = func() { during = listed() }
	if r := owner.do("POST", "/api/stacks/home/services/app/update", nil); r.Status != http.StatusAccepted {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	e.srv.Wait()
	if !slices.Equal(during, []string{"home", "home-app-1"}) {
		t.Errorf("during: %q", during)
	}
	if got := listed(); len(got) != 0 {
		t.Errorf("afterwards: %q", got)
	}
}

func TestAnUpdateThatCannotStartSaysWhy(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		prepare func(t *testing.T, e *env, bob *client)
		want    string
	}{
		"changes not applied": {func(t *testing.T, _ *env, bob *client) {
			mustSaveStack(t, bob, homeCompose+"    restart: always\n", "")
		}, "409 changes_not_applied"},
		"another .env not applied": {func(t *testing.T, _ *env, bob *client) {
			mustSaveStack(t, bob, homeCompose, "A=1")
		}, "409 changes_not_applied"},
		"containers of a deployment that never succeeded": {func(t *testing.T, e *env, _ *client) {
			if _, err := e.openDB().Exec("UPDATE stacks SET deployed_at = NULL"); err != nil {
				t.Fatal(err)
			}
		}, "409 changes_not_applied"},
		"changes that wait for the Owner": {func(t *testing.T, _ *env, bob *client) {
			mustSaveStack(t, bob, homeCompose+"    privileged: true\n", "")
		}, "422 waits_for_owner"},
		"changes that the policy refuses": {func(t *testing.T, _ *env, bob *client) {
			mustSaveStack(t, bob, homeCompose+"    volumes: [\"/srv/marineris-test:/x\"]\n", "")
		}, "422 policy"},
		"not deployed": {func(_ *testing.T, e *env, _ *client) {
			e.engine.removes("home")
		}, "409 not_deployed"},
		"an older compose.yml": {func(_ *testing.T, e *env, _ *client) {
			e.setDocker(func(f *fakeDocker) { f.imagesFixed = true })
		}, "409 old_compose"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, _, bob := deployedHome(t)
			tc.prepare(t, e, bob)
			// A return is refused for the same reasons.
			for _, action := range []string{"update", "return"} {
				r := bob.do("POST", "/api/stacks/home/services/app/"+action, nil)
				if got := fmt.Sprintf("%d %s", r.Status, r.code()); got != tc.want {
					t.Errorf("%s: %s, want %s: %s", action, got, tc.want, r.Raw)
				}
			}
			e.srv.Wait()
			if slices.ContainsFunc(e.stacks.calls, func(c string) bool { return strings.HasPrefix(c, "download:") }) {
				t.Errorf("reached Docker: %q", e.stacks.calls)
			}
			if u := mustDo(t, bob, "GET", "/api/stacks/home/services", nil).Body["update"]; u != nil {
				t.Errorf("recorded: %v", u)
			}
		})
	}
}

// Recreating one service does not make the changes of the others applied: an
// Update of these would apply them.
func TestChangesStayPendingUntilEveryServiceHasThem(t *testing.T) {
	t.Parallel()
	e, admin := updateEnv(t, staysUp, staysUp)
	pending := func(want bool, when string) {
		t.Helper()
		if got := mustDo(t, admin, "GET", "/api/stacks/blog/services", nil).Body["pending_changes"]; got != want {
			t.Errorf("%s: pending changes %v", when, got)
		}
	}
	pending(false, "once deployed")
	mustDo(t, admin, "PUT", "/api/stacks/blog/services/db", map[string]any{"restart": "always", "deploy": true})
	pending(false, "after the only change was applied")
	mustDo(t, admin, "PUT", "/api/stacks/blog/services/db", map[string]any{"restart": "no"})
	pending(true, "after a change of db")
	mustDo(t, admin, "POST", "/api/stacks/blog/services/app/recreate", nil)
	pending(true, "after app was recreated")
	mustDo(t, admin, "PUT", "/api/stacks/blog/services/app", map[string]any{"restart": "always", "deploy": true})
	pending(true, "after app was changed and recreated")
	if r := admin.do("POST", "/api/stacks/blog/services/db/update", nil); r.code() != "changes_not_applied" {
		t.Errorf("update: %d %s", r.Status, r.Raw)
	}
	mustDo(t, admin, "POST", "/api/stacks/blog/deploy", nil)
	pending(false, "after a deployment")
	if got := updateApp(t, e, admin); got != updates.Updated {
		t.Errorf("update: %s", got)
	}
}

// docs/adr/0004: running an accepted stack as it is, its Updates included, is
// for every Administrator.
func TestEveryAdministratorUpdatesAnAcceptedStack(t *testing.T) {
	t.Parallel()
	e, owner, bob := deployedHome(t)
	mustSaveStack(t, bob, homeCompose+"    privileged: true\n", "")
	mustAccept(t, owner, "home")
	mustDo(t, bob, "POST", "/api/stacks/home/deploy", nil)
	if r := bob.do("POST", "/api/stacks/home/services/app/update", nil); r.Status != http.StatusAccepted {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	e.srv.Wait()
	if got := e.engine.running("home", "app"); got != newer {
		t.Errorf("the app runs %s", got)
	}
	mustAccepted(t, bob, "/api/stacks/home/services/app/return")
	e.srv.Wait()
	if got := e.engine.running("home", "app"); got != older {
		t.Errorf("after the return the app runs %s", got)
	}
}
