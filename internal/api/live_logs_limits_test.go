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

// tally reads a view until a line with this text: how many lines came, and how many
// were skipped. The number at the end of each line has to follow, but for a skip.
func (a *liveAnswer) tally(last string) (sent, skipped, groups int) {
	a.t.Helper()
	next, hole := -1, 0
	for {
		e, ok := a.next()
		switch {
		case !ok:
			a.t.Fatalf("the view ended before %q", last)
		case e.Event == livelogs.KindSkipped:
			var data struct{ Lines *int }
			if err := json.Unmarshal([]byte(e.Data), &data); err != nil || data.Lines == nil {
				a.t.Fatalf("skipped %s", e.Data)
			}
			hole = *data.Lines
			skipped += hole
		case e.Event == livelogs.KindLines:
			groups++
			for _, one := range e.lines(a.t) {
				var n int
				if _, err := fmt.Sscanf(one.Text, "line %d", &n); err != nil {
					a.t.Fatal(err)
				}
				if next >= 0 && n != next+hole {
					a.t.Fatalf("line %d after line %d and %d skipped", n, next-1, hole)
				}
				next, hole = n+1, 0
				sent++
				if one.Text == last {
					return sent, skipped, groups
				}
			}
		}
	}
}

// Past a rate, lines are skipped and counted: with those sent, they are all that was
// written, and the newest are there.
func TestATalkativeContainerIsSkippedAndCounted(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	e.docker.logs.writes(id, noon, "line 0")
	live := owner.live(webLog, "")
	live.texts(1)
	e.docker.logs.waitFollowed(1)
	const written = 60_000
	e.docker.logs.set(id, func(l *fakeLog) {
		for i := 1; i <= written; i++ {
			l.pieces = append(l.pieces, docker.LogLine{At: noon.Add(time.Duration(i)), Text: fmt.Append(nil, "line ", i)})
		}
	})
	began := time.Now()
	sent, skipped, groups := live.tally(fmt.Sprint("line ", written))
	if sent+skipped != written || skipped == 0 {
		t.Errorf("%d sent and %d skipped of %d", sent, skipped, written)
	}
	if took := time.Since(began); groups < 5 || took > 5*time.Second {
		t.Errorf("%d groups in %v", groups, took)
	}
	// What comes next is not skipped.
	e.docker.logs.writes(id, noon.Add(time.Hour), "quiet again")
	if got := live.texts(1); got[0] != "quiet again" {
		t.Errorf("%q", got)
	}
}

// The rate is 1,000 lines a second: what a burst may add to it is used up by whoever
// goes on writing more, even less than twice as much.
func TestTheRateHoldsForWhoeverGoesOnWriting(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	live := owner.live(webLog, "")
	live.next()
	const each, lasts = 1900, 8 * time.Second
	written, began := 0, time.Now()
	for past := time.Duration(0); past < lasts; past = time.Since(began) {
		for ; written < int(past.Seconds()*each); written++ {
			e.docker.logs.writes(id, noon.Add(time.Duration(written+1)), fmt.Sprint("line ", written+1))
		}
		time.Sleep(50 * time.Millisecond)
	}
	sent, skipped, _ := live.tally(fmt.Sprint("line ", written))
	if sent+skipped != written || skipped < 1000 {
		t.Errorf("%d sent and %d skipped of %d", sent, skipped, written)
	}
}

// A burst, such as an app that starts, goes through whole.
func TestABurstIsNotSkipped(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	live := owner.live(webLog, "")
	live.next()
	e.docker.logs.waitFollowed(1)
	e.docker.logs.set(id, func(l *fakeLog) {
		for i := range 4000 {
			l.pieces = append(l.pieces, docker.LogLine{At: noon.Add(time.Duration(i)), Text: fmt.Append(nil, "line ", i)})
		}
	})
	if sent, skipped, _ := live.tally("line 3999"); sent != 4000 || skipped != 0 {
		t.Errorf("%d sent, %d skipped", sent, skipped)
	}
}

