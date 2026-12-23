package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/updates"
)

// nights is a server with the stack "blog", on which the test makes the nights
// pass.
type nights struct {
	*serviceEnv
	now time.Time
}

func newNights(t *testing.T, services ...string) *nights {
	t.Helper()
	return &nights{newServiceEnv(t, services...), time.Now().UTC().Truncate(24 * time.Hour).Add(4 * time.Hour)}
}

// choose turns Automatic updates on for services of the stack "blog".
func (n *nights) choose(services ...string) {
	n.t.Helper()
	for _, name := range services {
		if r := choose(n.admin, "blog", name, true); r.Status != http.StatusOK {
			n.t.Fatalf("choose %s: %d %s", name, r.Status, r.Raw)
		}
	}
}

// night makes the next daily check and what follows it, and returns what is then
// shown of the last Update of the stack "blog".
func (n *nights) night() string {
	n.t.Helper()
	return n.later(24 * time.Hour)
}

// later is night, some time after the last one.
func (n *nights) later(by time.Duration) string {
	n.t.Helper()
	n.now = n.now.Add(by)
	now := n.now
	n.store.SetClock(func() time.Time { return now })
	n.srv.daily.Started = now.Add(-time.Hour)
	n.srv.daily.Tick(n.t.Context(), now)
	return updateShown(n.admin)
}

// another deploys one more stack of a service "app", with an Update available and
// chosen for Automatic updates.
func (n *nights) another(name string) {
	n.t.Helper()
	image := n.registry.image(name + ":1")
	n.engine.has(image, imageNo(0x40), staysUp)
	n.engine.publishes(image, imageNo(0x41), staysUp)
	deployed(n.t, n.admin, name, map[string]string{"app": "image: '" + image + "'"})
	if r := choose(n.admin, name, "app", true); r.Status != http.StatusOK {
		n.t.Fatalf("choose %s: %d %s", name, r.Status, r.Raw)
	}
}

func (n *nights) stack(stack string) map[string]any {
	n.t.Helper()
	return mustDo(n.t, n.admin, "GET", "/api/stacks/"+stack+"/services", nil).Body
}

func TestTheServicesChosenAreUpdatedAtNight(t *testing.T) {
	t.Parallel()
	n := newNights(t, "app , depends_on: [db]", "db ", "halted ", "private ", "pinned , pull_policy: never")
	n.choose("app", "halted", "private")
	n.engine.halt("blog", "exited", "halted")
	for _, name := range n.services {
		n.newer(name, staysUp)
	}
	n.registry.refuse(n.image("private"), http.StatusUnauthorized)
	before := n.containers()

	// "Check now" makes none.
	checkNow(t, n.env, n.admin)
	n.srv.Wait()
	wantList(t, "replaced after “Check now”", n.replaced(before))

	if got := n.night(); got != updates.Updated {
		t.Fatal(got)
	}
	wantList(t, "calls", n.did(), "download [app]", "download [halted]", "replace [app]", "replace stopped [halted]")
	wantList(t, "replaced", n.replaced(before), "app", "halted")
	if got := n.engine.stateOf("blog", "halted"); got != "created" {
		t.Errorf("the stopped service is %s", got)
	}
	u := n.stack("blog")["update"].(map[string]any)
	if got := fmt.Sprintf("%v %v %v %v", u["services"], u["updated"], u["actor"], u["automatic"]); got != "[app halted] [app halted] Marineris true" {
		t.Errorf("shown: %s", got)
	}
	want := []string{"Marineris stack.update.end blog true app: 101010101010 to 202020202020, halted: 121212121212 to 222222222222"}
	if got := n.audited("stack.update", "%s %s %s %v %s"); !slices.Equal(got, want) {
		t.Errorf("audit log: %q", got)
	}

	// Nothing newer: the next night changes nothing, this result included.
	n.night()
	wantList(t, "calls the next night", n.did())
	if again := n.stack("blog")["update"].(map[string]any); again["started_at"] != u["started_at"] {
		t.Errorf("another update was made: %v", again)
	}
}

