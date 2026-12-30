package api

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/livelogs"
	"github.com/photonring/marineris-server/internal/store"
)

// inShort is what a view shows, in short: "service: text" for a line, "what name" for a
// marker.
func inShort(t *testing.T, e liveEvent) (out []string) {
	t.Helper()
	switch e.Event {
	case livelogs.KindLines:
		for _, one := range e.lines(t) {
			out = append(out, one.Service+": "+one.Text)
		}
	case livelogs.KindMarker:
		var m livelogs.Marker
		if err := json.Unmarshal([]byte(e.Data), &m); err != nil {
			t.Fatal(err)
		}
		text := strings.TrimSpace(m.What + " " + m.Container)
		if !m.At.IsZero() {
			text += m.At.Format(" 15:04:05")
		}
		if m.ExitCode != nil {
			text += fmt.Sprint(" code ", *m.ExitCode)
		}
		if m.NothingRuns {
			text += " nothing runs"
		}
		out = append(out, text)
	default:
		out = append(out, e.Event)
	}
	return out
}

// shows waits for what a view shows next.
func (a *liveAnswer) shows(want ...string) {
	a.t.Helper()
	var got []string
	for len(got) < len(want) {
		e, ok := a.next()
		if !ok {
			break
		}
		got = append(got, inShort(a.t, e)...)
	}
	if !slices.Equal(got, want) {
		a.t.Fatalf("shows\n%q, want\n%q", got, want)
	}
}

// whole is all that a turn shows until its end.
func (a *liveAnswer) whole() (out []string) {
	a.t.Helper()
	for {
		e, ok := a.next()
		if !ok {
			return out
		}
		out = append(out, inShort(a.t, e)...)
	}
}

func followed(t *testing.T, e *env) { t.Cleanup(e.docker.events.follow(e.srv)) }

func TestAViewGoesOnWhenItsContainerRestarts(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	followed(t, e)
	e.docker.logs.set(id, func(l *fakeLog) { l.started = noon })
	e.docker.logs.writes(id, noon.Add(time.Second), "one")
	live := owner.live(webLog, "")
	live.shows("web: one")
	e.docker.logs.waitFollowed(1)
	e.docker.stops(id, noon.Add(2*time.Second), 3)
	live.shows("stopped web-1 12:00:02 code 3 nothing runs")
	e.docker.logs.writes(id, noon.Add(4*time.Second), "two") // before Docker says that it started
	e.docker.starts(id, noon.Add(3*time.Second))
	live.shows("started web-1 12:00:03", "web: two")

	// A quick one: when the view looks, it already runs again.
	e.docker.logs.writes(id, noon.Add(5*time.Second), "three")
	live.shows("web: three")
	for i := range 5 {
		at := noon.Add(time.Duration(10*(i+1)) * time.Second)
		e.docker.logs.writes(id, at, "last words")
		e.docker.stops(id, at.Add(time.Second), 0)
		e.docker.starts(id, at.Add(2*time.Second))
		e.docker.logs.writes(id, at.Add(3*time.Second), "again")
		live.shows("web: last words", "stopped web-1 "+at.Add(time.Second).Format("15:04:05")+" code 0 nothing runs",
			"started web-1 "+at.Add(2*time.Second).Format("15:04:05"), "web: again")
	}
}

func TestAViewGoesOnWithTheContainerThatReplacesItsOwn(t *testing.T) {
	t.Parallel()
	for name, path := range map[string]string{"container": "/api/containers/shop-app-1/logs/live", "service": "/api/stacks/shop/services/app/logs/live"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, owner := shopEnv(t, time.Minute)
			followed(t, e)
			e.docker.logs.writes(idOf(shopApp), noon, "old")
			live := owner.live(path, "")
			live.shows("app: old")
			e.docker.logs.waitFollowed(1)
			e.docker.replaces(idOf(shopApp), idOf("a1"), noon.Add(time.Second))
			live.shows("stopped shop-app-1 12:00:01 code 143 nothing runs", "replaced shop-app-1 12:00:02")
			e.docker.logs.writes(idOf("a1"), noon.Add(3*time.Second), "new")
			live.shows("app: new")
			live.leave()
			// The next turn has nothing more to say, and one that opens nothing of before.
			e.docker.logs.writes(idOf("a1"), noon.Add(4*time.Second), "newer")
			owner.live(path, live.position).shows("app: newer")
			owner.live(path, "").shows("app: new", "app: newer")
		})
	}
}

