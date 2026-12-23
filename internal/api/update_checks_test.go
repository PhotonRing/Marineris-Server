package api

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/updates"
)

// deployed creates a stack and deploys it. services gives, by name, the lines
// under each service.
func deployed(t *testing.T, c *client, stack string, services map[string]string) {
	t.Helper()
	mustDo(t, c, "POST", "/api/stacks", map[string]any{"name": stack, "compose": composeOf(services)})
	mustDo(t, c, "POST", "/api/stacks/"+stack+"/deploy", nil)
}

func composeOf(services map[string]string) string {
	out := "services:\n"
	for _, name := range slices.Sorted(maps.Keys(services)) {
		out += "  " + name + ": {" + services[name] + "}\n"
	}
	return out
}

// checkNow presses "Check now" and waits for the end.
func checkNow(t *testing.T, e *env, c *client) {
	t.Helper()
	if r := c.do("POST", "/api/updates/check", nil); r.Status != http.StatusAccepted || r.Body["running"] != true {
		t.Fatalf("check now: %d %s", r.Status, r.Raw)
	}
	e.srv.Wait()
}

// shownState is what the page of a stack says of a service:
// "state tag reason (failure)".
func shownState(t *testing.T, c *client, stack, service string) string {
	t.Helper()
	for _, s := range mustDo(t, c, "GET", "/api/stacks/"+stack+"/services", nil).Body["services"].([]any) {
		v := s.(map[string]any)
		if v["name"] != service {
			continue
		}
		check, ok := v["update_check"].(map[string]any)
		if !ok {
			return "none"
		}
		out := []string{fmt.Sprint(check["state"])}
		for _, key := range []string{"tag", "reason"} {
			if check[key] != nil {
				out = append(out, fmt.Sprint(check[key]))
			}
		}
		if check["failure"] != nil {
			out = append(out, fmt.Sprintf("(%s)", check["failure"]))
		}
		return strings.Join(out, " ")
	}
	t.Fatalf("no service %s in %s", service, stack)
	return ""
}

func wantStates(t *testing.T, c *client, stack string, want map[string]string) {
	t.Helper()
	for service, state := range want {
		if got := shownState(t, c, stack, service); got != state {
			t.Errorf("%s/%s: %s, want %s", stack, service, got, state)
		}
	}
}

// badge tells whether the list and the page of a stack show "Update available".
func badge(t *testing.T, c *client, stack string) bool {
	t.Helper()
	page := mustDo(t, c, "GET", "/api/stacks/"+stack+"/services", nil).Body["update_available"].(bool)
	for _, item := range mustDo(t, c, "GET", "/api/stacks", nil).array() {
		if item["name"] == stack && item["update_available"] != page {
			t.Errorf("%s: %v on its page, %v in the list", stack, page, item["update_available"])
		}
	}
	return page
}

// bothStores runs a test with each of Docker's image stores.
func bothStores(t *testing.T, test func(t *testing.T, e *env, admin *client)) {
	for name, older := range map[string]bool{"containerd": false, "older": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.engine.olderStore = older
			admin, _ := e.completeSetup()
			test(t, e, admin)
		})
	}
}

func TestTheStateOfEachService(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, e *env, admin *client) {
		current, behind, private, gone := e.registry.image("current:2.3"), e.registry.image("behind"), e.registry.image("private:1"), e.registry.image("gone:1")
		for i, name := range []string{current, behind + ":latest", private, gone} {
			e.engine.has(name, imageNo(10+i), staysUp)
			e.engine.publishes(name, imageNo(10+i), staysUp)
		}
		e.engine.has(behind, imageNo(11), staysUp) // as the file names it
		e.engine.publishes(behind+":latest", imageNo(20), staysUp)
		e.registry.refuse(private, http.StatusForbidden)
		e.registry.refuse(gone, http.StatusNotFound)
		pinned := e.registry.image("pinned:1@" + imageNo(5))
		e.engine.has(pinned, imageNo(5), staysUp)
		deployed(t, admin, "apps", map[string]string{
			"behind": "image: '" + behind + "'", "current": "image: '" + current + "'",
			"private": "image: '" + private + "'", "gone": "image: '" + gone + "'",
			"pinned": "image: '" + pinned + "'", "never": "image: '" + behind + "', pull_policy: never",
		})
		mustDo(t, admin, "POST", "/api/stacks", map[string]any{"name": "draft", "compose": composeOf(map[string]string{"app": "image: '" + current + "'"})})

		wantStates(t, admin, "apps", map[string]string{
			"behind": "not_checked latest", "current": "not_checked 2.3", "private": "not_checked 1", "gone": "not_checked 1",
			"pinned": "pinned", "never": "pinned",
		})
		if at := mustDo(t, admin, "GET", "/api/updates/check", nil).Body["finished_at"]; at != nil || badge(t, admin, "apps") {
			t.Errorf("before any check: checked at %v", at)
		}

		checkNow(t, e, admin)
		wantStates(t, admin, "apps", map[string]string{
			"behind": "update_available latest", "current": "up_to_date 2.3",
			"private": "uncheckable 1 sign_in_required", "gone": "uncheckable 1 not_found",
			"pinned": "pinned", "never": "pinned",
		})
		wantStates(t, admin, "draft", map[string]string{"app": "none"})
		if !badge(t, admin, "apps") || badge(t, admin, "draft") {
			t.Error("the badge is for the stack that has an Update available")
		}
		last := mustDo(t, admin, "GET", "/api/updates/check", nil).Body
		if last["running"] != false || last["finished_at"] == nil {
			t.Errorf("after the check: %v", last)
		}
		if asked := e.registry.requests(); len(asked) != 4 {
			t.Errorf("asked for %q", asked)
		}
	})
}

