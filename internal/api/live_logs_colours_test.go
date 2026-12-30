package api

import (
	"strings"
	"testing"
	"time"
)

// Colours come apart from the text. One that nothing ends stops with its line, and
// never goes on to the next one, of the same container or of another.
func TestTheColoursOfALiveLog(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	e.docker.logs.writes(id, noon, "stderr: \x1b[1;31mfailed\x1b[0m: <b>\x1b[33mno end")
	e.docker.logs.writes(id, noon.Add(1), "next")
	live := owner.live(webLog, "")
	want := `[{"container":"web-1","service":"web","at":"2026-12-30T12:00:00Z","output":"stderr","text":"failed: \u003cb\u003eno end",` +
		`"styles":[{"from":0,"to":6,"color":"red","bold":true},{"from":11,"to":17,"color":"yellow"}]},` +
		`{"container":"web-1","service":"web","at":"2026-12-30T12:00:00.000000001Z","output":"stdout","text":"next"}]`
	if got, _ := live.next(); got.Event != "lines" || got.Data != want {
		t.Errorf("%+v, want %s", got, want)
	}
}

// With a terminal, Docker does not tell the outputs apart: no line is an error.
func TestATerminalHasNoErrorLines(t *testing.T) {
	t.Parallel()
	e, owner, id := liveEnv(t, time.Minute)
	e.docker.logs.set(id, func(l *fakeLog) { l.terminal = true })
	e.docker.logs.writes(id, noon, "stderr: failed")
	if got, _ := owner.live(webLog, "").next(); strings.Contains(got.Data, "stderr") || !strings.Contains(got.Data, `"text":"failed"`) {
		t.Errorf("%+v", got)
	}
}