// Without events, each turn finds by itself what happened since the last one.
func TestTheNextTurnCatchesUpWithoutEvents(t *testing.T) {
	t.Parallel()
	const app = "/api/stacks/shop/services/app/logs/live"
	alone := "/api/containers/shop-app-1/logs/live"
	for _, path := range []string{app, alone} {
		e, owner := shopEnv(t, 200*time.Millisecond)
		e.docker.events.breaks()
		e.docker.logs.set(idOf(shopApp), func(l *fakeLog) { l.started = noon })
		e.docker.logs.writes(idOf(shopApp), noon.Add(time.Second), "one")
		position := ""
		turn := func(want ...string) {
			t.Helper()
			live := owner.live(path, position)
			if got := live.whole(); !slices.Equal(got, append(want, "end")) {
				t.Errorf("%s shows\n%q, want\n%q", path, got, want)
			}
			position = live.position
		}
		turn("app: one")
		// It restarted.
		e.docker.logs.writes(idOf(shopApp), noon.Add(2*time.Second), "bye")
		e.docker.stops(idOf(shopApp), noon.Add(3*time.Second), 0)
		e.docker.starts(idOf(shopApp), noon.Add(4*time.Second))
		e.docker.logs.writes(idOf(shopApp), noon.Add(5*time.Second), "hello")
		turn("app: bye", "started shop-app-1 12:00:04", "app: hello")
		turn()
		// It was replaced.
		e.docker.logs.writes(idOf("a1"), noon.Add(8*time.Second), "new")
		e.docker.replaces(idOf(shopApp), idOf("a1"), noon.Add(6*time.Second))
		turn("replaced shop-app-1 12:00:07", "app: new")
		turn()
		// It is gone, for more than a turn, then there is one again.
		e.docker.stops(idOf("a1"), noon.Add(9*time.Second), 0)
		e.docker.logs.set(idOf("a1"), func(l *fakeLog) { l.gone = true })
		absent := "absent nothing runs"
		if path == alone {
			absent = "absent shop-app-1 nothing runs"
		}
		turn(absent)
		turn(absent)
		e.docker.joins(docker.Container{ID: idOf("a2"), Name: "shop-app-1", Stack: "shop", Service: "app", State: "running"}, noon.Add(10*time.Second))
		turn("replaced shop-app-1 12:00:10")
		e.docker.logs.writes(idOf("a2"), noon.Add(11*time.Second), "newer")
		turn("app: newer")
	}
}

// A container that was made and has not started is new for the view until it does.
func TestAServiceWithoutAContainerWaitsForOne(t *testing.T) {
	t.Parallel()
	e, owner := shopEnv(t, time.Minute)
	followed(t, e)
	live := owner.live("/api/stacks/shop/services/cron/logs/live", "")
	live.shows("absent nothing runs")
	e.docker.joins(docker.Container{ID: idOf("c0"), Name: "shop-cron-1", Stack: "shop", Service: "cron", State: "running"}, noon)
	live.shows("started shop-cron-1 12:00:00")
	e.docker.logs.writes(idOf("c0"), noon.Add(time.Second), "at work")
	live.shows("cron: at work")

	e.docker.logs.set(idOf(shopApp), func(l *fakeLog) { l.created = true })
	live = owner.live("/api/stacks/shop/services/app/logs/live", "")
	live.shows("stopped shop-app-1 nothing runs")
	e.docker.starts(idOf(shopApp), noon.Add(time.Second))
	live.shows("started shop-app-1 12:00:01")
}

