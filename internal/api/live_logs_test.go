package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"reflect"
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
	if got := event.lines(t); event.Event != "lines" || len(got) != 1 || !reflect.DeepEqual(got[0], want) {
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
	for _, position := range []string{"x", "abababababab:1", "abababababab:-5:1", "abababababab:5:-1", "abababababab:5:0", "abababababab:0:1", "abababababab:5:5001",
		"abababababab:99999999999999999999:1", "abababababab:5:99999999999999999999", ":5:1", "cdcdcdcdcdcd:5:1", strings.Repeat("ab:5:1,", 300)} {
		if got := owner.live(webLog, position).texts(5); got[0] != "one" {
			t.Errorf("from %.20q: %q", position, got)
		}
	}
}

// The two outputs of a container cross by microseconds: Docker keeps and gives their
// lines in the order it got them, which is not always that of their times. Recorded
// on Docker 29.10 (json-file and local): "since" gives the first line of that time
// or later, then every line after it, whatever its time.
func TestATurnMissesNoOlderLineWrittenAfterTheCut(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	e.docker.logs.writes(id, noon, "one")
	e.docker.logs.writes(id, noon.Add(9), "two")
	e.docker.logs.writes(id, noon.Add(5), "stderr: older, before the cut")
	first := owner.live(webLog, "")
	first.texts(3)
	first.leave()
	e.docker.logs.writes(id, noon.Add(7), "stderr: older, after the cut")
	e.docker.logs.writes(id, noon.Add(9), "at the same time")
	second := owner.live(webLog, first.position)
	if got := second.texts(2); !slices.Equal(got, []string{"older, after the cut", "at the same time"}) {
		t.Errorf("the next turn begins with %q", got)
	}
	second.leave()
	e.docker.logs.writes(id, noon.Add(10), "three")
	if got := owner.live(webLog, second.position).texts(1); got[0] != "three" {
		t.Errorf("then %q", got)
	}
}

// Wherever a view is cut, the next one has the rest: every line once, in order.
func TestEveryLineComesOnceWhereverTheCutIs(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	var all []string
	live, position := owner.live(webLog, ""), ""
	for i, at := range []time.Duration{3, 3, 1, 3, 2, 8, 6, 8, 7, 9, 9, 9, 4, 12} {
		all = append(all, fmt.Sprint("line ", i))
		e.docker.logs.writes(id, noon.Add(at), all[i])
		if got := live.texts(1); !slices.Equal(got, all[i:]) {
			t.Fatalf("from %q: %q, want %q", position, got, all[i])
		}
		live.leave()
		position = live.position
		live = owner.live(webLog, position)
	}
}

// A clock that is set back leaves a line far ahead of the next ones.
func TestAViewGoesOnAfterTheClockWasSetBack(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	e.docker.logs.writes(id, noon.Add(time.Hour), "ahead")
	first := owner.live(webLog, "")
	first.texts(1)
	e.docker.logs.waitFollowed(1) // or the lines come before the view reads on
	for i := range livelogs.MostLines + 10 {
		e.docker.logs.writes(id, noon.Add(time.Duration(i)), fmt.Sprint("line ", i))
	}
	first.tally(fmt.Sprint("line ", livelogs.MostLines+9)) // some are skipped
	first.leave()
	e.docker.logs.writes(id, noon.Add(time.Second), "next")
	event, _ := owner.live(webLog, first.position).next()
	if got := event.lines(t); len(got) != 1 || got[0].Text != "next" {
		t.Errorf("%d lines", len(got))
	}
}

// Docker is asked for the last 5,000 lines: when the last line that the view has is
// not among them, some may be missing, and nobody knows how many.
func TestAHoleAfterALongAbsenceIsSaid(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	e.docker.logs.writes(id, noon, "seen")
	first := owner.live(webLog, "")
	first.texts(1)
	first.leave()
	write := func(from, to int) {
		for i := from; i < to; i++ {
			e.docker.logs.writes(id, noon.Add(time.Duration(i+1)), fmt.Sprint("line ", i))
		}
	}
	// events gives those of a view, with the lines all together.
	events := func(position string, lines int) (kinds []string, texts []string) {
		live := owner.live(webLog, position)
		defer live.leave()
		for len(texts) < lines {
			event, _ := live.next()
			if event.Event != "lines" {
				kinds = append(kinds, event.Event+" "+event.Data)
				continue
			}
			for _, one := range event.lines(t) {
				texts = append(texts, one.Text)
			}
		}
		return kinds, texts
	}
	write(0, livelogs.MostLines-1) // the line seen is the first of the last 5,000
	if kinds, texts := events(first.position, livelogs.MostLines-1); len(kinds) != 0 || texts[0] != "line 0" {
		t.Errorf("%q, from %q", kinds, texts[0])
	}
	write(livelogs.MostLines-1, livelogs.MostLines+1)
	if kinds, texts := events(first.position, livelogs.MostLines); !slices.Equal(kinds, []string{`skipped {"lines":null}`}) || texts[0] != "line 1" {
		t.Errorf("%q, from %q", kinds, texts[0])
	}
}

