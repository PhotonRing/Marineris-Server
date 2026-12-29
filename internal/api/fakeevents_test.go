package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/events"

	"github.com/photonring/marineris-server/internal/docker"
)

// recordedEvents are what a real Docker said while containers ended in each way,
// by name of the container: internal/docker/testdata/events.jsonl, without the
// start that begins each.
var recordedEvents = sync.OnceValues(func() (map[string][]docker.Event, error) {
	f, err := os.Open("../docker/testdata/events.jsonl")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string][]docker.Event{}
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		var m events.Message
		if err := json.Unmarshal(lines.Bytes(), &m); err != nil {
			return nil, err
		}
		name := strings.TrimPrefix(m.Actor.Attributes["name"], "ev-")
		out[name] = append(out[name], docker.EventOf(m))
	}
	for name := range out {
		out[name] = out[name][1:]
	}
	return out, lines.Err()
})

// fakeEvents is Docker's stream of events, which one server follows.
type fakeEvents struct {
	mu sync.Mutex
	// changed tells that something below did.
	changed *sync.Cond
	past    []docker.Event
	// next is the first of past that the stream has not given yet, or not to the
	// end.
	next int
	// opened counts the streams; cut ends the one there is, and down refuses others.
	opened    int
	cut, down bool
}

func newFakeEvents() *fakeEvents {
	f := &fakeEvents{}
	f.changed = sync.NewCond(&f.mu)
	return f
}

func (d *fakeDocker) Events(ctx context.Context, since time.Time, each func(docker.Event)) error {
	f := d.events
	defer context.AfterFunc(ctx, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.changed.Broadcast()
	})()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return errors.New("the socket proxy does not answer")
	}
	f.cut = false
	f.next = len(f.past)
	if !since.IsZero() {
		f.next = 0
		for f.next < len(f.past) && !f.past[f.next].At.After(since) {
			f.next++
		}
	}
	f.opened++
	f.changed.Broadcast()
	for {
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case f.cut:
			return errors.New("unexpected EOF")
		case f.next < len(f.past):
			e := f.past[f.next]
			f.mu.Unlock()
			each(e)
			f.mu.Lock()
			f.next++
			f.changed.Broadcast()
		default:
			f.changed.Wait()
		}
	}
}

// happens adds what a real Docker said in one of the cases of recordedEvents, for
// a container, the last event at the time given, and gives the exit code it ended with.
func (f *fakeEvents) happens(t *testing.T, id, how string, at time.Time) (code int) {
	t.Helper()
	recorded, err := recordedEvents()
	if err != nil || len(recorded[how]) == 0 {
		t.Fatalf("no recorded events for %q: %v", how, err)
	}
	of := slices.Clone(recorded[how])
	late := at.Sub(of[len(of)-1].At)
	for i := range of {
		of[i].ID, of[i].At = id, of[i].At.Add(late)
		if of[i].Action == docker.EventDie {
			code = of[i].ExitCode
		}
	}
	f.adds(of...)
	return code
}

func (f *fakeEvents) adds(more ...docker.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.past = append(f.past, more...)
	f.changed.Broadcast()
}

// breaks cuts the stream, and refuses any other until mends.
func (f *fakeEvents) breaks() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cut, f.down = true, true
	f.changed.Broadcast()
}

func (f *fakeEvents) mends() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = false
}

// settle waits until the server knows all that happened, if a stream can tell it.
func (f *fakeEvents) settle() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for !f.down && (f.cut || f.opened == 0 || f.next < len(f.past)) {
		f.changed.Wait()
	}
}

// follow has the server follow the events until the function returned is called.
func (f *fakeEvents) follow(srv *Server) (stop func()) {
	srv.eventsPause = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	f.mu.Lock()
	defer f.mu.Unlock()
	before := f.opened
	over := make(chan struct{})
	go func() {
		defer close(over)
		srv.FollowDocker(ctx)
	}()
	for f.opened == before {
		f.changed.Wait()
	}
	return sync.OnceFunc(func() { cancel(); <-over })
}