func TestOneFailureAtNightReturnsAllTheServicesChosen(t *testing.T) {
	t.Parallel()
	n := newNights(t, "app ", "db ", "other ")
	n.choose("app", "db")
	n.newer("app", unhealthy)
	n.newer("db", staysUp)
	n.newer("other", staysUp)
	if got := n.night(); got != "returned (app: its healthcheck fails)" {
		t.Fatal(got)
	}
	for i, name := range n.services {
		if got := n.engine.running("blog", name); got != ran(i) {
			t.Errorf("%s runs %s", name, got)
		}
	}
}

func TestAnImageThatWasLeftIsNotInstalledAgain(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		life  []moment
		leave func(n *nights) string
		left  string
	}{
		"by a failure": {unhealthy, (*nights).night, "returned (app: its healthcheck fails)"},
		"by hand": {staysUp, func(n *nights) string {
			n.night()
			return n.goBack("app")
		}, updates.Returned},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n := newNights(t, "app ", "db ")
			n.choose("app", "db")
			n.newer("app", tc.life)
			if got := tc.leave(n); got != tc.left {
				t.Fatal(got)
			}
			n.did()
			n.night()
			wantList(t, "calls with the same image", n.did())

			// The others go on without it, and so does it with a newer one.
			n.newer("db", staysUp)
			if got := n.night(); got != updates.Updated {
				t.Error(got)
			}
			wantList(t, "calls with another service", n.did(), "download [db]", "replace [db]")
			n.engine.publishes(n.image("app"), newest(0), staysUp)
			if got := n.night(); got != updates.Updated || n.engine.running("blog", "app") != newest(0) {
				t.Errorf("with a newer image: %s, the app runs %s", got, n.engine.running("blog", "app"))
			}
		})
	}
}

// The registry, or a mirror Docker asks instead, gives the image that was left
// after all.
func TestAnImageThatWasLeftAndComesBackIsNotInstalledEither(t *testing.T) {
	t.Parallel()
	for name, comesBack := range map[string]func(n *nights, back func()){
		"after the check": func(n *nights, back func()) {
			asked := 0
			n.registry.onAsk = func() {
				if asked++; asked == 2 {
					back()
				}
			}
		},
		"during the download": func(n *nights, back func()) { n.engine.onDownload = back },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n := newNights(t, "app ")
			n.choose("app")
			n.newer("app", unhealthy)
			n.night()
			n.engine.publishes(n.image("app"), newest(0), staysUp)
			comesBack(n, func() { n.newer("app", unhealthy) })
			before := n.containers()
			if got := n.night(); got != updates.UpToDate {
				t.Error(got)
			}
			wantList(t, "replaced", n.replaced(before))
			if got := n.engine.tagged(n.image("app")); got != ran(0) {
				t.Errorf("the name of the image leads to %s", got)
			}
		})
	}
}

// blogOf is the file of the stack "blog", with more in its service "app".
func (n *nights) blogOf(more string) map[string]any {
	return map[string]any{"name": "blog", "compose": "services:\n  app: {image: '" + n.image("app") + "'" + more + "}\n"}
}

func (n *nights) save(more string) {
	n.t.Helper()
	mustDo(n.t, n.admin, "PUT", "/api/stacks/blog", n.blogOf(more))
}

func (n *nights) apply(more string) {
	n.t.Helper()
	n.save(more)
	mustDo(n.t, n.admin, "POST", "/api/stacks/blog/deploy", nil)
}