// One that writes without end does not push out what the others say.
func TestATalkativeContainerDoesNotHideTheOthers(t *testing.T) {
	t.Parallel()
	e, owner := shopEnv(t, time.Minute)
	live := owner.live(shopLog, "")
	live.next()
	e.docker.logs.waitFollowed(4)
	e.docker.logs.writes(idOf(shopDB), noon, "the disk is full")
	e.docker.logs.set(idOf(shopApp), func(l *fakeLog) {
		for i := range 30_000 {
			l.pieces = append(l.pieces, docker.LogLine{At: noon.Add(time.Duration(i + 1)), Text: []byte("request")})
		}
		l.pieces = append(l.pieces, docker.LogLine{At: noon.Add(time.Hour), Text: []byte("last")})
	})
	var said []string
	for !slices.Contains(said, "last") {
		e, ok := live.next()
		if !ok {
			t.Fatal("the view ended")
		}
		if e.Event == "lines" {
			for _, one := range e.lines(t) {
				said = append(said, one.Text)
			}
		}
	}
	if !slices.Contains(said, "the disk is full") {
		t.Errorf("not among %d lines", len(said))
	}
}

// A browser that does not read holds nothing back: the log is read to its end
// meanwhile. Once it reads again, it has the newest lines, and the count of the rest.
func TestASlowBrowserHoldsNothingBack(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	e.docker.logs.writes(id, noon, "line 0")
	res, leave := owner.open(webLog, "")
	defer leave()
	e.docker.logs.waitFollowed(1)
	long := " " + strings.Repeat("x", 4000)
	const rounds, each = 30, 1000 // 120 MB: far more than a connection holds
	for round := range rounds {
		e.docker.logs.set(id, func(l *fakeLog) {
			for i := range each {
				n := round*each + i + 1
				l.pieces = append(l.pieces, docker.LogLine{At: noon.Add(time.Duration(n)), Text: fmt.Append(nil, "line ", n, long)})
			}
		})
		e.docker.logs.waitTaken(id)
	}
	sent, skipped, _ := owner.answer(res, leave).tally(fmt.Sprint("line ", rounds*each, long))
	if sent+skipped != rounds*each+1 || skipped == 0 {
		t.Errorf("%d sent and %d skipped", sent, skipped)
	}
}

// The first lines are bounded in bytes: the oldest go, and the view says how many.
func TestTheFirstLinesAreBoundedInBytes(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	long := strings.Repeat("x", 10_000)
	for i := range 700 {
		e.docker.logs.writes(id, noon.Add(time.Duration(i)), fmt.Sprint("line ", i, " ", long))
	}
	live := owner.live(webLog, "")
	first, _ := live.next()
	if first.Event != "skipped" || first.Data != `{"lines":291}` { // 2 MiB hold 209 of the 500
		t.Errorf("%s %.80s", first.Event, first.Data)
	}
	if got := live.texts(209); !strings.HasPrefix(got[0], "line 491 ") || !strings.HasPrefix(got[208], "line 699 ") {
		t.Errorf("from %.10q to %.10q", got[0], got[208])
	}
	// Cut in the middle, the view goes on: nothing is missing but what was said.
	again := owner.live(webLog, first.ID)
	if got := again.texts(209); !strings.HasPrefix(got[0], "line 491 ") {
		t.Errorf("then from %.10q", got[0])
	}
}

// An empty log is a place without a line: after more than Docker is asked for,
// nobody knows how many are missing.
func TestAHoleAfterAnEmptyLogIsSaid(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	first := owner.live(webLog, "")
	first.next()
	first.leave()
	for i := range livelogs.MostLines {
		e.docker.logs.writes(id, noon.Add(time.Duration(i)), fmt.Sprint("line ", i))
	}
	if got := owner.live(webLog, first.position).texts(livelogs.MostLines); got[0] != "line 0" {
		t.Errorf("all of them: from %q", got[0])
	}
	e.docker.logs.writes(id, noon.Add(time.Hour), "one more")
	live := owner.live(webLog, first.position)
	if got, _ := live.next(); got.Event != "skipped" || got.Data != `{"lines":null}` {
		t.Errorf("%s %.80s", got.Event, got.Data)
	}
	if got := live.texts(livelogs.MostLines); got[0] != "line 1" {
		t.Errorf("from %q", got[0])
	}
}

// limited is a server with the real limits, but for the time a view waits.
func limited(e *env) {
	e.srv.liveLogs.Limits = livelogs.DefaultLimits
	e.srv.liveLogs.Limits.Wait = 300 * time.Millisecond
}

