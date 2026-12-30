package api

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/livelogs"
	"github.com/photonring/marineris-server/internal/store"
)

const (
	shopLog   = "/api/stacks/shop/logs/live"
	workerLog = "/api/stacks/shop/services/worker/logs/live"

	shopApp, shopDB, shopWorker1, shopWorker2 = "a0", "d0", "b1", "b2"
)

// shopEnv is a server with a stack of three services: app, db, and worker, which has
// two containers. The names above begin their IDs. Another stack writes too.
func shopEnv(t *testing.T, turn time.Duration) (e *env, owner *client) {
	t.Helper()
	e = newEnv(t)
	owner, _ = e.completeSetup()
	e.srv.liveTurn = turn
	mustDo(t, owner, "POST", "/api/stacks", map[string]any{"name": "shop", "compose": `services:
  app: {image: "shop:1"}
  db: {image: "postgres:18"}
  worker: {image: "shop:1"}
  cron: {image: "shop:1"}
`})
	e.docker.system = []docker.Container{
		{ID: idOf(shopApp), Name: "shop-app-1", Stack: "shop", Service: "app", State: "running"},
		{ID: idOf(shopDB), Name: "shop-db-1", Stack: "shop", Service: "db", State: "running"},
		{ID: idOf(shopWorker1), Name: "shop-worker-1", Stack: "shop", Service: "worker", State: "running"},
		{ID: idOf(shopWorker2), Name: "shop-worker-2", Stack: "shop", Service: "worker", State: "running"},
		{ID: idOf("ee"), Name: "other-app-1", Stack: "other", Service: "app", State: "running"},
	}
	e.docker.logs.writes(idOf("ee"), noon, "of another stack")
	return e, owner
}

func idOf(start string) string { return strings.Repeat(start, 32) }

// spoken waits for so many lines, and gives each as "service: text".
func (a *liveAnswer) spoken(n int) (out []string) {
	a.t.Helper()
	for len(out) < n {
		e, ok := a.next()
		if !ok || e.Event != livelogs.KindLines {
			a.t.Fatalf("after %q: %v %+v", out, ok, e)
		}
		for _, one := range e.lines(a.t) {
			out = append(out, one.Service+": "+one.Text)
		}
	}
	return out
}

func TestTheLiveLogOfAStackIsMergedByTime(t *testing.T) {
	t.Parallel()
	e, owner := shopEnv(t, time.Minute)
	e.docker.logs.writes(idOf(shopDB), noon.Add(1), "ready")
	e.docker.logs.writes(idOf(shopDB), noon.Add(4), "query")
	e.docker.logs.writes(idOf(shopApp), noon.Add(2), "started")
	e.docker.logs.writes(idOf(shopApp), noon.Add(5), "answered")
	e.docker.logs.writes(idOf(shopWorker2), noon.Add(3), "waits")
	live := owner.live(shopLog, "")
	want := []string{"db: ready", "app: started", "worker: waits", "db: query", "app: answered"}
	if got := live.spoken(5); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	// A line that comes late is not put back above.
	e.docker.logs.writes(idOf(shopWorker1), noon, "late")
	if got := live.spoken(1); got[0] != "worker: late" {
		t.Errorf("%q", got)
	}
	// Only those of the service.
	if got := owner.live(workerLog, "").spoken(2); !slices.Equal(got, []string{"worker: late", "worker: waits"}) {
		t.Errorf("a service: %q", got)
	}
}

// The number of lines is that of the whole view: the newest, whoever wrote them.
func TestTheFirstLinesOfAStackAreTheNewestOfAll(t *testing.T) {
	t.Parallel()
	e, owner := shopEnv(t, time.Minute)
	ids := []string{shopApp, shopDB, shopApp, shopWorker1}
	var all []string
	for i := range 1300 {
		all = append(all, fmt.Sprint("line ", i))
		e.docker.logs.writes(idOf(ids[i%4]), noon.Add(time.Duration(i)), all[i])
	}
	e.docker.logs.writes(idOf(shopWorker2), noon.Add(-time.Hour), "long ago")
	for _, lines := range []int{500, 1200} {
		live := owner.live(fmt.Sprint(shopLog, "?lines=", lines), "")
		if got := live.texts(lines); !slices.Equal(got, all[1300-lines:]) {
			t.Errorf("%d lines: %d, from %q to %q", lines, len(got), got[0], got[len(got)-1])
		}
	}
	if got := owner.live(shopLog+"?lines=5000", "").texts(1301); got[0] != "long ago" || !slices.Equal(got[1:], all) {
		t.Errorf("all: from %q", got[:2])
	}
}

