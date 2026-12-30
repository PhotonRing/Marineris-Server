package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/livelogs"
)

// dockerPiece is where Docker cuts a line.
const dockerPiece = 16 << 10

// fakeLogs are the logs that Docker keeps, by ID of container. They go through the
// real reader of the Docker client, in the bytes a real Docker sends
// (internal/docker/testdata/log-*.bin).
type fakeLogs struct {
	mu      sync.Mutex
	changed *sync.Cond // something below did
	of      map[string]*fakeLog
	// joined are the containers made since the test began.
	joined []docker.Container
	// read counts the pieces that Docker had to go through to answer, up to now.
	read int
	// followed counts the logs being followed, not those read once.
	followed int
}

// fakeLog is the log of a container that runs, empty at first.
type fakeLog struct {
	pieces []docker.LogLine
	// noEnd are the numbers of those that end without a new line, although nothing of
	// the line follows: the last ones before a stop.
	noEnd map[int]bool
	// garbled: after so many pieces, what comes is not a log.
	garbled int
	// taken is how many of them a view that follows it has read.
	taken int
	// terminal: one raw stream. unreadable: its log driver gives nothing back.
	terminal, unreadable bool
	// broken cuts the logs followed, as a socket proxy that restarts.
	broken bool
	// removed: Docker still lists the container, and no longer finds it.
	removed bool
	// gone: Docker no longer has the container at all.
	gone bool
	// ended is when it stopped, with this exit code; zero while it runs.
	ended time.Time
	code  int
	// stops are how many pieces there were each time it stopped: a followed log ends
	// there, even when the container started again since.
	stops []int
	// started is when it last did, if a test needs it. created: it never did.
	started time.Time
	created bool
	// restarting: Docker will start it again once it has ended.
	restarting bool
}

func newFakeLogs() *fakeLogs {
	f := &fakeLogs{of: map[string]*fakeLog{}}
	f.changed = sync.NewCond(&f.mu)
	return f
}

// set changes the log of a container.
func (f *fakeLogs) set(id string, change func(*fakeLog)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f.log(id))
	f.changed.Broadcast()
}

// log is that of a container. The caller holds mu.
func (f *fakeLogs) log(id string) *fakeLog {
	if f.of[id] == nil {
		f.of[id] = &fakeLog{}
	}
	return f.of[id]
}

// writes adds a line to a log, on the error output when it begins with "stderr: ". A byte
// that is not text becomes three, once the line is cut (log-terminal-long-json-file.bin).
func (f *fakeLogs) writes(id string, at time.Time, text string) {
	text, stderr := strings.CutPrefix(text, "stderr: ")
	f.set(id, func(l *fakeLog) {
		for {
			n := min(len(text), dockerPiece)
			l.pieces = append(l.pieces, docker.LogLine{At: at, Stderr: stderr && !l.terminal, Text: []byte(string([]rune(text[:n]))), GoesOn: n < len(text)})
			if text = text[n:]; text == "" {
				return
			}
		}
	})
}

// writesNoEnd is writes for the last thing that a container does, without a new line.
func (f *fakeLogs) writesNoEnd(id string, at time.Time, text string) {
	f.writes(id, at, text)
	f.set(id, func(l *fakeLog) {
		if l.noEnd == nil {
			l.noEnd = map[int]bool{}
		}
		l.noEnd[len(l.pieces)-1] = true
	})
}

// inspected is what Docker says of a container, whose state is that of its log.
func (f *fakeLogs) inspected(c docker.Container) *docker.Detail {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := &docker.Detail{Container: c}
	l := f.of[c.ID]
	switch {
	case l == nil:
		return d
	case l.created:
		d.State, d.StartedAt = "created", time.Time{}.Format(time.RFC3339Nano)
		return d
	case !l.ended.IsZero():
		d.State, d.FinishedAt, d.ExitCode = "exited", l.ended, l.code
		if l.restarting {
			d.State = "restarting"
		}
	}
	if !l.started.IsZero() {
		d.StartedAt = l.started.Format(time.RFC3339Nano)
	}
	return d
}