func TestAStackThatIsSkippedSaysWhyUntilTheReasonIsGone(t *testing.T) {
	t.Parallel()
	var answers projectDocker
	for why, tc := range map[string]struct{ begins, ends func(n *nights) }{
		"changes_not_applied": {func(n *nights) { n.save(", restart: always") }, func(n *nights) { n.apply(", restart: always") }},
		"waits_for_owner": {func(n *nights) {
			n.save(", privileged: true")
			n.choose("app") // knowingly
		}, func(n *nights) {
			mustAccept(n.t, n.admin, "blog")
			mustDo(n.t, n.admin, "POST", "/api/stacks/blog/deploy", nil)
		}},
		"refused": {func(n *nights) { n.save(", volumes: ['/etc:/x']") }, func(n *nights) { n.apply("") }},
		"not_checked": {func(n *nights) { n.stacks.server = projectDocker{err: errors.New("connection refused")} },
			func(n *nights) { n.stacks.server = answers }},
		"old_compose": {func(n *nights) { n.docker.imagesFixed = true }, func(n *nights) { n.docker.imagesFixed = false }},
		"check_off": {func(n *nights) { mustChangeCheck(n.t, n.admin, map[string]any{"update_check_enabled": false}) },
			func(n *nights) { mustChangeCheck(n.t, n.admin, map[string]any{"update_check_enabled": true}) }},
	} {
		t.Run(why, func(t *testing.T) {
			t.Parallel()
			n := newNights(t, "app ")
			n.choose("app")
			n.newer("app", staysUp)
			says := func() any { return n.stack("blog")["automatic_skipped"] }
			before := n.containers()
			tc.begins(n)
			if got := says(); got != why {
				t.Errorf("before the night: %v", got)
			}
			if got := n.night(); got != "none" {
				t.Errorf("an update was made: %s", got)
			}
			wantList(t, "calls", n.did())
			wantList(t, "replaced", n.replaced(before))
			if got := says(); got != why {
				t.Errorf("after the night: %v", got)
			}
			// Nothing else tells of it.
			if raw := string(mustDo(t, n.admin, "GET", "/api/overview", nil).Raw); strings.Contains(raw, "blog") {
				t.Errorf("the Dashboard: %s", raw)
			}

			tc.ends(n)
			if got := says(); got != nil {
				t.Errorf("once it is gone: %v", got)
			}
			if got := n.night(); got != updates.Updated {
				t.Errorf("the night after: %s", got)
			}
		})
	}

	// Docker does not answer about a stack that is Unsafe anyway: its file is not
	// what has to be corrected.
	unsafe := newNights(t, "app ")
	unsafe.save(", privileged: true")
	mustAccept(t, unsafe.admin, "blog")
	mustDo(t, unsafe.admin, "POST", "/api/stacks/blog/deploy", nil)
	unsafe.choose("app")
	unsafe.newer("app", staysUp)
	unsafe.stacks.server = projectDocker{err: errors.New("connection refused")}
	if got := unsafe.stack("blog")["automatic_skipped"]; got != "not_checked" {
		t.Errorf("unsafe, and not checked: %v", got)
	}
	if got := unsafe.night(); got != "none" {
		t.Errorf("unsafe, and not checked: %s", got)
	}

	// A stack without a choice has nothing to say.
	n := newNights(t, "app ")
	n.save(", restart: always")
	if got := n.stack("blog")["automatic_skipped"]; got != nil {
		t.Errorf("without a choice: %v", got)
	}
}