// Each group is sorted by time, whatever the order its lines came in.
func TestEachGroupOfLinesIsSortedByTime(t *testing.T) {
	t.Parallel()
	e, owner := shopEnv(t, time.Minute)
	live := owner.live(shopLog, "")
	live.next()
	e.docker.logs.waitFollowed(4)
	for i := range 200 {
		e.docker.logs.writes(idOf(shopApp), noon.Add(time.Duration(2*i)), "app")
		e.docker.logs.writes(idOf(shopDB), noon.Add(time.Duration(2*i-1)), "db")
	}
	for n := 0; n < 400; {
		event, _ := live.next()
		group := event.lines(t)
		n += len(group)
		if !slices.IsSortedFunc(group, func(a, b livelogs.Line) int { return a.At.Compare(b.At) }) {
			t.Errorf("a group of %d is not sorted", len(group))
		}
	}
}

// Whatever the order the lines of two containers come in, and wherever the view is
// cut, the next one has the rest.
func TestAStackMissesNoLineWhereverTheCutIs(t *testing.T) {
	t.Parallel()
	e, owner := shopEnv(t, time.Minute)
	live, position := owner.live(shopLog, ""), ""
	for i, line := range []struct {
		of string
		at time.Duration
	}{{shopApp, 5}, {shopDB, 2}, {shopDB, 5}, {shopApp, 5}, {shopDB, 3}, {shopWorker1, 1}, {shopApp, 9}, {shopDB, 8}, {shopWorker1, 9}, {shopApp, 7}} {
		text := fmt.Sprint("line ", i)
		e.docker.logs.writes(idOf(line.of), noon.Add(line.at), text)
		if got := live.texts(1); !slices.Equal(got, []string{text}) {
			t.Fatalf("from %q: %q, want %q", position, got, text)
		}
		live.leave()
		position = live.position
		live = owner.live(shopLog, position)
	}
	// Both write while nobody looks: the next turn has it all, by time.
	live.next()
	live.leave()
	position = live.position
	e.docker.logs.writes(idOf(shopDB), noon.Add(20), "third")
	e.docker.logs.writes(idOf(shopApp), noon.Add(10), "first")
	e.docker.logs.writes(idOf(shopApp), noon.Add(15), "second")
	if got := owner.live(shopLog, position).texts(3); !slices.Equal(got, []string{"first", "second", "third"}) {
		t.Errorf("%q", got)
	}
}

// The first lines go out in several groups: a view cut between two of them goes on
// from there, also for a container of which nothing was sent yet.
func TestAStackIsTakenUpInTheMiddleOfItsFirstLines(t *testing.T) {
	t.Parallel()
	e, owner := shopEnv(t, time.Minute)
	var want []string
	write := func(of string, from, to int) {
		for i := from; i < to; i++ {
			want = append(want, fmt.Sprint("line ", i))
			e.docker.logs.writes(idOf(of), noon.Add(time.Duration(i)), want[i])
		}
	}
	write(shopApp, 0, 700)
	write(shopDB, 700, 900)
	write(shopWorker1, 900, 1300)
	for _, lines := range []int{1300, 1000} { // whole, or without the oldest
		position, got := "", []string(nil)
		path := fmt.Sprint(shopLog, "?lines=", lines)
		for len(got) < lines {
			live := owner.live(path, position)
			event, _ := live.next()
			live.leave()
			for _, one := range event.lines(t) {
				got = append(got, one.Text)
			}
			if live.position == position {
				t.Fatalf("stays at %q", position)
			}
			position = live.position
		}
		if !slices.Equal(got, want[1300-lines:]) {
			t.Errorf("%d lines in place of %d, from %q to %q", len(got), lines, got[0], got[len(got)-1])
		}
	}
}

func TestAHoleInAStackIsSaid(t *testing.T) {
	t.Parallel()
	e, owner := shopEnv(t, time.Minute)
	e.docker.logs.writes(idOf(shopApp), noon, "seen")
	e.docker.logs.writes(idOf(shopDB), noon, "seen")
	first := owner.live(shopLog, "")
	first.texts(2)
	first.leave()
	at := 0
	write := func(of string, lines int) {
		for range lines {
			at++
			e.docker.logs.writes(idOf(of), noon.Add(time.Duration(at)), fmt.Sprint("line ", at))
		}
	}
	// None is missing in what Docker gives of each, but the view has room for 5,000.
	write(shopApp, 3000)
	write(shopDB, 2010)
	live := owner.live(shopLog, first.position)
	if got, _ := live.next(); got.Event != "skipped" || got.Data != `{"lines":10}` {
		t.Errorf("%s %.80s", got.Event, got.Data)
	}
	if got := live.texts(5000); got[0] != "line 11" || got[4999] != "line 5010" {
		t.Errorf("from %q to %q", got[0], got[4999])
	}
	// Docker is not asked for all that one of them wrote: nobody knows how many.
	write(shopDB, 3000)
	live = owner.live(shopLog, first.position)
	if got, _ := live.next(); got.Event != "skipped" || got.Data != `{"lines":null}` {
		t.Errorf("%s %.80s", got.Event, got.Data)
	}
}