func refusedAsTooMany(t *testing.T, r resp, words string) {
	t.Helper()
	if r.Status != 429 || r.Body["code"] != "too_many" || !strings.Contains(fmt.Sprint(r.Body["error"]), words) || !strings.Contains(fmt.Sprint(r.Body["error"]), "close a tab") {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
}

func TestAUserHasTenLiveViews(t *testing.T) {
	t.Parallel()
	e, _, id := liveEnv(t, time.Minute)
	limited(e)
	e.setAutheliaProtection(true)
	e.addUser("bob", store.GroupAdmins)
	owner, bob := e.autheliaClient(testUser), e.autheliaClient("bob")
	e.docker.logs.writes(id, noon, "one")
	var views []*liveAnswer
	for range 10 {
		views = append(views, owner.live(webLog, ""))
		views[len(views)-1].texts(1)
	}
	refusedAsTooMany(t, owner.do("GET", webLog, nil), "10 live logs")
	if got := bob.live(webLog, "").texts(1); got[0] != "one" { // each has their own
		t.Errorf("%q", got)
	}
	// Whoever closes a tab, or hides it, has room at once.
	views[3].leave()
	owner.live(webLog, "").texts(1)
	refusedAsTooMany(t, owner.do("GET", webLog, nil), "10 live logs")
	entries, err := e.store.ListAudit(t.Context(), 200)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range entries {
		if strings.Contains(a.Action+a.Target, "logs") {
			t.Errorf("audited: %+v", a)
		}
	}
}

// Between two turns, nobody takes the place of a view.
func TestAViewKeepsItsPlaceBetweenTwoTurns(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, 300*time.Millisecond)
	limited(e)
	e.srv.liveLogs.Limits.Views = 1
	e.srv.liveLogs.Limits.Keep = time.Second
	e.docker.logs.writes(id, noon, "one")
	position := ""
	for range 3 {
		live := owner.live(webLog, position)
		if kinds := live.rest(); kinds[len(kinds)-1] != "end" {
			t.Fatalf("%q", kinds)
		}
		position = live.position
		refusedAsTooMany(t, owner.do("GET", "/api/containers/web-1/logs/live?lines=1", nil), "1 live logs")
	}
	// It did not come back: its seat is given up.
	time.Sleep(time.Second)
	owner.live(webLog, "").texts(1)
}

// crowd is a server with a stack of so many containers, one by service, and web-1.
func crowd(t *testing.T, turn time.Duration, containers int) (*env, *client) {
	t.Helper()
	e, owner := shopEnv(t, turn)
	limited(e)
	e.docker.system = []docker.Container{{ID: idOf("ab"), Name: "web-1", State: "running"}}
	for i := range containers {
		c := docker.Container{ID: fmt.Sprintf("%012d", i) + strings.Repeat("0", 52), Name: fmt.Sprintf("shop-app-%d", i), Stack: "shop", Service: "app", State: "running"}
		if i >= 60 {
			c.Service = "worker"
		}
		e.docker.system = append(e.docker.system, c)
		e.docker.logs.writes(c.ID, noon.Add(time.Duration(i)), c.Name)
	}
	return e, owner
}