func TestAContainerAddedToAStackJoinsItsView(t *testing.T) {
	t.Parallel()
	e, owner := shopEnv(t, time.Minute)
	followed(t, e)
	e.docker.logs.writes(idOf(shopApp), noon, "one")
	live, worker := owner.live(shopLog, ""), owner.live(workerLog, "")
	live.shows("app: one")
	e.docker.logs.waitFollowed(6)
	add := func(start, name, stack, service string, at time.Duration) {
		e.docker.logs.writes(idOf(start), noon.Add(at), "from "+name)
		e.docker.joins(docker.Container{ID: idOf(start), Name: name, Stack: stack, Service: service, State: "running"}, noon.Add(at))
	}
	add("9a", "other-app-2", "other", "app", time.Second)
	add("c0", "shop-cron-1", "shop", "cron", 2*time.Second)
	live.shows("started shop-cron-1 12:00:02", "cron: from shop-cron-1")
	add("b3", "shop-worker-3", "shop", "worker", 3*time.Second)
	live.shows("started shop-worker-3 12:00:03", "worker: from shop-worker-3")
	worker.shows("started shop-worker-3 12:00:03", "worker: from shop-worker-3")
	// The first containers are still read.
	e.docker.logs.writes(idOf(shopApp), noon.Add(4*time.Second), "two")
	live.shows("app: two")
}

// The right to read is asked for a container that joins: the turn ends, with nothing
// of it, and the next one is refused.
func TestAReplacementThatMayNotBeReadIsRefused(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"/api/containers/shop-app-1/logs/live", "/api/stacks/shop/services/app/logs/live", shopLog} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			e, _ := shopEnv(t, time.Minute)
			followed(t, e)
			e.setAutheliaProtection(true)
			e.addUser("bob", store.GroupAdmins)
			bob, owner := e.autheliaClient("bob"), e.autheliaClient(testUser)
			e.docker.logs.writes(idOf(shopApp), noon, "one")
			views := []*liveAnswer{bob.live(path, ""), owner.live(path, "")}
			for _, live := range views {
				live.shows("app: one")
			}
			e.docker.logs.writes(idOf("f4"), noon.Add(time.Second), "secret")
			e.docker.stops(idOf(shopApp), noon.Add(time.Second), 0)
			e.docker.logs.set(idOf(shopApp), func(l *fakeLog) { l.gone = true })
			e.docker.joins(docker.Container{ID: idOf("f4"), Name: "shop-app-1", Stack: "shop", Service: "app", State: "running", Helper: true}, noon.Add(time.Second))
			got := views[0].whole()
			if len(got) != 2 || !strings.HasPrefix(got[0], "stopped shop-app-1") || got[1] != "end" {
				t.Errorf("then %q", got)
			}
			if r := bob.do("GET", path, nil); !refused(r) || strings.Contains(string(r.Raw), "secret") {
				t.Errorf("the next turn: %d %s", r.Status, r.Raw)
			}
			if got, _ := views[1].next(); got.Event != "marker" {
				t.Errorf("%+v", got)
			}
			views[1].shows("replaced shop-app-1 12:00:01", "app: secret")
		})
	}
}

// A container that Docker removes as it stops leaves its exit code to the event.
func TestTheEndOfAContainerThatIsRemovedAtOnce(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, 500*time.Millisecond)
	followed(t, e)
	e.docker.logs.writes(id, noon, "one")
	live := owner.live(webLog, "")
	live.shows("web: one")
	e.docker.logs.waitFollowed(1)
	e.docker.logs.set(id, func(l *fakeLog) { l.gone, l.ended = true, noon.Add(time.Second) })
	e.docker.logs.waitFollowed(0)
	e.docker.stops(id, noon.Add(time.Second), 137)
	live.shows("stopped web-1 12:00:01 code 137 nothing runs", "end")
	owner.live(webLog, live.position).shows("absent web-1 nothing runs", "end")
	// Someone who opens it now has a wrong address.
	if r := owner.do("GET", webLog, nil); r.Status != 404 {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
}