// Two stacks follow one tag; the recreation of the second moved it. Each is
// compared with the image its own container runs.
func TestATagMovedByAnotherStack(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, e *env, admin *client) {
		app := e.registry.image("app:1")
		e.engine.has(app, older, staysUp)
		deployed(t, admin, "first", map[string]string{"app": "image: '" + app + "'"})
		e.engine.has(app, newer, staysUp)
		deployed(t, admin, "second", map[string]string{"app": "image: '" + app + "'"})

		e.engine.publishes(app, newer, staysUp)
		checkNow(t, e, admin)
		wantStates(t, admin, "first", map[string]string{"app": "update_available 1"})
		wantStates(t, admin, "second", map[string]string{"app": "up_to_date 1"})
		if asked := e.registry.requests(); len(asked) != 1 {
			t.Errorf("an image used twice was asked for %d times", len(asked))
		}

		// The registry is back to the first image: it has lost its tag here.
		e.engine.publishes(app, older, staysUp)
		checkNow(t, e, admin)
		wantStates(t, admin, "first", map[string]string{"app": "up_to_date 1"})
		wantStates(t, admin, "second", map[string]string{"app": "update_available 1"})
	})
}

func TestOnlyALastingReasonReplacesTheLastAnswer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	app := e.registry.image("app:1")
	e.engine.has(app, older, staysUp)
	e.engine.publishes(app, newer, staysUp)
	deployed(t, admin, "blog", map[string]string{"app": "image: '" + app + "'"})
	for _, step := range []struct {
		status int
		want   string
	}{
		{http.StatusTooManyRequests, "not_checked 1 (too_many_requests)"},
		{0, "update_available 1"},
		{http.StatusBadGateway, "update_available 1 (registry_error)"},
		{http.StatusNotFound, "uncheckable 1 not_found"},
		{http.StatusTooManyRequests, "uncheckable 1 not_found (too_many_requests)"},
		{0, "update_available 1"},
	} {
		e.registry.refuse(app, step.status)
		checkNow(t, e, admin)
		wantStates(t, admin, "blog", map[string]string{"app": step.want})
	}

	// Another Marineris on the same database: it has just been restarted.
	next := New(e.srv.Deps)
	list, err := e.store.ListStacks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	states, err := next.checkStates(t.Context(), list, e.engine.list())
	last, lerr := next.lastCheck(t.Context())
	if err != nil || lerr != nil || last.Running || states["blog"]["app"].State != "update_available" || last.FinishedAt == nil {
		t.Errorf("after a restart: %+v, last check %+v, %v %v", states, last, err, lerr)
	}
}

