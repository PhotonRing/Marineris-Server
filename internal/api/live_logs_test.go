package api

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/livelogs"
	"github.com/photonring/marineris-server/internal/store"
)

const webLog = "/api/containers/web-1/logs/live"

// noon is when the containers of these tests begin to write.
var noon = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

// liveEnv is a server with a container web-1, whose ID is returned, and turns of
// the length given.
func liveEnv(t *testing.T, turn time.Duration) (e *env, owner *client, id string) {
	t.Helper()
	e = newEnv(t)
	owner, _ = e.completeSetup()
	e.srv.liveTurn = turn
	id = strings.Repeat("ab", 32)
	e.docker.system = []docker.Container{{ID: id, Name: "web-1", Service: "web", State: "running"}}
	return e, owner, id
}

func TestALiveLogShowsTheLastLinesThenTheNewOnes(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	var all []string
	for i := range 600 {
		all = append(all, fmt.Sprint("line ", i))
		e.docker.logs.writes(id, noon.Add(time.Duration(i)), all[i])
	}
	live := owner.live(webLog, "")
	if got := live.texts(500); !slices.Equal(got, all[100:]) {
		t.Errorf("the last 500 lines begin with %q and end with %q", got[0], got[len(got)-1])
	}
	e.docker.logs.writes(id, noon.Add(time.Second), "stderr: it <b>fails</b>")
	event, _ := live.next()
	want := livelogs.Line{Container: "web-1", Service: "web", At: noon.Add(time.Second), Output: "stderr", Text: "it <b>fails</b>"}
	if got := event.lines(t); event.Event != "lines" || len(got) != 1 || got[0] != want {
		t.Errorf("a new line: %+v", event)
	}
	if got := owner.live(webLog+"?lines=5000", "").texts(601); got[0] != "line 0" {
		t.Errorf("5,000 lines begin with %q", got[0])
	}
	for _, lines := range []string{"0", "5001", "-1", "many"} {
		if r := owner.do("GET", webLog+"?lines="+lines, nil); r.Status != 400 {
			t.Errorf("%s lines: %d %s", lines, r.Status, r.Raw)
		}
	}
}

// What the browser and the server say to each other: the events, and the position.
func TestTheEventsOfALiveLog(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, 500*time.Millisecond)
	at := noon.Add(123456789)
	e.docker.logs.writes(id, at, "one")
	e.docker.logs.writes(id, at, "two")
	live := owner.live(webLog, "")
	position := fmt.Sprintf("abababababab:%d:2", at.UnixNano())
	for _, want := range []liveEvent{
		{position, "lines", `[{"container":"web-1","service":"web","at":"2026-12-30T12:00:00.123456789Z","output":"stdout","text":"one"},` +
			`{"container":"web-1","service":"web","at":"2026-12-30T12:00:00.123456789Z","output":"stdout","text":"two"}]`},
		{position, "end", `{}`},
	} {
		if got, ok := live.next(); !ok || got != want {
			t.Errorf("%v %+v, want %+v", ok, got, want)
		}
	}
	if _, ok := live.next(); ok {
		t.Error("the answer goes on after its end")
	}
}

func TestATurnGoesOnFromWhereTheLastOneEnded(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, 300*time.Millisecond)
	e.docker.logs.writes(id, noon, "one")
	e.docker.logs.writes(id, noon.Add(1), "two")
	e.docker.logs.writes(id, noon.Add(1), "stderr: three") // at the very same time
	first := owner.live(webLog, "")
	first.texts(3)
	if kinds := first.rest(); !slices.Equal(kinds, []string{"end"}) {
		t.Errorf("then %q", kinds)
	}
	e.docker.logs.waitFollowed(0)
	e.docker.logs.writes(id, noon.Add(1), "four")
	e.docker.logs.writes(id, noon.Add(2), "five")
	second := owner.live(webLog, first.position)
	if got := second.texts(2); !slices.Equal(got, []string{"four", "five"}) {
		t.Errorf("the next turn begins with %q", got)
	}
	second.rest()
	if third := owner.live(webLog, second.position); len(third.texts(0)) != 0 || !slices.Equal(third.rest(), []string{"lines", "end"}) || third.position != second.position {
		t.Errorf("a turn without a new line ends at %q, after %q", third.position, second.position)
	}
	// What is no position is that of a new view.
	for _, position := range []string{"x", "abababababab:1", "abababababab:-5:1", "abababababab:5:-1", ":5:1", "cdcdcdcdcdcd:5:1", strings.Repeat("ab:5:1,", 300)} {
		if got := owner.live(webLog, position).texts(5); got[0] != "one" {
			t.Errorf("from %.20q: %q", position, got)
		}
	}
}