// Every stack is judged when its turn comes: "blog" changes while the one before
// it is updated.
func TestWhatChangesBeforeTheTurnOfAStackIsRespected(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		change func(n *nights)
		runs   string // by the app of "blog" afterwards
	}{
		"nothing": {func(*nights) {}, newerOf(0)},
		"the choice turned off": {func(n *nights) {
			if r := choose(n.admin, "blog", "app", false); r.Status != http.StatusOK {
				n.t.Errorf("%d %s", r.Status, r.Raw)
			}
		}, ran(0)},
		"an unsafe setting, applied": {func(n *nights) {
			n.save(", privileged: true")
			mustAccept(n.t, n.admin, "blog")
			mustDo(n.t, n.admin, "POST", "/api/stacks/blog/deploy", nil)
		}, ran(0)},
		"a file saved": {func(n *nights) { n.save(", restart: always") }, ran(0)},
		"another image applied": {func(n *nights) {
			n.engine.has("other:1", imageNo(0x70), staysUp)
			mustDo(n.t, n.admin, "PUT", "/api/stacks/blog", map[string]any{"name": "blog", "compose": "services: {app: {image: 'other:1'}}\n"})
			mustDo(n.t, n.admin, "POST", "/api/stacks/blog/deploy", nil)
		}, imageNo(0x70)},
		"the stack deleted": {func(n *nights) {
			mustDo(n.t, n.admin, "DELETE", "/api/stacks/blog", nil)
			n.engine.removes("blog")
		}, ""},
		"the daily check turned off": {func(n *nights) { mustChangeCheck(n.t, n.admin, map[string]any{"update_check_enabled": false}) }, ran(0)},
		"an older compose.yml":       {func(n *nights) { n.docker.mu.Lock(); n.docker.imagesFixed = true; n.docker.mu.Unlock() }, ran(0)},
		"updated by hand":            {func(n *nights) { mustAccepted(n.t, n.admin, "/api/stacks/blog/update") }, newerOf(0)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n := newNights(t, "app ")
			n.choose("app")
			n.another("a-first")
			n.newer("app", staysUp)
			n.engine.onReplace = sync.OnceFunc(func() { tc.change(n) })
			n.night()
			if got := n.engine.running("a-first", "app"); got != imageNo(0x41) {
				t.Fatalf("the first stack runs %s", got)
			}
			if got := n.engine.running("blog", "app"); got != tc.runs {
				t.Errorf("the app runs %.20q, want %.20q", got, tc.runs)
			}
		})
	}
}

func TestAStackRenamedBeforeItsTurnIsUpdatedUnderItsName(t *testing.T) {
	t.Parallel()
	n := newNights(t, "app ")
	n.choose("app")
	n.another("a-first")
	n.newer("app", staysUp)
	n.engine.onReplace = sync.OnceFunc(func() {
		mustDo(t, n.admin, "POST", "/api/stacks/blog/rename", map[string]any{"name": "a-diary"})
	})
	n.night()
	if u, err := n.store.GetUpdate(t.Context(), "a-diary"); err != nil || u.Outcome != updates.Updated {
		t.Errorf("%+v %v", u, err)
	}
}

// untilTurn waits until so many callers have the turn of "blog" or wait for it.
func (n *nights) untilTurn(count int) {
	users := func() int {
		n.srv.stackChanges.mu.Lock()
		defer n.srv.stackChanges.mu.Unlock()
		if turn := n.srv.stackChanges.names["blog"]; turn != nil {
			return turn.users
		}
		return 0
	}
	for deadline := time.Now().Add(10 * time.Second); users() != count; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			n.t.Errorf("%d have or wait for the turn, not %d", users(), count)
			return
		}
	}
}

// Someone starts another Update right when the turn of a stack has come: the
// Automatic update never waits behind it, but is decided again afterwards.
func TestAnAutomaticUpdateIsDecidedAgainAfterTheUpdateOfSomeoneElse(t *testing.T) {
	t.Parallel()
	for name, changes := range map[string]bool{"nothing else": false, "the choice turned off meanwhile": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n := newNights(t, "app ")
			n.choose("app")
			n.another("z-last")
			if r := choose(n.admin, "z-last", "app", false); r.Status != http.StatusOK {
				t.Fatal(r.Status)
			}
			n.newer("app", staysUp)
			end, err := n.srv.stackChanges.begin(t.Context(), "blog")
			if err != nil {
				t.Fatal(err)
			}
			n.engine.onDownload = sync.OnceFunc(func() {
				end()
				n.untilTurn(0)
				if changes {
					if r := choose(n.admin, "blog", "app", false); r.Status != http.StatusOK {
						t.Errorf("%d %s", r.Status, r.Raw)
					}
				}
			})
			go func() {
				n.untilTurn(2)
				if r := n.admin.do("POST", "/api/stacks/z-last/update", nil); r.Status != http.StatusAccepted {
					t.Errorf("%d %s", r.Status, r.Raw)
				}
			}()
			want := map[bool]string{false: updates.Updated, true: "none"}[changes]
			if got := n.night(); got != want {
				t.Errorf("%s, want %s", got, want)
			}
		})
	}
}