// A view that began with an empty log has all that was written since, not only the
// 500 lines of a new one.
func TestAnEmptyLogIsAPositionToo(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	first := owner.live(webLog, "")
	first.next()
	first.leave()
	for i := range 700 {
		e.docker.logs.writes(id, noon.Add(time.Duration(i)), fmt.Sprint("line ", i))
	}
	if got := owner.live(webLog, first.position).texts(700); got[0] != "line 0" {
		t.Errorf("from %q", got[0])
	}
}

// A live view lasts as long as the rights: they are asked for at each turn.
func TestALiveViewEndsWithTheRights(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		lose   func(e *env, owner, bob *client)
		status int
	}{
		"no longer an Administrator": {func(e *env, _, _ *client) {
			if err := e.store.RemoveGroupMember(e.t.Context(), e.userID("bob"), store.GroupAdmins); err != nil {
				e.t.Fatal(err)
			}
		}, 403},
		"disabled": {func(e *env, owner, _ *client) {
			mustDo(e.t, owner, "POST", userPath(e.userID("bob"), "/disable"), nil)
		}, 401},
		"session ended": {func(e *env, _, bob *client) {
			mustDo(e.t, bob, "POST", "/api/auth/logout", nil) // from another tab
		}, 401},
		"session at its longest": {func(e *env, _, _ *client) {
			e.exec(e.openDB(), `UPDATE sessions SET expires_at = ? WHERE user_id = ?`, time.Now().UTC(), e.userID("bob"))
		}, 401},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, owner, id := liveEnv(t, 300*time.Millisecond)
			e.docker.logs.writes(id, noon, "before")
			secret := e.addUser("bob", store.GroupAdmins)
			bob := e.edgeClient()
			if r := e.signInDirectAs(bob, "bob", testPassword, secret); r.Status != 200 {
				t.Fatalf("%d %s", r.Status, r.Raw)
			}
			tab := *bob
			live := bob.live(webLog, "")
			live.texts(1)
			c.lose(e, owner, &tab)
			live.rest() // it ends by itself
			e.docker.logs.writes(id, noon.Add(1), "after")
			req := bob.request("GET", webLog, nil)
			req.Header.Set("Last-Event-ID", live.position)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if raw, _ := io.ReadAll(res.Body); res.StatusCode != c.status || strings.Contains(string(raw), "after") {
				t.Errorf("the next turn: %d %s", res.StatusCode, raw)
			}
		})
	}
}

// Each turn counts as activity.
func TestALiveViewKeepsTheSessionActive(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, 50*time.Millisecond)
	e.docker.logs.writes(id, noon, "one")
	db, position := e.openDB(), ""
	for range 3 { // the session ends after 30 minutes without a request
		e.exec(db, `UPDATE sessions SET last_seen_at = ?`, time.Now().UTC().Add(-29*time.Minute))
		live := owner.live(webLog, position)
		live.rest()
		position = live.position
	}
	var seen time.Time
	if err := db.QueryRow(`SELECT last_seen_at FROM sessions`).Scan(&seen); err != nil || time.Since(seen) > time.Minute {
		t.Errorf("last seen at %v: %v", seen, err)
	}
}