// containers are those of a test, without those that are gone.
func (f *fakeLogs) containers(system []docker.Container) (out []docker.Container) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range slices.Concat(system, f.joined) {
		if l := f.of[c.ID]; l == nil || !l.gone {
			out = append(out, c)
		}
	}
	return out
}

// had tells whether a container with this name or ID is gone.
func (f *fakeLogs) had(system []docker.Container, ref string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(slices.Concat(system, f.joined), func(c docker.Container) bool {
		l := f.of[c.ID]
		return l != nil && l.gone && (ref == c.Name || strings.HasPrefix(c.ID, ref))
	})
}

// What follows is said by an event too, as Docker does (events-compose.jsonl): the time
// of an event is a little after the one Docker keeps of the container.

// stops ends a container, by itself.
func (d *fakeDocker) stops(id string, at time.Time, code int) {
	d.logs.set(id, func(l *fakeLog) { l.ended, l.code, l.stops = at, code, append(l.stops, len(l.pieces)) })
	d.said(id, docker.Event{Action: docker.EventDie, At: at.Add(time.Millisecond), ExitCode: code})
}

// starts starts it again.
func (d *fakeDocker) starts(id string, at time.Time) {
	d.logs.set(id, func(l *fakeLog) { l.created, l.started, l.ended = false, at, time.Time{} })
	d.said(id, docker.Event{Action: docker.EventStart, At: at.Add(time.Millisecond)})
}

// joins makes a container, and starts it.
func (d *fakeDocker) joins(c docker.Container, at time.Time) {
	d.logs.mu.Lock()
	d.logs.joined = append(d.logs.joined, c)
	d.logs.mu.Unlock()
	d.starts(c.ID, at)
}

// replaces stops a container, removes it and starts another with its name.
func (d *fakeDocker) replaces(id, by string, at time.Time) {
	var c docker.Container
	for _, one := range d.logs.containers(d.system) {
		if one.ID == id {
			c = one
		}
	}
	d.stops(id, at, 143)
	d.logs.set(id, func(l *fakeLog) { l.gone = true })
	c.ID = by
	d.joins(c, at.Add(time.Second))
}

func (d *fakeDocker) said(id string, e docker.Event) {
	for _, c := range slices.Concat(d.system, d.logs.containers(nil)) {
		if c.ID == id {
			e.ID, e.Name, e.Stack, e.Service = id, c.Name, c.Stack, c.Service
		}
	}
	d.events.adds(e)
}

// sent is a piece of a line as Docker sends it. noEnd: it is the last one, and the line has
// no end.
func sent(p docker.LogLine, terminal, noEnd bool) []byte {
	noEnd = noEnd || p.GoesOn
	out := []byte(p.At.UTC().Format("2006-01-02T15:04:05.000000000Z07:00") + " " + string(p.Text))
	if terminal && !noEnd {
		out = append(out, '\r')
	}
	if !noEnd {
		out = append(out, '\n')
	}
	if terminal {
		return out
	}
	head := make([]byte, 8)
	head[0] = 1
	if p.Stderr {
		head[0] = 2
	}
	binary.BigEndian.PutUint32(head[4:], uint32(len(out)))
	return append(head, out...)
}

func (d *fakeDocker) FollowLog(ctx context.Context, id string, start docker.LogStart) (*docker.Log, error) {
	return d.logs.opens(ctx, id, start, true)
}

// PastLog ends with what is written. Tail and Since are then those of a followed log
// (checked on Docker 29.10).
func (d *fakeDocker) PastLog(ctx context.Context, id string, start docker.LogStart) (*docker.Log, error) {
	return d.logs.opens(ctx, id, start, false)
}

