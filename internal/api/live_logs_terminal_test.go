package api

import (
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
)

// With a terminal, only the times tell where a line begins, and the container writes
// what it wants between them (internal/docker/logs.go).

func (c *client) downloaded(path string) string {
	c.t.Helper()
	res, _ := c.download(path)
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		c.t.Error(err)
	}
	return string(raw)
}

func TestALongLineThatIsNotTextLeavesTheLogReadable(t *testing.T) {
	t.Parallel()
	const bad = "\ufffd"
	e, owner := shopEnv(t, time.Minute)
	db := idOf(shopDB)
	e.docker.logs.set(db, func(l *fakeLog) { l.terminal = true })
	e.docker.logs.writes(idOf(shopApp), noon, "ready")
	e.docker.logs.writes(db, noon.Add(1), strings.Repeat("\xff", dockerPiece+10))
	e.docker.logs.writes(db, noon.Add(2), "a"+strings.Repeat("é", dockerPiece/2+10))
	e.docker.logs.writes(db, noon.Add(3), "after")
	want := []string{"ready", strings.Repeat(bad, dockerPiece), "a" + strings.Repeat("é", dockerPiece/2-1) + bad, "after"}
	if got := owner.live(shopLog, "").texts(4); !slices.Equal(got, want) {
		t.Errorf("%.60q", got)
	}
	want = []string{strings.Repeat(bad, dockerPiece+10), "a" + strings.Repeat("é", dockerPiece/2-1) + bad + bad + strings.Repeat("é", 10), "after"}
	for i, line := range strings.Split(strings.TrimSpace(owner.downloaded("/api/containers/shop-db-1/logs/download")), "\n") {
		if _, text, _ := strings.Cut(line, " "); text != want[i] {
			t.Errorf("line %d of the file: %d bytes, want %d", i, len(text), len(want[i]))
		}
	}
}

func TestALastLineWithoutAnEndDoesNotHideTheNextRun(t *testing.T) {
	t.Parallel()
	for name, terminal := range map[string]bool{"with a terminal": true, "without": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, owner, id := liveEnv(t, time.Minute)
			followed(t, e)
			e.docker.logs.set(id, func(l *fakeLog) { l.terminal, l.started = terminal, noon.Add(-time.Second) })
			e.docker.logs.writes(id, noon, "hello")
			live := owner.live(webLog, "")
			live.shows("web: hello")
			e.docker.logs.waitFollowed(1)
			// As long as a piece once each byte that is not text takes three.
			last := "$ exit" + strings.Repeat("\xff", 6000)
			shown := "web: $ exit" + strings.Repeat("\ufffd", 6000)
			e.docker.logs.writesNoEnd(id, noon.Add(time.Second), last)
			e.docker.stops(id, noon.Add(2*time.Second), 0) // which is when Docker gives that line
			live.shows(shown, "stopped web-1 12:00:02 code 0 nothing runs")
			position := live.position
			e.docker.logs.writes(id, noon.Add(4*time.Second), "started again")
			e.docker.starts(id, noon.Add(3*time.Second))
			live.shows("started web-1 12:00:03", "web: started again")
			live.leave()

			// The same for whoever was away meanwhile, for a new view, and in a file.
			e.docker.logs.writes(id, noon.Add(5*time.Second), "second")
			owner.live(webLog, position).shows("started web-1 12:00:03", "web: started again", "web: second")
			owner.live(webLog, "").shows("web: hello", shown, "started web-1 12:00:03", "web: started again", "web: second")
			file := strings.Split(owner.downloaded(webFile), "\n")
			if len(file) != 5 || file[2] != "2026-12-30T12:00:04Z started again" || file[3] != "2026-12-30T12:00:05Z second" {
				t.Errorf("the file has %d lines: %.100q", len(file), file)
			}
		})
	}
}

// A time that an app writes begins no line: it stays in its text.
func TestATerminalDoesNotForgeTheTimeOfALine(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	e.docker.logs.set(id, func(l *fakeLog) { l.terminal = true })
	const forged = "a 2026-12-30T12:00:00.500000000Z b 2026-12-30T13:00:00.000000000Z c"
	e.docker.logs.writes(id, noon, forged)
	e.docker.logs.writesNoEnd(id, noon.Add(time.Second), forged)
	e.docker.logs.writes(id, noon.Add(2*time.Second), forged)
	event, _ := owner.live(webLog, "").next()
	got := event.lines(t)
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	for i, line := range got {
		if line.Text != forged || !line.At.Equal(noon.Add(time.Duration(i)*time.Second)) {
			t.Errorf("%v %q", line.At, line.Text)
		}
	}
	want := "2026-12-30T12:00:00Z " + forged + "\n2026-12-30T12:00:01Z " + forged + "\n2026-12-30T12:00:02Z " + forged + "\n"
	if got := owner.downloaded(webFile); got != want {
		t.Errorf("the file: %q", got)
	}
}

// What cannot be read of one container is said, and the others are still shown.
func TestOneLogThatBreaksDoesNotEndTheViewOfAStack(t *testing.T) {
	t.Parallel()
	for name, terminal := range map[string]bool{"with a terminal": true, "without": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, owner := shopEnv(t, time.Minute)
			db, app := idOf(shopDB), idOf(shopApp)
			e.docker.logs.set(db, func(l *fakeLog) { l.terminal = terminal })
			e.docker.logs.writes(app, noon, "ready")
			e.docker.logs.writes(db, noon.Add(1), "one")
			live := owner.live(shopLog, "")
			live.shows("app: ready", "db: one")
			e.docker.logs.waitFollowed(4)
			// While it is followed, then from the start of a turn.
			e.docker.logs.set(db, func(l *fakeLog) {
				l.pieces, l.garbled = append(l.pieces, docker.LogLine{At: noon.Add(2), Text: []byte("two")}), 2
			})
			live.shows("db: two", "unreadable shop-db-1")
			e.docker.logs.writes(app, noon.Add(3), "still here")
			live.shows("app: still here")
			live.leave()
			e.docker.logs.writes(app, noon.Add(4), "and later")
			next := owner.live(shopLog, live.position)
			next.shows("app: and later", "unreadable shop-db-1")
			fresh := owner.live(shopLog, "")
			fresh.shows("app: ready", "db: one", "db: two", "app: still here", "app: and later", "unreadable shop-db-1")
			e.docker.logs.writes(app, noon.Add(5), "live")
			next.shows("app: live")
			fresh.shows("app: live")
		})
	}
}