func TestOneCheckAtATimeAsksAFewRegistriesAtOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	services := map[string]string{}
	for i := range 10 {
		name := e.registry.image(fmt.Sprintf("app%d:1", i))
		e.engine.has(name, imageNo(30+i), staysUp)
		e.engine.publishes(name, imageNo(30+i), staysUp)
		services[fmt.Sprintf("app%d", i)] = "image: '" + name + "'"
	}
	deployed(t, admin, "apps", services)

	var mu sync.Mutex
	now, most := 0, 0
	begun, finish := make(chan struct{}, 10), make(chan struct{})
	e.registry.onAsk = func() {
		mu.Lock()
		now++
		most = max(most, now)
		mu.Unlock()
		begun <- struct{}{}
		<-finish
		mu.Lock()
		now--
		mu.Unlock()
	}
	for range 3 { // the later ones join the first
		if r := admin.do("POST", "/api/updates/check", nil); r.Status != http.StatusAccepted {
			t.Fatalf("check now: %d %s", r.Status, r.Raw)
		}
		select {
		case <-begun:
		case <-time.After(10 * time.Second):
			t.Fatal("no registry was asked")
		}
	}
	if running := mustDo(t, admin, "GET", "/api/stacks/apps/services", nil).Body["last_check"].(map[string]any)["running"]; running != true {
		t.Error("the page of a stack does not say that a check runs")
	}
	close(finish)
	e.srv.Wait()
	if asked := e.registry.requests(); len(asked) != 10 || most > 4 {
		t.Errorf("%d requests, %d at once", len(asked), most)
	}
}

// What an Update downloads is newer than the last check: the service does not
// have an Update available for being ahead of it.
func TestTheStateFollowsTheImageThatRuns(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, e *env, admin *client) {
		app := e.registry.image("app:1")
		e.engine.has(app, older, staysUp)
		e.engine.publishes(app, older, staysUp)
		deployed(t, admin, "blog", map[string]string{"app": "image: '" + app + "'"})
		checkNow(t, e, admin)
		e.registry.requests()

		e.engine.publishes(app, newer, staysUp)
		if got := updateApp(t, e, admin); got != updates.Updated {
			t.Fatalf("update: %s", got)
		}
		wantStates(t, admin, "blog", map[string]string{"app": "up_to_date 1"})

		// One that fails: the Previous image runs again, and there is a newer one.
		broken := imageNo(9)
		e.engine.publishes(app, broken, []moment{{state: "exited", exitCode: 1}})
		if got := updateApp(t, e, admin); !strings.HasPrefix(got, updates.Returned) {
			t.Fatalf("update: %s", got)
		}
		wantStates(t, admin, "blog", map[string]string{"app": "update_available 1"})

		if asked := e.registry.requests(); len(asked) != 2 {
			t.Errorf("two updates asked the registry for %q", asked)
		}

		// Recreated from what is on the server: nothing newer came.
		mustDo(t, admin, "POST", "/api/stacks/blog/services/app/recreate", nil)
		wantStates(t, admin, "blog", map[string]string{"app": "update_available 1"})

		// A deployment that downloads an image the server does not have.
		other := e.registry.image("other:1")
		e.engine.publishes(other, newer, staysUp)
		deployed(t, admin, "other", map[string]string{"app": "image: '" + other + "'"})
		wantStates(t, admin, "other", map[string]string{"app": "up_to_date 1"})
		if asked := e.registry.requests(); len(asked) != 0 {
			t.Errorf("the registry was asked for %q without a check", asked)
		}
	})
}

// The saved file names another image than the containers run: comparing the two
// would announce an Update that is a change to apply.
func TestAnImageThatIsNotAppliedIsNotCompared(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	first, second := e.registry.image("app:1"), e.registry.image("app:2")
	e.engine.has(first, older, staysUp)
	e.engine.publishes(first, older, staysUp)
	e.engine.publishes(second, newer, staysUp)
	deployed(t, admin, "blog", map[string]string{"app": "image: '" + first + "'"})
	mustDo(t, admin, "PUT", "/api/stacks/blog", map[string]any{"compose": composeOf(map[string]string{"app": "image: '" + second + "'"})})
	checkNow(t, e, admin)
	wantStates(t, admin, "blog", map[string]string{"app": "not_checked 2 not_applied"})
	mustDo(t, admin, "POST", "/api/stacks/blog/deploy", nil)
	wantStates(t, admin, "blog", map[string]string{"app": "up_to_date 2"})
}

func TestACheckWithoutDockerKeepsTheLastOne(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin, _ := e.completeSetup()
	checkNow(t, e, admin)
	before := mustDo(t, admin, "GET", "/api/updates/check", nil).Body["finished_at"]
	e.docker.listErr = fmt.Errorf("the daemon does not answer")
	checkNow(t, e, admin)
	if at := mustDo(t, admin, "GET", "/api/updates/check", nil).Body["finished_at"]; at != before || before == nil {
		t.Errorf("last check: %v, was %v", at, before)
	}
}
