// Package services follows the services of the server, the containers outside the
// Stacks included, and tells those that stopped without being asked to. It holds
// the times the Alerts cannot know: since when a service is down, or runs again.
package services

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/photonring/marineris-server/internal/alerts"
	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

// The types of the Alert of a service.
const (
	// Stopped: it ended by itself.
	Stopped = "service_stopped"
	// Restarting: it ends again and again.
	Restarting = "service_restarting"
	// Unhealthy: it runs, and its health check fails.
	Unhealthy = "service_unhealthy"
)

// Name is a service of a Compose project, or a container that has none, with an
// empty Stack.
type Name struct{ Stack, Name string }

// String is the subject of its Alert. Docker and Compose allow no "/" in a name.
func (n Name) String() string {
	if n.Stack == "" {
		return n.Name
	}
	return n.Stack + "/" + n.Name
}

// ParseName reads the subject of an Alert.
func ParseName(subject string) Name {
	stack, name, ok := strings.Cut(subject, "/")
	if !ok {
		return Name{Name: subject}
	}
	return Name{stack, name}
}

func nameOf(c docker.Container) Name {
	if c.Stack != "" && c.Service != "" && !c.OneOff {
		return Name{c.Stack, c.Service}
	}
	return Name{Name: c.Name}
}

// Names are the services of these containers, in order, without Marineris's own.
func Names(containers []docker.Container) []Name {
	var out []Name
	for _, c := range containers {
		if !c.System && !c.Helper {
			out = append(out, nameOf(c))
		}
	}
	slices.SortFunc(out, func(a, b Name) int { return strings.Compare(a.String(), b.String()) })
	return slices.Compact(out)
}

// Tracker follows the containers, from Docker's events and its list of them: the
// list tells which ones run, and only the events tell why one ended.
type Tracker struct {
	log *slog.Logger
	// stoppedAfter is how long a service may be down: one that is back before
	// then only restarted. steadyAfter is how long it has to run for its Alert to
	// close.
	stoppedAfter, steadyAfter time.Duration

	mu sync.Mutex
	// lives are the containers, by ID.
	lives map[string]*life
	// seen are the services of the last round, with their Compose project.
	seen map[Name]string
	// changing counts the changes Marineris is making to each Stack, and changed
	// has those that ended since the last round.
	changing map[string]int
	changed  map[string]bool
}

// New returns a Tracker that knows nothing yet. The grace is how long a service may
// be down, two minutes; the other times follow it, and are shorter in the tests
// that shorten it.
func New(log *slog.Logger, grace time.Duration) *Tracker {
	return &Tracker{log: log, stoppedAfter: grace, steadyAfter: grace * 5 / 2, lives: map[string]*life{}, changing: map[string]int{}, changed: map[string]bool{}}
}

// life is what is known of a container since its last start.
type life struct {
	started time.Time // zero when not known
	end     *end      // nil while it runs, or when nobody saw it end
	// stopped: a stop was asked for. Docker tells it just before the end or just
	// after.
	stopped bool
	// signals are those somebody had Docker send, with the last time of each.
	signals map[int]time.Time
	// missed is how many rounds in a row did not have it.
	missed int
}

type end struct {
	at   time.Time
	code int
	// since is when it began to count: at, or the last change of its Stack.
	since time.Time
}

func (l *life) start(at time.Time) { *l = life{started: at} }

// orders are the signals an app takes as an order, to read its configuration
// again for example: SIGHUP, SIGUSR1, SIGUSR2 and SIGWINCH.
var orders = []int{1, 10, 12, 28}

// asked tells whether somebody asked for the end. The exit code cannot tell: it is
// the same when a process kills itself.
func (l *life) asked() bool {
	if l.stopped {
		return true
	}
	for signal, at := range l.signals {
		// The time an app may take to end, and that of two events told together.
		if took := l.end.at.Sub(at); took > time.Minute || took < -time.Second {
			continue
		}
		if !slices.Contains(orders, signal) || l.end.code == 128+signal {
			return true
		}
	}
	return false
}

// Events gives Docker's events to each, as docker.Client.Events.
type Events func(ctx context.Context, since time.Time, each func(docker.Event)) error

// held is how long a stream lasts when Docker and the socket proxy work.
const held = time.Minute