func (f *fakeLogs) opens(ctx context.Context, id string, start docker.LogStart, follow bool) (*docker.Log, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.log(id)
	if l.removed || l.gone {
		return nil, errRemoved
	}
	if l.unreadable {
		return nil, cerrdefs.ErrNotImplemented.WithMessage("configured logging driver does not support reading")
	}
	out, in := io.Pipe()
	if follow {
		f.followed++
		f.changed.Broadcast()
	}
	next, stops := 0, len(l.stops)
	if start.Tail > 0 {
		next = max(0, len(l.pieces)-start.Tail)
	}
	f.read += len(l.pieces) - next
	for next < len(l.pieces) && l.pieces[next].At.Before(start.Since) {
		next++
	}
	stop := context.AfterFunc(ctx, func() {
		_ = in.CloseWithError(ctx.Err())
		f.mu.Lock()
		defer f.mu.Unlock()
		f.changed.Broadcast()
	})
	go func() {
		defer stop()
		f.mu.Lock()
		defer f.mu.Unlock()
		defer func() {
			if follow {
				f.followed--
				f.changed.Broadcast()
			}
		}()
		for {
			switch {
			case ctx.Err() != nil:
				_ = in.CloseWithError(ctx.Err()) // stop may come before the function above
				return
			case follow && len(l.stops) > stops && next >= l.stops[stops]:
				_ = in.Close()
				return
			case next < len(l.pieces):
				until := len(l.pieces)
				if follow && len(l.stops) > stops {
					until = l.stops[stops]
				}
				var bytes []byte
				for ; next < until && len(bytes) < 64<<10; next++ {
					bytes = append(bytes, sent(l.pieces[next], l.terminal, l.noEnd[next])...)
				}
				f.mu.Unlock()
				_, err := in.Write(bytes)
				f.mu.Lock()
				if err != nil {
					return
				}
				if follow {
					l.taken = max(l.taken, next)
					f.changed.Broadcast()
				}
			case l.garbled > 0 && next >= l.garbled:
				f.mu.Unlock()
				_, _ = in.Write([]byte("Error grabbing logs: invalid character\n"))
				f.mu.Lock()
				_ = in.Close()
				return
			case l.broken:
				_ = in.CloseWithError(io.ErrUnexpectedEOF)
				return
			case !follow || !l.ended.IsZero():
				_ = in.Close()
				return
			default:
				f.changed.Wait()
			}
		}
	}()
	return docker.NewLog(out, l.terminal, func(since time.Time) (time.Time, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, p := range l.pieces {
			if !p.At.Before(since) {
				return p.At, nil
			}
		}
		return time.Time{}, nil
	}), nil
}

// waitFollowed waits until so many logs are followed.
func (f *fakeLogs) waitFollowed(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for f.followed != n {
		f.changed.Wait()
	}
}

// waitTaken waits until all that a container wrote was read by one that follows it.
func (f *fakeLogs) waitTaken(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for l := f.log(id); l.taken < len(l.pieces); {
		f.changed.Wait()
	}
}

// liveEvent is an event of a live log, as the browser receives it.
type liveEvent struct{ ID, Event, Data string }

func (e liveEvent) lines(t *testing.T) (out []livelogs.Line) {
	t.Helper()
	if err := json.Unmarshal([]byte(e.Data), &out); err != nil {
		t.Fatalf("%v: %s", err, e.Data)
	}
	return out
}

// liveAnswer is one turn of a live log.
type liveAnswer struct {
	t      *testing.T
	events chan liveEvent // closed when the answer ends
	// leave is what closing the tab does.
	leave context.CancelFunc
	// position is the ID of the last event taken from events.
	position string
}

// live asks for a live log, from a position when it is not "". A refusal has the
// form of any other answer: use do.
func (c *client) live(path, position string) *liveAnswer {
	c.t.Helper()
	res, leave := c.open(path, position)
	return c.answer(res, leave)
}