// Marineris stops while the first stack is updated: that Update is concluded at
// the next start, and the stacks whose turn had not come wait for the next night.
func TestARestartDuringTheNight(t *testing.T) {
	t.Parallel()
	n := newNights(t, "app ")
	n.choose("app")
	n.another("a-first")
	n.newer("app", staysUp)
	n.engine.clock.onSleep = sync.OnceFunc(n.cut)
	if got := n.night(); got != "none" {
		t.Errorf("before the restart: %s", got)
	}
	n.restart()
	n.resume()
	if u, err := n.store.GetUpdate(t.Context(), "a-first"); err != nil || u.Outcome != updates.Updated || !u.Automatic {
		t.Errorf("the one cut short: %+v %v", u, err)
	}
	for _, hours := range []time.Duration{1, 6, 12} {
		if got := n.later(hours * time.Hour); got != "none" {
			t.Errorf("the same day: %s", got)
		}
	}
	n.now = n.now.Add(-19 * time.Hour)
	if got := n.night(); got != updates.Updated {
		t.Errorf("the next night: %s", got)
	}
}

// Stopped between two stacks: nothing is recorded for the second.
func TestAStopBetweenTwoStacksStartsNothingMore(t *testing.T) {
	t.Parallel()
	n := newNights(t, "app ")
	n.choose("app")
	n.newer("app", staysUp)
	end, err := n.srv.stackChanges.begin(t.Context(), "blog")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		n.untilTurn(2)
		n.cut()
		end()
	}()
	n.night()
	n.restart()
	if got := n.resume(); got != "none" {
		t.Error(got)
	}
	if got := n.later(time.Hour); got != "none" {
		t.Errorf("the same day: %s", got)
	}
	n.now = n.now.Add(-time.Hour)
	if got := n.night(); got != updates.Updated {
		t.Errorf("the next night: %s", got)
	}
}

// noticed is what is told of the Automatic updates that failed: "stack outcome",
// on the Dashboard then on the page of the stack.
func (n *nights) noticed(c *client, stack string) string {
	n.t.Helper()
	var out []string
	failures, _ := mustDo(n.t, c, "GET", "/api/overview", nil).Body["automatic_failures"].([]any)
	for _, f := range failures {
		f := f.(map[string]any)
		out = append(out, fmt.Sprintf("%s %s", f["stack"], f["update"].(map[string]any)["outcome"]))
	}
	if f, ok := mustDo(n.t, c, "GET", "/api/stacks/"+stack+"/services", nil).Body["automatic_failure"].(map[string]any); ok {
		out = append(out, fmt.Sprintf("page %s", f["outcome"]))
	}
	return strings.Join(out, ", ")
}

func (n *nights) wantNoticed(when, want string) {
	n.t.Helper()
	if got := n.noticed(n.admin, "blog"); got != want {
		n.t.Errorf("%s: %q, want %q", when, got, want)
	}
}

func (n *nights) closeNotice(c *client, stack string, startedAt any) {
	n.t.Helper()
	mustDo(n.t, c, "POST", "/api/stacks/"+stack+"/automatic-failure/close", map[string]any{"started_at": startedAt})
}

const told = "blog returned, page returned"

