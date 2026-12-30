package livelogs

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"

	"github.com/photonring/marineris-server/internal/docker"
)

// How a view goes from one container to the next: it learns from Docker's events
// that one stopped, started or took the place of another, and asks Docker about it.
// What it misses, the next turn finds by itself: a container that its position does
// not have is new.

// eventsHeld is how many events wait while a view is busy. Past them they are lost
// for it, and the next turn catches up.
const eventsHeld = 256

// Happened tells the views what happens to the containers: each event of Docker, in
// order. It never waits.
func (l *Logs) Happened(e docker.Event) {
	if e.Action != docker.EventStart && e.Action != docker.EventDie {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for events, v := range l.views {
		if !v.about(e) {
			continue
		}
		select {
		case events <- e:
		default:
		}
	}
}

// watch gives the events that are about a view, until leave is called.
func (l *Logs) watch(v View) (events chan docker.Event, leave func()) {
	events = make(chan docker.Event, eventsHeld)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.views[events] = v
	return events, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.views, events)
	}
}

func (v View) about(e docker.Event) bool {
	return v.has(docker.Container{Name: e.Name, Stack: e.Stack, Service: e.Service}) || v.Container != "" && strings.HasPrefix(e.ID, v.Container)
}

// has tells whether a container that starts belongs to the view. For that of a
// container, it has to have its name.
func (v View) has(c docker.Container) bool {
	if v.Container != "" {
		return c.Name == v.Container
	}
	return c.Stack == v.Stack && (v.Service == "" || c.Service == v.Service)
}

// member is a container of a view.
type member struct {
	*docker.Detail // as Docker last described it
	// reading: a reader gives its lines. again: it started again meanwhile.
	reading, again bool
	// ended: its last stop was said. down: it does not run, and will not by itself.
	ended, down bool
	// unreadable: Docker gave no log of it when the turn began, or not all of it.
	unreadable bool
	// died is how its last run ended, once an event said so.
	died *docker.Event
}

func startOf(d *docker.Detail) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, d.StartedAt)
	return at // zero when it never ran: Docker gives "0001-01-01T00:00:00Z"
}

func (t *turn) nothingRuns() bool {
	for _, m := range t.members {
		if !m.down {
			return false
		}
	}
	return true
}

// says queues a marker, after the lines read so far. joins is the container, if any,
// that the view has from then on.
func (t *turn) says(m Marker, joins string) {
	t.news.says(m, joins, t.leaves)
	t.leaves = nil
}

// saysEnd says that a container stopped, as Docker describes it.
func (t *turn) saysEnd(m *member) {
	m.ended = true
	stopped := Marker{What: MarkerStopped, Container: m.Name, Service: m.Service, NothingRuns: t.nothingRuns()}
	if m.State != "created" {
		stopped.At, stopped.ExitCode = m.FinishedAt, &m.ExitCode
	}
	t.says(stopped, "")
}

// saysDeath says it from the event alone: the container is gone, or runs again.
func (t *turn) saysDeath(m *member) {
	if m.ended || m.died == nil {
		return
	}
	m.ended, m.down = true, true
	t.says(Marker{What: MarkerStopped, Container: m.Name, Service: m.Service, At: m.died.At, ExitCode: &m.died.ExitCode, NothingRuns: t.nothingRuns()}, "")
}

// start is a marker to put among the lines written already.
type start struct {
	of   int // number of the container
	mark Marker
	// joins: the view did not have it. Its marker comes before all its lines.
	joins bool
	// leaves is the lost container whose place it takes, if any.
	leaves []string
}

// starts finds which containers started since the view was last there: those it did
// not have, and those that started again after a line that it has, or is to send
// (firsts, by container). from is the position it goes on from.
func (t *turn) starts(containers []*docker.Detail, from position, firsts []time.Time) (out []start) {
	for i, c := range containers {
		at := startOf(c)
		if at.IsZero() {
			continue
		}
		was, had := from[shortID(c.ID)]
		joins := len(from) > 0 && !had
		if had && !was.at.IsZero() {
			firsts[i] = was.at
		}
		if joins || !firsts[i].IsZero() && firsts[i].Before(at) {
			out = append(out, start{i, Marker{What: MarkerStarted, Container: c.Name, Service: c.Service, At: at}, joins, nil})
		}
	}
	slices.SortStableFunc(out, func(a, b start) int { return a.mark.At.Compare(b.mark.At) })
	for i := range out {
		if out[i].joins && t.replacesLost() {
			out[i].mark.What = MarkerReplaced
			out[i].leaves, t.leaves = t.leaves, nil
		}
	}
	return out
}