// open is live for a browser that does not read yet: answer reads. leave closes it.
func (c *client) open(path, position string) (res *http.Response, leave context.CancelFunc) {
	c.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	c.t.Cleanup(cancel)
	req := c.request("GET", path, nil).WithContext(ctx)
	if position != "" {
		req.Header.Set("Last-Event-ID", position)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	if kind := res.Header.Get("Content-Type"); res.StatusCode != 200 || kind != "text/event-stream" {
		raw, _ := io.ReadAll(res.Body)
		c.t.Fatalf("GET %s: %d %s %s", path, res.StatusCode, kind, raw)
	}
	return res, cancel
}

func (c *client) answer(res *http.Response, leave context.CancelFunc) *liveAnswer {
	a := &liveAnswer{t: c.t, events: make(chan liveEvent, 1000), leave: leave}
	go func() {
		defer res.Body.Close()
		defer close(a.events)
		in := bufio.NewScanner(res.Body)
		in.Buffer(nil, 32<<20)
		var e liveEvent
		for in.Scan() {
			name, value, _ := strings.Cut(in.Text(), ": ")
			switch name {
			case "id":
				e.ID = value
			case "event":
				e.Event = value
			case "data":
				e.Data = value
			case "":
				a.events <- e
				e = liveEvent{}
			}
		}
	}()
	return a
}

// next is the next event; ok is false once the answer has ended.
func (a *liveAnswer) next() (e liveEvent, ok bool) {
	a.t.Helper()
	select {
	case e, ok = <-a.events:
		if ok {
			a.position = e.ID
		}
		return e, ok
	case <-time.After(10 * time.Second):
		a.t.Fatal("nothing more comes")
		return
	}
}

// texts waits for so many lines, and gives their texts.
func (a *liveAnswer) texts(n int) []string {
	a.t.Helper()
	var out []string
	for len(out) < n {
		e, ok := a.next()
		if !ok || e.Event != livelogs.KindLines {
			a.t.Fatalf("after %q: %v %+v", out, ok, e)
		}
		for _, one := range e.lines(a.t) {
			out = append(out, one.Text)
		}
	}
	return out
}

// rest are the kinds of the events up to the end of the answer.
func (a *liveAnswer) rest() (kinds []string) {
	a.t.Helper()
	for {
		e, ok := a.next()
		if !ok {
			return kinds
		}
		kinds = append(kinds, e.Event)
	}
}

// The bytes of the fake are those a real Docker sent.
func TestTheFakeLogsAreThoseOfDocker(t *testing.T) {
	t.Parallel()
	for file, terminal := range map[string]bool{
		"log-two-outputs.bin": false, "log-terminal.bin": true, "log-terminal-restarts.bin": true,
		"log-terminal-long-json-file.bin": true, "log-terminal-long-local.bin": true,
	} {
		recorded, err := os.ReadFile("../docker/testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}
		// What a real Docker answered when it was asked for the next line.
		var times []time.Time
		for _, at := range regexp.MustCompile(`2026-12-30T\S{18}Z `).FindAllString(string(recorded), -1) {
			one, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(at))
			if err != nil {
				t.Fatal(err)
			}
			times = append(times, one)
		}
		log := docker.NewLog(io.NopCloser(bytes.NewReader(recorded)), terminal, func(since time.Time) (time.Time, error) {
			for _, at := range times {
				if !at.Before(since) {
					return at, nil
				}
			}
			return time.Time{}, nil
		})
		var again []byte
		for {
			piece, err := log.Next()
			if err != nil {
				break
			}
			text, ended := bytes.CutSuffix(piece.Text, []byte("\r"))
			noEnd := terminal && !ended || string(text) == "no end"
			piece.Text = text
			again = append(again, sent(piece, terminal, noEnd)...)
		}
		if !bytes.Equal(recorded, again) {
			t.Errorf("%s: the fake sends something else", file)
		}
	}
}