func TestAHundredContainersAreFollowedOnTheServer(t *testing.T) {
	t.Parallel()
	e, owner := crowd(t, time.Minute, 100)
	whole := owner.live(shopLog, "")
	whole.texts(100)
	refusedAsTooMany(t, owner.do("GET", webLog, nil), "100 containers")
	whole.leave()
	e.docker.logs.waitFollowed(0)
	// A view that does not fit whole is refused whole.
	owner.live(webLog, "").next()
	owner.live(workerLog, "").texts(40)
	refusedAsTooMany(t, owner.do("GET", "/api/stacks/shop/services/app/logs/live", nil), "100 containers")

	_, owner = crowd(t, time.Minute, 101)
	if r := owner.do("GET", shopLog, nil); r.Status != 429 || !strings.Contains(string(r.Raw), "this view has 101 containers") {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
}

// A container that comes to a view past the limit is said, and the others stay.
func TestAContainerThatJoinsPastTheLimitIsSaid(t *testing.T) {
	t.Parallel()
	e, owner := crowd(t, 300*time.Millisecond, 100)
	first := owner.live(shopLog, "")
	first.rest()
	added := docker.Container{ID: idOf("db"), Name: "shop-db-1", Stack: "shop", Service: "db", State: "running"}
	e.docker.system = append([]docker.Container{added}, e.docker.system...)
	e.docker.logs.writes(added.ID, noon.Add(time.Hour), "not shown")
	e.docker.logs.writes(e.docker.system[len(e.docker.system)-1].ID, noon.Add(time.Hour), "shown")
	second := owner.live(shopLog, first.position)
	if got := second.texts(1); got[0] != "shown" {
		t.Errorf("%q", got)
	}
	if got, _ := second.next(); got.Data != `{"what":"left_out","container":"shop-db-1","service":"db"}` {
		t.Errorf("%s %s", got.Event, got.Data)
	}
	second.rest()
	// Once there is room, it comes with all it wrote.
	e.docker.system = slices.Delete(e.docker.system, 1, 5)
	if got := owner.live(shopLog, second.position).texts(1); got[0] != "not shown" {
		t.Errorf("%q", got)
	}
}

// During a turn too: one more is said, and one that takes the place of another has its
// room.
func TestAtTheLimitOnlyAReplacementJoins(t *testing.T) {
	t.Parallel()
	e, owner := crowd(t, time.Minute, 100)
	followed(t, e)
	live := owner.live(shopLog, "")
	live.texts(100)
	e.docker.logs.waitFollowed(100)
	e.docker.joins(docker.Container{ID: idOf("db"), Name: "shop-db-1", Stack: "shop", Service: "db", State: "running"}, noon.Add(time.Hour))
	if got, _ := live.next(); got.Data != `{"what":"left_out","container":"shop-db-1","service":"db"}` {
		t.Errorf("%s %s", got.Event, got.Data)
	}
	first := e.docker.system[1]
	e.docker.replaces(first.ID, idOf("ad"), noon.Add(2*time.Hour))
	e.docker.logs.writes(idOf("ad"), noon.Add(3*time.Hour), "the new one")
	for _, want := range []string{"stopped", "replaced"} {
		if got, _ := live.next(); !strings.Contains(got.Data, `{"what":"`+want+`","container":"`+first.Name+`"`) {
			t.Errorf("%s: %s %s", want, got.Event, got.Data)
		}
	}
	if got := live.texts(1); got[0] != "the new one" {
		t.Errorf("%q", got)
	}
}

// Each view goes on every minute, and Docker reads all that it is asked for: a hundred
// containers that write a lot would keep it busy for seconds, and the lines come late.
func TestATurnThatGoesOnReadsLittleAgain(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	n := 0
	writes := func(more int) {
		e.docker.logs.set(id, func(l *fakeLog) {
			for range more {
				l.pieces = append(l.pieces, docker.LogLine{At: noon.Add(time.Duration(n)), Text: fmt.Append(nil, "line ", n)})
				n++
			}
		})
	}
	cost := func(during func()) int {
		e.docker.logs.mu.Lock()
		before := e.docker.logs.read
		e.docker.logs.mu.Unlock()
		during()
		e.docker.logs.mu.Lock()
		defer e.docker.logs.mu.Unlock()
		return e.docker.logs.read - before
	}
	writes(6000)
	live := owner.live(webLog, "")
	live.texts(500)
	position := live.position
	e.docker.logs.waitFollowed(1) // or what it reads is counted below
	live.leave()
	e.docker.logs.waitFollowed(0)
	// What was written since is all there, the little and the much.
	for _, more := range []int{0, 300, 3000} {
		from := n
		writes(more)
		read := cost(func() {
			live = owner.live(webLog, position)
			got := live.texts(more)
			if more > 0 && (got[0] != fmt.Sprint("line ", from) || got[more-1] != fmt.Sprint("line ", n-1)) {
				t.Errorf("%d lines later: from %q to %q", more, got[0], got[more-1])
			}
			e.docker.logs.waitFollowed(1)
		})
		if more <= 300 && read > 2500 {
			t.Errorf("%d lines later: Docker reads %d", more, read)
		}
		if more > 0 {
			position = live.position
		}
		live.leave()
		e.docker.logs.waitFollowed(0)
	}
	// Past the most that a view may show, it says that lines are missing.
	writes(6000)
	if e, _ := owner.live(webLog, position).next(); e.Event != "skipped" || e.Data != `{"lines":null}` {
		t.Errorf("a long time later: %+v", e)
	}
}