// A container that the last turn did not have is new: it comes with all it wrote.
func TestAContainerAddedToAStackIsInTheNextTurn(t *testing.T) {
	t.Parallel()
	e, owner := shopEnv(t, time.Minute)
	e.docker.logs.writes(idOf(shopApp), noon, "one")
	first := owner.live(shopLog, "")
	first.texts(1)
	first.leave()
	e.docker.system = append(e.docker.system, docker.Container{ID: idOf("c0"), Name: "shop-cron-1", Stack: "shop", Service: "cron"})
	var want []string
	for i := range 700 {
		want = append(want, fmt.Sprint("line ", i))
		e.docker.logs.writes(idOf("c0"), noon.Add(time.Duration(i-10)), want[i])
	}
	if got := owner.live(shopLog, first.position).texts(700); !slices.Equal(got, want) {
		t.Errorf("from %q", got[0])
	}
}

// Stopped is said of each container, and of the view once nothing runs.
func TestTheMarkersOfAStack(t *testing.T) {
	t.Parallel()
	e, owner := shopEnv(t, 300*time.Millisecond)
	stop := func(of string) {
		e.docker.logs.set(idOf(of), func(l *fakeLog) { l.ended = noon })
	}
	markers := func(path string) (out []string) {
		live := owner.live(path, "")
		for {
			event, ok := live.next()
			if !ok {
				slices.Sort(out)
				return out
			}
			if event.Event == "marker" {
				out = append(out, event.Data)
			}
		}
	}
	marker := func(what, container, service, rest string) string {
		return fmt.Sprintf(`{"what":%q,"container":%q,"service":%q%s}`, what, container, service, rest)
	}
	const at = `,"at":"2026-12-30T12:00:00Z","exit_code":0`
	stop(shopWorker1)
	e.docker.logs.set(idOf(shopDB), func(l *fakeLog) { l.unreadable = true })
	if got := markers(shopLog); !slices.Equal(got, []string{marker("stopped", "shop-worker-1", "worker", at), marker("unreadable", "shop-db-1", "db", "")}) {
		t.Errorf("one stopped, one unreadable: %q", got)
	}
	stop(shopWorker2)
	want := []string{marker("stopped", "shop-worker-1", "worker", at+`,"nothing_runs":true`), marker("stopped", "shop-worker-2", "worker", at+`,"nothing_runs":true`)}
	if got := markers(workerLog); !slices.Equal(got, want) {
		t.Errorf("a service stopped: %q", got)
	}
	// Without a container there is nothing to read yet: a deployment makes one.
	if got := markers("/api/stacks/shop/services/cron/logs/live"); !slices.Equal(got, []string{`{"what":"absent","service":"cron","nothing_runs":true}`}) {
		t.Errorf("a service without a container: %q", got)
	}
	e.docker.system = nil
	if got := markers(shopLog); !slices.Equal(got, []string{`{"what":"absent","nothing_runs":true}`}) {
		t.Errorf("a stack without a container: %q", got)
	}
}

func TestTheLiveLogOfWhatIsNotInAStack(t *testing.T) {
	t.Parallel()
	e, owner := shopEnv(t, 300*time.Millisecond)
	e.docker.logs.writes(idOf(shopApp), noon, "one")
	live := owner.live(shopLog, "")
	live.rest()
	for path, want := range map[string]string{
		"/api/stacks/other/logs/live":              "there is no stack with this name: it was deleted or renamed",
		"/api/stacks/other/services/app/logs/live": "there is no stack with this name: it was deleted or renamed",
		"/api/stacks/shop/services/gone/logs/live": "no such service in this stack",
	} {
		if r := owner.do("GET", path, nil); r.Status != 404 || r.Body["error"] != want {
			t.Errorf("%s: %d %s", path, r.Status, r.Raw)
		}
	}
	mustDo(t, owner, "DELETE", "/api/stacks/shop", nil)
	if r := owner.do("GET", shopLog, nil); r.Status != 404 || !strings.Contains(string(r.Raw), "deleted") {
		t.Errorf("once deleted: %d %s", r.Status, r.Raw)
	}
}