func TestAFailureIsToldUntilAnUpdateSucceeds(t *testing.T) {
	t.Parallel()
	n := newNights(t, "app ", "db ")
	n.choose("app", "db")
	n.wantNoticed("at first", "")
	n.newer("app", unhealthy)
	n.update("app")
	n.wantNoticed("after a failure by hand", "")

	n.engine.publishes(n.image("app"), newest(0), unhealthy)
	n.night()
	n.wantNoticed("after a failure at night", told)
	n.night()
	n.wantNoticed("the next night, with nothing to do", told)
	n.update("db")
	n.wantNoticed("already up to date, by hand", told)
	n.update("app")
	n.wantNoticed("a failure by hand after it", told)

	// Another service succeeds: the one that failed still runs its older image.
	n.newer("db", staysUp)
	if got := n.night(); got != updates.Updated {
		t.Fatal(got)
	}
	n.wantNoticed("another service updated", told)
	mustDo(t, n.admin, "POST", "/api/stacks/blog/rename", map[string]any{"name": "diary"})
	if got := n.noticed(n.admin, "diary"); got != "diary returned, page returned" {
		t.Errorf("renamed: %q", got)
	}
	mustDo(t, n.admin, "POST", "/api/stacks/diary/rename", map[string]any{"name": "blog"})

	n.engine.publishes(n.image("app"), imageNo(0x71), staysUp)
	if got := n.update("app"); got != updates.Updated {
		t.Fatal(got)
	}
	n.wantNoticed("the service updated", "")
}

func TestAFailureIsToldUntilAnAdministratorClosesIt(t *testing.T) {
	t.Parallel()
	n := newNights(t, "app ")
	n.setAutheliaProtection(true)
	n.addUser("bob", store.GroupAdmins)
	bob := n.signedIn("bob")
	n.choose("app")
	n.newer("app", unhealthy)
	n.night()
	first := n.stack("blog")["automatic_failure"].(map[string]any)["started_at"]

	n.engine.publishes(n.image("app"), newest(0), unhealthy)
	n.night()
	n.closeNotice(n.admin, "blog", first) // the page showed the one before
	n.wantNoticed("another one closed", told)

	last := n.stack("blog")["automatic_failure"].(map[string]any)["started_at"]
	n.closeNotice(bob, "blog", last)
	n.closeNotice(bob, "blog", last)
	n.wantNoticed("closed by bob", "")
	if got := n.audited("stack.automatic_failure", "%s %s %s %v%s"); !slices.Equal(got, []string{"bob stack.automatic_failure.close blog true"}) {
		t.Errorf("audit log: %q", got)
	}
	n.night()
	n.wantNoticed("the same image", "")
	n.engine.publishes(n.image("app"), imageNo(0x71), unhealthy)
	n.night()
	n.wantNoticed("another image that fails", told)
	mustDo(t, n.admin, "DELETE", "/api/stacks/blog", nil)
	if raw := string(mustDo(t, n.admin, "GET", "/api/overview", nil).Raw); strings.Contains(raw, "blog") {
		t.Errorf("deleted: %s", raw)
	}
	if r := n.admin.do("POST", "/api/stacks/blog/automatic-failure/close", map[string]any{"started_at": last}); r.Status != http.StatusNotFound {
		t.Errorf("no such stack: %d %s", r.Status, r.Raw)
	}
}

func TestEveryKindOfFailureAtNightIsTold(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		fails func(n *nights)
		want  string
	}{
		"the download": {func(n *nights) { n.engine.downloadErr = errors.New("connection reset by peer") }, "blog download_failed, page download_failed"},
		"the return": {func(n *nights) {
			n.newer("app", unhealthy)
			n.engine.onReplace = func() {
				n.engine.mu.Lock()
				defer n.engine.mu.Unlock()
				n.engine.lives[ran(0)] = ends(time.Second, 4)
			}
		}, "blog return_failed, page return_failed"},
		"cut short": {func(n *nights) { n.engine.onReplace = n.cut }, told},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n := newNights(t, "app ")
			n.choose("app")
			n.newer("app", staysUp)
			tc.fails(n)
			n.night()
			if name == "cut short" {
				n.restart()
				n.resume()
			}
			n.wantNoticed("afterwards", tc.want)
			// None of these judged the image: it is tried again, except when it failed.
			if name == "the return" {
				return
			}
			n.engine.downloadErr = nil
			if got := n.night(); got != updates.Updated {
				t.Errorf("the next night: %s", got)
			}
			n.wantNoticed("once it succeeded", "")
		})
	}
}