// A log that cannot be read has its markers too, once.
func TestAContainerWithoutAReadableLogRestarts(t *testing.T) {
	t.Parallel()
	e, owner := shopEnv(t, 500*time.Millisecond)
	followed(t, e)
	e.docker.logs.set(idOf(shopDB), func(l *fakeLog) { l.unreadable, l.started = true, noon })
	e.docker.logs.writes(idOf(shopApp), noon, "one")
	live := owner.live(shopLog, "")
	live.shows("app: one", "unreadable shop-db-1")
	e.docker.logs.waitFollowed(3)
	e.docker.stops(idOf(shopDB), noon.Add(time.Second), 1)
	live.shows("stopped shop-db-1 12:00:01 code 1")
	e.docker.starts(idOf(shopDB), noon.Add(2*time.Second))
	live.shows("started shop-db-1 12:00:02", "unreadable shop-db-1", "end")
	owner.live(shopLog, live.position).shows("unreadable shop-db-1", "end")
}

// The view waits for Docker, which starts the container again by itself.
func TestAContainerThatDockerStartsAgainIsNotOver(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, 500*time.Millisecond)
	followed(t, e)
	e.docker.logs.writes(id, noon, "one")
	live := owner.live(webLog, "")
	live.shows("web: one")
	e.docker.logs.waitFollowed(1)
	e.docker.logs.set(id, func(l *fakeLog) { l.restarting = true })
	e.docker.stops(id, noon.Add(time.Second), 3)
	live.shows("stopped web-1 12:00:01 code 3", "end")
	owner.live(webLog, live.position).shows("stopped web-1 12:00:01 code 3", "end")
}

// Neither an Update nor a deployment keeps the logs from being read: they open, and
// go on with the new container.
func TestTheLogsDuringAnUpdate(t *testing.T) {
	t.Parallel()
	s := newServiceEnv(t, "app ")
	followed(t, s.env)
	s.srv.liveTurn = time.Minute
	s.newer("app", staysUp)
	const path = "/api/stacks/blog/logs/live"
	former := s.engine.containerOf("blog", "app")
	s.docker.logs.writes(former, noon, "old")
	before := s.admin.live(path, "")
	before.shows("app: old")
	s.docker.logs.waitFollowed(1)
	reached, goOn := make(chan string, 2), make(chan struct{})
	s.engine.onDownload = func() { reached <- "download"; <-goOn }
	s.engine.onReplace = func() { reached <- "replacement"; <-goOn }
	mustAccepted(t, s.admin, "/api/stacks/blog/update")
	for _, step := range []string{"download", "replacement"} {
		if got := <-reached; got != step {
			t.Fatalf("%s before the %s", got, step)
		}
		during := s.admin.live(path, "")
		during.shows("app: old")
		during.leave()
		if step == "replacement" {
			s.docker.logs.waitFollowed(1)
			s.docker.logs.set(former, func(l *fakeLog) { l.ended = noon.Add(time.Second) })
		}
		goOn <- struct{}{}
	}
	s.srv.Wait()
	now := s.engine.containerOf("blog", "app")
	s.docker.logs.writes(now, noon.Add(3*time.Second), "new")
	of := docker.Event{Name: "blog-app-1", Stack: "blog", Service: "app"}
	die, start := of, of
	die.ID, die.Action, die.At, die.ExitCode = former, docker.EventDie, s.engine.clock.Now().Add(time.Hour), 143
	start.ID, start.Action, start.At = now, docker.EventStart, die.At
	s.docker.events.adds(die, start)
	for _, want := range []string{"stopped blog-app-1 ", "replaced blog-app-1 ", "app: new"} {
		e, _ := before.next()
		if got := inShort(t, e); len(got) != 1 || !strings.HasPrefix(got[0], want) {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