// A container removed between the list and the reading takes nothing from the others.
func TestAContainerRemovedMeanwhileDoesNotEndTheViewOfItsStack(t *testing.T) {
	t.Parallel()
	e, owner := shopEnv(t, time.Minute)
	e.docker.logs.writes(idOf(shopApp), noon, "one")
	e.docker.logs.writes(idOf(shopDB), noon.Add(1), "two")
	e.docker.logs.set(idOf(shopWorker1), func(l *fakeLog) { l.removed = true })
	if got := owner.live(shopLog, "").texts(2); !slices.Equal(got, []string{"one", "two"}) {
		t.Errorf("%q", got)
	}
	if r := owner.do("GET", "/api/containers/shop-worker-1/logs/live", nil); r.Status != 404 {
		t.Errorf("alone: %d %s", r.Status, r.Raw)
	}
}

func TestDockerFailsBeforeTheFirstLinesOfAStack(t *testing.T) {
	t.Parallel()
	e, owner := shopEnv(t, time.Minute)
	e.docker.logs.writes(idOf(shopApp), noon, "one")
	e.docker.logs.set(idOf(shopDB), func(l *fakeLog) { l.broken = true })
	if r := owner.do("GET", shopLog, nil); r.Status != 502 {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
	e.docker.logs.waitFollowed(0)
}

// The right to read is asked for each container of the view: with one that this User
// may not read, nothing is, and that is audited once.
func TestWhoMayReadTheLiveLogOfAStack(t *testing.T) {
	t.Parallel()
	e, _ := shopEnv(t, time.Minute)
	e.setAutheliaProtection(true)
	e.addUser("bob", store.GroupAdmins)
	e.addUser("erin", store.GroupAdmins, store.GroupProxyAdmins)
	for _, c := range e.docker.system {
		e.docker.logs.writes(c.ID, noon, "written")
	}
	owner, bob, erin := e.autheliaClient(testUser), e.autheliaClient("bob"), e.autheliaClient("erin")
	if got := bob.live(shopLog, "").texts(4); len(got) != 4 {
		t.Errorf("without any: %q", got)
	}
	for id, c := range map[string]docker.Container{
		"f1": {Name: "marineris-authelia", Service: "worker"},
		"f2": {Name: "marineris-caddy", Service: "worker"},
		"f3": {Name: "eager_curie", Service: "worker", Helper: true},
		"f4": {Name: "any", Service: "caddy", System: true},
	} {
		c.ID, c.Stack, c.State = idOf(id), "shop", "running"
		e.docker.logs.writes(c.ID, noon, "secret")
		e.docker.system = append(e.docker.system, c)
	}
	for _, path := range []string{shopLog, workerLog} {
		if r := bob.do("GET", path, nil); !refused(r) || !strings.Contains(string(r.Raw), "may quote an Override") || strings.Contains(string(r.Raw), "written") {
			t.Errorf("%s: %d %s", path, r.Status, r.Raw)
		}
	}
	if got := bob.live("/api/stacks/shop/services/app/logs/live", "").texts(1); got[0] != "written" {
		t.Errorf("a service without them: %q", got)
	}
	for _, c := range []*client{owner, erin} {
		if got := c.live(shopLog, "").texts(8); !slices.Contains(got, "secret") {
			t.Errorf("%q", got)
		}
	}
	entries, err := e.store.ListAudit(context.Background(), 200)
	if err != nil {
		t.Fatal(err)
	}
	audited := map[string]int{}
	for _, a := range entries {
		if strings.Contains(a.Action+a.Target, "logs") {
			audited[cmp.Or(a.Actor, "?")+" "+a.Action+" "+a.Target]++
		}
	}
	if want := map[string]int{
		"bob not_allowed GET /api/stacks/{name}/logs/live":                    1,
		"bob not_allowed GET /api/stacks/{name}/services/{service}/logs/live": 1,
	}; !maps.Equal(audited, want) {
		t.Errorf("audited: %v", audited)
	}
}

// Nothing but the end of a turn is missing when a followed container goes.
func TestAStackGoesOnWhenOneOfItsContainersStops(t *testing.T) {
	t.Parallel()
	e, owner := shopEnv(t, time.Minute)
	e.docker.logs.writes(idOf(shopApp), noon, "one")
	live := owner.live(shopLog, "")
	live.texts(1)
	e.docker.logs.waitFollowed(4)
	e.docker.logs.set(idOf(shopDB), func(l *fakeLog) { l.ended = noon })
	if got, _ := live.next(); got.Event != "marker" || !strings.Contains(got.Data, `"what":"stopped","container":"shop-db-1"`) || strings.Contains(got.Data, "nothing_runs") {
		t.Errorf("%+v", got)
	}
	e.docker.logs.writes(idOf(shopApp), noon.Add(1), "two")
	if got := live.texts(1); got[0] != "two" {
		t.Errorf("%q", got)
	}
}

var errRemoved = cerrdefs.ErrNotFound.WithMessage("No such container")