// Follow follows Docker's events until ctx ends. A stream that breaks is taken up
// again where it broke: at once if it had held, after a pause otherwise.
func (t *Tracker) Follow(ctx context.Context, events Events, pause time.Duration) {
	var since time.Time
	failing := false
	for {
		opened := time.Now()
		err := events(ctx, since, func(e docker.Event) {
			since = e.At
			t.happened(e)
		})
		if ctx.Err() != nil {
			return
		}
		if since.IsZero() {
			since = opened
		}
		if time.Since(opened) > held {
			failing = false
			continue
		}
		if !failing {
			failing = true
			t.log.Warn("the events of Docker cannot be followed: why a container ends is not known until they are", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

func (t *Tracker) happened(e docker.Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	l := t.life(e.ID)
	switch e.Action {
	case docker.EventStart:
		l.start(e.At)
	case docker.EventKill:
		if l.signals == nil {
			l.signals = map[int]time.Time{}
		}
		l.signals[e.Signal] = e.At
	case docker.EventStop:
		l.stopped = true
	case docker.EventDie:
		l.end = &end{at: e.At, code: e.ExitCode, since: e.At}
	}
}

func (t *Tracker) life(id string) *life {
	l := t.lives[id]
	if l == nil {
		l = &life{}
		t.lives[id] = l
	}
	return l
}

// Changing says that Marineris changes a Stack, until the function returned is
// called: what ends meanwhile is no failure.
func (t *Tracker) Changing(stack string) (done func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.changing[stack]++
	return sync.OnceFunc(func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.changing[stack]--; t.changing[stack] == 0 {
			delete(t.changing, stack)
		}
		t.changed[stack] = true
	})
}

// Rename gives what is known of the services of a Stack to its new name.
func (t *Tracker) Rename(from, to string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for n, stack := range t.seen {
		if n.Stack == from {
			delete(t.seen, n)
			t.seen[Name{to, n.Name}] = to
		} else if stack == from { // a container without a service
			t.seen[n] = to
		}
	}
}

// Round tells how every service is, from the list of the containers at that time.
// updating are the Stacks with an Update that waits or runs.
//
// A service that is down is only told once it has been for long enough. Until then,
// and until one that is back has run for long enough, it is Unread: its Alert stays
// as it is, and none opens. What is of a type that is not watched is not wrong.
func (t *Tracker) Round(at time.Time, containers []docker.Container, updating map[string]bool, watches func(alertType string) bool) []alerts.Finding {
	t.mu.Lock()
	defer t.mu.Unlock()
	busy := t.changed
	t.changed = map[string]bool{}
	maps.Copy(busy, updating)
	for stack := range t.changing {
		busy[stack] = true
	}

	found := map[Name]alerts.Finding{}
	seen := map[Name]string{}
	listed := map[string]bool{}
	for _, c := range containers {
		listed[c.ID] = true
		if c.System || c.Helper {
			continue
		}
		n, l := nameOf(c), t.life(c.ID)
		seen[n] = c.Stack
		f := t.judge(l, at, c)
		if f.Level != "" && !watches(f.Type) {
			f = alerts.Finding{}
		}
		if busy[c.Stack] {
			f = alerts.Finding{Unread: true}
			if l.end != nil {
				l.end.since = at
			}
		}
		if before, more := found[n]; more {
			f = worst(before, f)
		}
		f.Subject = n.String()
		found[n] = f
	}
	// Between its former container and the new one, a service has none.
	for n, stack := range t.seen {
		if _, there := found[n]; !there && busy[stack] {
			seen[n], found[n] = stack, alerts.Finding{Subject: n.String(), Unread: true}
		}
	}
	t.seen = seen
	t.forget(listed)
	return slices.SortedFunc(maps.Values(found), func(a, b alerts.Finding) int { return strings.Compare(a.Subject, b.Subject) })
}

// judge tells how one container is.
func (t *Tracker) judge(l *life, at time.Time, c docker.Container) alerts.Finding {
	tooEarly := alerts.Finding{Unread: true}
	if c.State == "running" || c.State == "paused" {
		switch {
		case l.end != nil && l.end.at.Before(at):
			// The list is more recent than at: it runs again, and the event is missing.
			l.start(at)
		case l.end != nil: // since the list
			return tooEarly
		case l.started.IsZero():
			l.started = at
		}
		if at.Sub(l.started) < t.steadyAfter {
			return tooEarly
		}
		return alerts.Finding{}
	}
	switch {
	case l.end == nil: // never started, or nobody saw why it ended
		return tooEarly
	case l.end.code == 0 || l.asked():
		return alerts.Finding{}
	case at.Sub(l.end.since) < t.stoppedAfter:
		return tooEarly
	}
	return alerts.Finding{Type: Stopped, Level: store.AlertCritical, Figures: store.AlertFigures{Stack: c.Stack, ExitCode: l.end.code}}
}

// worst is the state of a service with several containers.
func worst(a, b alerts.Finding) alerts.Finding {
	if a.Level != "" || b.Level == "" && a.Unread {
		return a
	}
	return b
}

// forget drops the containers that are gone. One made since the list may already
// have events: it is there at the next round.
func (t *Tracker) forget(listed map[string]bool) {
	for id, l := range t.lives {
		if listed[id] {
			l.missed = 0
		} else if l.missed++; l.missed > 1 {
			delete(t.lives, id)
		}
	}
}