// replacesLost tells whether a new container takes the place of one that went while
// nobody looked. The position does not have their names: the first new ones do.
func (t *turn) replacesLost() bool {
	if len(t.lost) == 0 {
		return false
	}
	t.leaves = append(t.leaves, t.lost[0])
	t.lost = t.lost[1:]
	return true
}

// loses keeps the places of the containers that are gone, until others replace them.
func (t *turn) loses(from position, there func(id string) bool) {
	for id := range from {
		if !there(id) {
			t.lost = append(t.lost, id)
		}
	}
	slices.SortFunc(t.lost, cmp.Compare[string])
}

// happened takes an event into account. What Docker says now counts more than the
// event, which can be older than what is known.
func (t *turn) happened(ctx context.Context, e docker.Event) error {
	m := t.members[e.ID]
	switch {
	case e.Action == docker.EventStart:
		return t.started(ctx, e.ID)
	case m == nil || !e.At.After(startOf(m.Detail)):
		return nil
	}
	m.died = &e
	return t.stopped(ctx, m)
}

// stopped says that a container did, once its lines are all read.
func (t *turn) stopped(ctx context.Context, m *member) error {
	if m.reading || m.ended {
		return nil
	}
	d, err := t.docker.Inspect(ctx, m.ID)
	switch {
	case cerrdefs.IsNotFound(err):
		t.saysDeath(m) // or the event is on its way
		return nil
	case err != nil:
		return err
	case d.StartedAt != m.StartedAt, runs(d) && !restarts(d):
		return nil // the event that tells more is on its way
	}
	d.Name = m.Name // Compose renames the one it replaces
	m.Detail, m.down = d, !runs(d)
	t.saysEnd(m)
	return nil
}

// started reads a container that started, or started again: from where the view is in
// its log. The right to read it is asked before anything is.
func (t *turn) started(ctx context.Context, id string) error {
	m := t.members[id]
	if m != nil && m.reading {
		m.again = true // the end of its former log comes first
		return nil
	}
	d, err := t.docker.Inspect(ctx, id)
	switch {
	case cerrdefs.IsNotFound(err):
		return nil
	case err != nil:
		return err
	case m == nil && !t.view.has(d.Container):
		return nil
	case m != nil && m.StartedAt == d.StartedAt:
		return t.stopped(ctx, m)
	}
	what := MarkerStarted
	if m == nil || m.State == "created" { // which Compose does before it removes the other
		for _, former := range t.members {
			if former.Name != d.Name || former.ID == id {
				continue
			}
			if former.reading {
				t.later = append(t.later, id)
				return nil
			}
			t.saysDeath(former)
			delete(t.members, former.ID)
			t.leaves = append(t.leaves, shortID(former.ID))
			what = MarkerReplaced
		}
		if what == MarkerStarted && t.replacesLost() {
			what = MarkerReplaced
		}
	} else {
		t.saysDeath(m)
	}
	if err := t.view.MayRead(ctx, d.Container); err != nil {
		return err
	}
	if !t.seat.follows() {
		t.leavesOut(d)
		return nil
	}
	if _, had := t.news.place(shortID(id)); !had {
		t.news.starts(shortID(id), place{}, false)
	}
	m = &member{Detail: d}
	t.members[id] = m
	t.says(Marker{What: what, Container: d.Name, Service: d.Service, At: startOf(d)}, shortID(id))
	t.reads(ctx, m)
	return nil
}

// over is what follows the end of the log of a container: whatever waited for it.
func (t *turn) over(ctx context.Context, id string) error {
	m := t.members[id]
	m.reading = false
	t.seat.ends()
	next := t.later
	t.later = nil
	if m.again {
		next = append([]string{id}, next...)
	} else if err := t.stopped(ctx, m); err != nil {
		return err
	}
	for _, id := range next {
		if err := t.started(ctx, id); err != nil {
			return err
		}
	}
	return nil
}