func TestAnEmptyLogIsSaidAtOnce(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	live := owner.live(webLog, "")
	if got, _ := live.next(); got != (liveEvent{"abababababab:0:0", "lines", "[]"}) {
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
	if got, _ := live.next(); got != (liveEvent{"abababababab:0:0", "marker", `{"what":"unreadable","container":"web-1","service":"web"}`}) {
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
	stopped := `{"what":"stopped","container":"web-1","service":"web","at":"2026-12-30T12:00:01Z","exit_code":137,"nothing_runs":true}`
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
		"\xff\xfe\x00not text":                "\ufffd\ufffdnot text",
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
		// Compose renames a container while it replaces it.
		{ID: id("2"), Name: "0123456789ab_marineris-authelia", Service: "authelia", System: true},
		{ID: id("3"), Name: "marineris-authelia"},
		{ID: id("4"), Name: "eager_curie", Helper: true}, // validates a configuration
		{ID: id("5"), Name: "marineris", Service: "marineris", System: true},
		{ID: id("6"), Name: "blog-caddy-1", Service: "caddy", Stack: "blog"},
	}
	for _, c := range e.docker.system {
		e.docker.logs.writes(c.ID, noon, "written by "+c.ID)
	}
	secret := map[string]bool{"1": true, "2": true, "3": true, "4": true}
	// The list says so too: the page then has no button.
	for _, user := range []string{testUser, "erin", "bob"} {
		hidden := map[any]bool{}
		for _, item := range e.autheliaClient(user).do("GET", "/api/containers", nil).array() {
			hidden[item["name"]] = item["logs_hidden"] == true
		}
		for _, ct := range e.docker.system {
			if hidden[ct.Name] != (user == "bob" && secret[ct.ID[:1]]) {
				t.Errorf("%s: the log of %s is hidden in the list: %v", user, ct.Name, hidden[ct.Name])
			}
		}
	}
	refusals := 0
	t.Run("reads", func(t *testing.T) { // side by side: each one waits for its first lines
		for _, user := range []string{testUser, "erin", "bob"} {
			for _, ct := range e.docker.system {
				may := user != "bob" || !secret[ct.ID[:1]]
				refs := []string{ct.Name, ct.ID, ct.ID[:12], ct.ID[:1]}
				if !may {
					refusals += len(refs)
				}
				t.Run(user+" "+ct.Name, func(t *testing.T) {
					t.Parallel()
					c := e.autheliaClient(user)
					c.t = t
					for _, ref := range refs {
						path := "/api/containers/" + ref + "/logs/live"
						if may {
							if got := c.live(path, "").texts(1); got[0] != "written by "+ct.ID {
								t.Errorf("%s: %q", ref, got)
							}
							continue
						}
						if r := c.do("GET", path, nil); !refused(r) || !strings.Contains(string(r.Raw), "may quote an Override") || strings.Contains(string(r.Raw), "written by") {
							t.Errorf("%s: %d %s", ref, r.Status, r.Raw)
						}
					}
				})
			}
		}
	})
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

// The length of a turn does not eat into the check of the rights: whatever time
// Docker takes to say which container it is, a refusal is the answer.
func TestASlowDockerChangesNoAnswerOfALiveLog(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.completeSetup()
	e.setAutheliaProtection(true)
	e.addUser("bob", store.GroupAdmins)
	caddy := strings.Repeat("1", 64)
	e.docker.system = []docker.Container{{ID: caddy, Name: "marineris-caddy", Service: "caddy", System: true}}
	e.docker.logs.writes(caddy, noon, "written")
	e.srv.liveTurn = time.Millisecond
	e.docker.onInspect = func(ctx context.Context) error {
		select {
		case <-time.After(50 * time.Millisecond):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	bob, owner := e.autheliaClient("bob"), e.autheliaClient(testUser)
	if r := bob.do("GET", "/api/containers/marineris-caddy/logs/live", nil); !refused(r) {
		t.Errorf("refused: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("GET", "/api/containers/engine-99/logs/live", nil); r.Status != 404 {
		t.Errorf("not there: %d %s", r.Status, r.Raw)
	}
	live := owner.live("/api/containers/marineris-caddy/logs/live", "")
	if got := live.texts(1); got[0] != "written" {
		t.Errorf("%q", got)
	}
	if kinds := live.rest(); !slices.Equal(kinds, []string{"end"}) {
		t.Errorf("then %q", kinds)
	}

	// One that does not answer at all is an error, not a turn without a line.
	e.srv.liveStart = 20 * time.Millisecond
	if r := owner.do("GET", "/api/containers/marineris-caddy/logs/live", nil); r.Status != 504 || r.Body["error"] != "Docker does not answer" {
		t.Errorf("Docker hangs: %d %s", r.Status, r.Raw)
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