func TestAnEmptyLogIsSaidAtOnce(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	live := owner.live(webLog, "")
	if got, _ := live.next(); got != (liveEvent{"", "lines", "[]"}) {
		t.Errorf("%+v", got)
	}
	e.docker.logs.writes(id, noon, "at last")
	if got := live.texts(1); got[0] != "at last" {
		t.Errorf("%q", got)
	}
}

func TestALogThatCannotBeReadIsNoError(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, 300*time.Millisecond)
	e.docker.logs.set(id, func(l *fakeLog) { l.unreadable = true })
	live := owner.live(webLog, "")
	if got, _ := live.next(); got != (liveEvent{"", "marker", `{"what":"unreadable","container":"web-1","service":"web"}`}) {
		t.Errorf("%+v", got)
	}
	if kinds := live.rest(); !slices.Equal(kinds, []string{"end"}) {
		t.Errorf("then %q", kinds)
	}
}

func TestTheLogOfAStoppedContainer(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, 300*time.Millisecond)
	e.docker.logs.writes(id, noon, "last words")
	e.docker.logs.set(id, func(l *fakeLog) { l.ended, l.code = noon.Add(time.Second), 137 })
	live := owner.live(webLog, "")
	live.texts(1)
	stopped := `{"what":"stopped","container":"web-1","service":"web","at":"2026-12-30T12:00:01Z","exit_code":137}`
	if got, _ := live.next(); got.Event != "marker" || got.Data != stopped {
		t.Errorf("%+v", got)
	}
	live.rest()
	// The next turn says it again, and no line.
	again := owner.live(webLog, live.position)
	if got, _ := again.next(); got.Data != "[]" {
		t.Errorf("%+v", got)
	}
	if got, _ := again.next(); got.Data != stopped {
		t.Errorf("%+v", got)
	}
}

// With a terminal there is one output, also for what looks like the start of a frame.
func TestTheLogOfAContainerWithATerminal(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	e.docker.logs.set(id, func(l *fakeLog) { l.terminal = true })
	e.docker.logs.writes(id, noon, "stderr: a problem")
	e.docker.logs.writes(id, noon.Add(1), "\x02\x00\x00\x00\x00\x00\x00\x05like a frame")
	event, _ := owner.live(webLog, "").next()
	got := event.lines(t)
	if len(got) != 2 || got[0].Text != "a problem" || got[0].Output != "stdout" || got[1].Text != "like a frame" || got[1].Output != "stdout" {
		t.Errorf("%+v", got)
	}
}

// A container writes what it wants: only text comes out, on one line of the stream.
func TestWhatAContainerWritesIsText(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	wrote := map[string]string{
		"<script>alert(1)</script>":           "<script>alert(1)</script>",
		"\x1b[31mred\x1b[0m\x1b]0;title\x07!": "red!",
		"\x1b]0;without an end":               "0;without an end",
		"cut\x1b[3":                           "cut",
		"\xff\xfe\x00not text":                "\ufffdnot text",
		"a\r\revent: end\u2028data: {}":       "aevent: enddata: {}",
	}
	var texts, want []string
	for text := range wrote {
		texts = append(texts, text)
	}
	slices.Sort(texts)
	for i, text := range texts {
		e.docker.logs.writes(id, noon.Add(time.Duration(i)), text)
		want = append(want, wrote[text])
	}
	if got := owner.live(webLog, "").texts(len(want)); !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestALongLineIsCut(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, 500*time.Millisecond)
	long := strings.Repeat("a", dockerPiece)
	e.docker.logs.writes(id, noon, long+long+"the end")
	e.docker.logs.writes(id, noon.Add(1), "after")
	live := owner.live(webLog, "")
	event, _ := live.next()
	got := event.lines(t)
	if len(got) != 2 || got[0].Text != long || !got[0].Cut || got[1].Text != "after" || got[1].Cut {
		t.Errorf("%d lines", len(got))
	}
	live.rest()
	e.docker.logs.writes(id, noon.Add(2), "later")
	if got := owner.live(webLog, live.position).texts(1); got[0] != "later" {
		t.Errorf("%.20q", got[0])
	}
}

func TestALiveLogEndsWithMarineris(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Hour)
	e.docker.logs.writes(id, noon, "one")
	views := []*liveAnswer{owner.live(webLog, ""), owner.live(webLog, "")}
	for _, live := range views {
		live.texts(1)
	}
	e.srv.EndLiveViews()
	for _, live := range views {
		if kinds := live.rest(); len(kinds) != 0 { // nor "end": it is not to be asked again at once
			t.Errorf("then %q", kinds)
		}
	}
	e.docker.logs.waitFollowed(0)
}

func TestALogIsNoLongerFollowedOnceTheBrowserHasLeft(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Hour)
	e.docker.logs.writes(id, noon, "one")
	live := owner.live(webLog, "")
	live.texts(1)
	e.docker.logs.waitFollowed(1)
	live.leave()
	e.docker.logs.waitFollowed(0)
}

// A stream from Docker that breaks is not the end of a turn.
func TestALiveLogIsCutWhenDockerIs(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Hour)
	e.docker.logs.writes(id, noon, "one")
	live := owner.live(webLog, "")
	live.texts(1)
	e.docker.logs.set(id, func(l *fakeLog) { l.broken = true })
	if kinds := live.rest(); len(kinds) != 0 {
		t.Errorf("then %q", kinds)
	}
}

// The logs of Caddy, of Authelia and of the helper that validates a configuration
// are read live by those who may see the Overrides, whatever the container is
// called by. A refusal is audited, a reading is not.
func TestWhoMayReadTheLiveLogsOfCaddyAndAuthelia(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.completeSetup()
	e.setAutheliaProtection(true)
	e.addUser("bob", store.GroupAdmins)
	e.addUser("erin", store.GroupAdmins, store.GroupProxyAdmins)
	e.addUser("carol")
	id := func(c string) string { return strings.Repeat(c, 64) }
	e.docker.system = []docker.Container{
		{ID: id("1"), Name: "marineris-caddy", Service: "caddy", System: true},
		{ID: id("2"), Name: "0123456789ab_marineris-authelia", Service: "authelia", System: true},
		{ID: id("3"), Name: "marineris-authelia"},
		{ID: id("4"), Name: "eager_curie", Helper: true},
		{ID: id("5"), Name: "marineris", Service: "marineris", System: true},
		{ID: id("6"), Name: "blog-caddy-1", Service: "caddy", Stack: "blog"},
	}
	for _, c := range e.docker.system {
		e.docker.logs.writes(c.ID, noon, "written by "+c.ID)
	}
	secret := map[string]bool{"1": true, "2": true, "3": true, "4": true}
	refusals := 0
	for _, user := range []string{testUser, "erin", "bob"} {
		c := e.autheliaClient(user)
		for _, ct := range e.docker.system {
			for _, ref := range []string{ct.Name, ct.ID, ct.ID[:12], ct.ID[:1]} {
				path := "/api/containers/" + ref + "/logs/live"
				if user != "bob" || !secret[ct.ID[:1]] {
					if got := c.live(path, "").texts(1); got[0] != "written by "+ct.ID {
						t.Errorf("%s reads %s: %q", user, ref, got)
					}
					continue
				}
				refusals++
				if r := c.do("GET", path, nil); !refused(r) || !strings.Contains(string(r.Raw), "may quote an Override") || strings.Contains(string(r.Raw), "written by") {
					t.Errorf("%s reads %s: %d %s", user, ref, r.Status, r.Raw)
				}
			}
		}
	}
	if r := e.autheliaClient("carol").do("GET", "/api/containers/marineris/logs/live", nil); !refused(r) {
		t.Errorf("another User: %d %s", r.Status, r.Raw)
	}
	entries, err := e.store.ListAudit(context.Background(), 200)
	if err != nil {
		t.Fatal(err)
	}
	audited := 0
	for _, a := range entries {
		if strings.Contains(a.Action+a.Target, "logs") {
			audited++
			if a.Action != "not_allowed" || a.Target != "GET /api/containers/{id}/logs/live" || a.Success || a.Actor == testUser || a.Actor == "erin" {
				t.Errorf("audited: %+v", a)
			}
		}
	}
	if audited != refusals+1 { // and the other User
		t.Errorf("%d entries for %d refusals", audited, refusals+1)
	}
}

func TestTheLiveLogOfAContainerThatIsNotThere(t *testing.T) {
	t.Parallel()
	_, owner, _ := liveEnv(t, time.Minute)
	r := owner.do("GET", "/api/containers/engine-99/logs/live", nil)
	if r.Status != 404 || r.Body["error"] != "there is no container with this name" {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
	if r := owner.do("GET", "/api/containers/..%2Fx/logs/live", nil); r.Status != 400 {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
}
