// Package services follows the services of the server, the containers outside the
// Stacks included, and tells those that stopped without being asked to, restart in
// a loop or stay unhealthy. It holds the times the Alerts cannot know: since when a
// service is down, or runs again.
package services

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/photonring/marineris-server/internal/alerts"
	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
)

// The types of the Alerts of a service, which has one at a time.
const (
	Stopped   = "service_stopped" // it ended by itself
	Looping   = "service_looping" // it ends again and again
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

// Among gives the containers of the service, by name, without Marineris's own.
func (n Name) Among(containers []docker.Container) []docker.Container {
	var out []docker.Container
	for _, c := range containers {
		if !c.System && !c.Helper && nameOf(c) == n {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b docker.Container) int { return strings.Compare(a.Name, b.Name) })
	return out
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
	log    *slog.Logger
	docker Docker
	store  Store
	// badAfter is how long a service may be down, or unhealthy: one that is back
	// before then only restarted. steadyAfter is how long it has to run, and not be
	// unhealthy, for its Alert to close. loopWithin is how close together
	// loopEnds ends are a loop.
	badAfter, steadyAfter, loopWithin time.Duration

	mu sync.Mutex
	// lives are the containers, by ID.
	lives map[string]*life
	// saved is what the store has of them; nil until it is read.
	saved map[string]store.ContainerState
	// failing: the store could not be written the last time.
	failing bool
	// seen are the services of the last round, with their Compose project.
	seen map[Name]string
	// changing counts the changes Marineris is making to each Stack, and changed
	// has those that ended since the last round.
	changing map[string]int
	changed  map[string]bool
}

// loopEnds is how many ends not asked for make a loop.
const loopEnds = 3

// Docker tells what the list of the containers does not.
type Docker interface {
	// Events gives what happens to each, as docker.Client.Events.
	Events(ctx context.Context, since time.Time, each func(docker.Event)) error
	Inspect(ctx context.Context, ref string) (*docker.Detail, error)
	Volumes(ctx context.Context) ([]docker.Volume, error)
}

// Store keeps what was last seen of the containers over a restart.
type Store interface {
	ContainerStates(ctx context.Context) (map[string]store.ContainerState, error)
	SaveContainerStates(ctx context.Context, changed map[string]store.ContainerState, gone []string) error
}

// New returns a Tracker. The grace is how long a service may be down or unhealthy,
// two minutes; the other times follow it, and are shorter in the tests that shorten
// it.
func New(log *slog.Logger, d Docker, s Store, grace time.Duration) *Tracker {
	return &Tracker{log: log, docker: d, store: s, badAfter: grace, steadyAfter: grace * 5 / 2, loopWithin: grace * 5,
		lives: map[string]*life{}, changing: map[string]int{}, changed: map[string]bool{}}
}

// life is what is known of a container.
type life struct {
	// listed: a round found it, and it is not one of Marineris's. Nothing is kept of
	// the others.
	listed bool
	// missed is how many rounds in a row did not have it.
	missed int
	// ran: it was seen running, now or before.
	ran bool
	// ends are the last ones that count for a loop, before the present end.
	ends []end
	// failing is the type of what critical was last told of it, until it has run for
	// long enough.
	failing string
	run
}

// run is what is known of a container since its last start.
type run struct {
	started time.Time // zero when not known
	end     *end      // nil while it runs, or when nobody saw it end
	// lost is since when it no longer runs, when nobody saw it end.
	lost time.Time
	// stopped: a stop was asked for. Docker tells it just before the end or just
	// after.
	stopped bool
	// signals are those somebody had Docker send, with the last time of each.
	signals map[int]time.Time
	// exhausted is when it last was out of memory. One of its processes may have
	// been ended then, and the container only later.
	exhausted time.Time
	// unmounted is the volume of the Network share for which Docker could not start
	// it, "" when that is not why it does not run; refused is since when that counts.
	unmounted string
	refused   time.Time
	// read is when Docker last told how it is; silent, since when it does not
	// answer about it, zero when it does.
	read, silent time.Time
	// unhealthy is since when it is, zero when it is not; wasUnhealthy, when it last
	// was.
	unhealthy, wasUnhealthy time.Time
}

type end struct {
	at   time.Time
	code int
	// since is when it began to count: at, or the last change of its Stack.
	since time.Time
	// restarting: Docker starts it again by itself.
	restarting  bool
	outOfMemory bool
	// unseen: nobody saw it end, only that it no longer runs.
	unseen bool
	// changed: it ended while Marineris changed its Stack.
	changed bool
	// before: it was seen by a Marineris that stopped since. The container may have
	// run and ended again meanwhile.
	before bool
}

func (l *life) start(at time.Time) {
	switch {
	case l.end == nil:
	case l.over():
		l.ends = nil
	default:
		l.ends = l.counted()
	}
	l.ran, l.run = true, run{started: at}
}

// over tells whether the end is no failure: somebody asked for it, or the task is
// done. One that ends with code 0 only to be started again by Docker is not done.
func (l *life) over() bool {
	switch {
	case l.asked(), l.end.code == 0 && !l.end.restarting:
		return true
	}
	// What "docker stop" gives most often, when nobody saw whether it was one.
	return l.end.unseen && (l.end.code == 130 || l.end.code == 143)
}

// counted are the last ends that count for a loop, the present one included.
func (l *life) counted() []end {
	out := slices.Clone(l.ends)
	if l.end != nil && !l.end.unseen && !l.end.changed && !l.over() {
		out = append(out, l.told())
	}
	return out[max(0, len(out)-loopEnds):]
}

// told is the present end, with whether the memory was exhausted.
func (l *life) told() end {
	e := *l.end
	e.outOfMemory = e.outOfMemory || e.near(l.exhausted)
	return e
}

// near tells whether something happened just before the end: the time an app may
// take to end, and that of two events told together.
func (e *end) near(at time.Time) bool {
	took := e.at.Sub(at)
	return took <= time.Minute && took >= -time.Second
}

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
		if !l.end.near(at) {
			continue
		}
		if !slices.Contains(orders, signal) || l.end.code == 128+signal {
			return true
		}
	}
	return false
}

// held is how long a stream lasts when Docker and the socket proxy work.
const held = time.Minute

// Follow follows Docker's events until ctx ends. A stream that breaks is taken up
// again where it broke: at once if it had held, after a pause otherwise. Each event is
// also given to others, which must not wait.
func (t *Tracker) Follow(ctx context.Context, pause time.Duration, others func(docker.Event)) {
	var since time.Time
	failing := false
	for {
		opened := time.Now()
		err := t.docker.Events(ctx, since, func(e docker.Event) {
			since = e.At
			t.happened(e)
			others(e)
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
	case docker.EventOOM:
		l.exhausted = e.At
	case docker.EventDie:
		l.end = &end{at: e.At, code: e.ExitCode, since: e.At, restarting: e.Restarting}
	}
	// At once: Marineris may itself be the next to stop.
	if l.listed {
		t.save()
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
// updating are the Stacks with an Update that waits or runs. A type of Alert
// that watches refuses is skipped: a service then shows the next of its problems.
//
// A problem is only told once it has lasted. Until then, and until a service that is
// back has run for long enough, it is Unread: its Alert stays as it is, and none
// opens. An error says that nothing is known of any.
func (t *Tracker) Round(ctx context.Context, at time.Time, containers []docker.Container, updating map[string]bool, watches func(alertType string) bool) ([]alerts.Finding, error) {
	if err := t.load(ctx); err != nil {
		return nil, err
	}
	t.setBack(at)
	t.ask(ctx, at, containers, updating)
	t.mu.Lock()
	defer t.mu.Unlock()
	busy := t.changed
	t.changed = map[string]bool{}
	maps.Copy(busy, updating)
	for stack := range t.changing {
		busy[stack] = true
	}

	found := map[Name]state{}
	seen := map[Name]string{}
	there := map[string]bool{}
	for _, c := range containers {
		there[c.ID] = true
		if c.System || c.Helper {
			continue
		}
		n, l := nameOf(c), t.life(c.ID)
		seen[n], l.listed = c.Stack, true
		now := t.judge(l, at, c, watches)
		if busy[c.Stack] {
			now = unknown
			l.change(at)
		} else {
			switch {
			case now.Level == store.AlertCritical:
				l.failing = now.Type
			case !now.failing:
				l.failing = ""
			}
		}
		if before, more := found[n]; !more || now.rank() > before.rank() {
			found[n] = now
		}
	}
	// Between its former container and the new one, a service has none.
	for n, stack := range t.seen {
		if _, there := found[n]; !there && busy[stack] {
			seen[n], found[n] = stack, unknown
		}
	}
	t.seen = seen
	t.forget(there)
	t.save()
	out := make([]alerts.Finding, 0, len(found))
	for n, s := range found {
		s.Subject = n.String()
		out = append(out, s.Finding)
	}
	slices.SortFunc(out, func(a, b alerts.Finding) int { return strings.Compare(a.Subject, b.Subject) })
	return out, nil
}

// setBack brings what is later than a round back to its time: the clock was set
// back, or it happened since the containers were listed.
func (t *Tracker) setBack(at time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, l := range t.lives {
		l.setBack(at)
	}
}

func (l *life) setBack(at time.Time) {
	// The ends keep their distances, as do the signals and the lack of memory that
	// explain them.
	var by time.Duration
	for _, e := range l.ends {
		by = max(by, e.at.Sub(at))
	}
	if l.end != nil {
		by = max(by, l.end.at.Sub(at))
	}
	back := func(when *time.Time, by time.Duration) {
		if !when.After(at) {
			return
		}
		if *when = when.Add(-by); when.After(at) {
			*when = at
		}
	}
	for i := range l.ends {
		back(&l.ends[i].at, by)
	}
	if l.end != nil {
		back(&l.end.at, by)
		back(&l.end.since, 0)
	}
	for signal, when := range l.signals {
		back(&when, by)
		l.signals[signal] = when
	}
	back(&l.exhausted, by)
	for _, since := range []*time.Time{&l.started, &l.lost, &l.refused, &l.read, &l.silent, &l.unhealthy, &l.wasUnhealthy} {
		back(since, 0)
	}
}

// asking is how long Docker has to answer the questions of a round.
const asking = 3 * time.Second

// ask asks Docker about the containers that do not run: how those ended that nobody
// saw end, once their events have had the time to come, and which could not be
// started for a Network share. What it does not answer is asked again at the next
// round. All are asked at the same time: Docker answers nothing about a container
// while it mounts its volumes, for three minutes when a machine is silent.
func (t *Tracker) ask(ctx context.Context, at time.Time, containers []docker.Container, updating map[string]bool) {
	ctx, cancel := context.WithTimeout(ctx, asking)
	defer cancel()
	volumes := sync.OnceValues(func() ([]docker.Volume, error) { return t.docker.Volumes(ctx) })
	var questions sync.WaitGroup
	for _, c := range containers {
		if c.System || c.Helper || runs(c) || c.State == restarting || !t.due(c, at, updating) {
			continue
		}
		questions.Go(func() {
			d, err := t.docker.Inspect(ctx, c.ID)
			unmounted := ""
			if err == nil && d.Error != "" {
				var all []docker.Volume
				if all, err = volumes(); err == nil {
					v, _ := stacks.ShareNotMounted(d.Error, all)
					unmounted = v.Name
				}
			}
			t.mu.Lock()
			defer t.mu.Unlock()
			l := t.life(c.ID)
			switch {
			case err != nil && (ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded)):
				if l.silent.IsZero() {
					l.silent = at
				}
			case err != nil:
				l.silent = time.Time{}
			default:
				t.learn(l, at, d, unmounted)
			}
		})
	}
	questions.Wait()
}

// due tells whether to ask Docker about a container that does not run: at once, then
// from time to time, since nothing tells of a start that fails. Not while Marineris
// changes its Stack.
func (t *Tracker) due(c docker.Container, at time.Time, updating map[string]bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	l := t.life(c.ID)
	lost := t.lost(l, at)
	if updating[c.Stack] || t.changing[c.Stack] > 0 || t.changed[c.Stack] {
		return false
	}
	return lost || !l.silent.IsZero() || l.read.IsZero() || at.Sub(l.read) >= t.badAfter/2
}

// learn keeps what Docker told of a container that did not run when it was listed.
func (t *Tracker) learn(l *life, at time.Time, d *docker.Detail, unmounted string) {
	l.silent = time.Time{}
	if runs(d.Container) || d.State == restarting {
		return
	}
	l.read = at
	if unmounted != l.unmounted {
		l.unmounted, l.refused = unmounted, at
	}
	switch {
	case !t.lost(l, at):
	case l.end == nil:
		l.end = &end{at: l.lost, since: l.lost, code: d.ExitCode, unseen: true}
	case l.end.code == d.ExitCode:
		l.end.before = false
	default:
		l.end = &end{at: at, since: at, code: d.ExitCode, unseen: true}
	}
}

// lost tells whether Docker has to be asked how a container that does not run ended.
func (t *Tracker) lost(l *life, at time.Time) bool {
	if l.end != nil {
		return l.end.before && !l.over()
	}
	if l.ran && l.lost.IsZero() {
		l.lost = at
	}
	return l.ran && at.Sub(l.lost) >= t.badAfter
}

const restarting = "restarting" // it waits for Docker to start it again

func runs(c docker.Container) bool { return c.State == "running" || c.State == "paused" }

// change has nothing count that happened until now: Marineris changes its Stack.
func (l *life) change(at time.Time) {
	l.ends = nil
	if l.end != nil {
		l.end.since, l.end.changed = at, true
	}
	if !l.lost.IsZero() {
		l.lost = at
	}
	l.refused, l.read, l.silent = at, time.Time{}, time.Time{}
	if !l.unhealthy.IsZero() {
		l.unhealthy = at
	}
}

// state is how a container is, or a service.
type state struct {
	alerts.Finding
	// failing: something critical is not over yet, even if nothing is told of it now.
	failing bool
}

var unknown = state{Finding: alerts.Finding{Unread: true}}

// rank orders the states: a service with several containers is as the worst of them.
// A warning about one does not lower the critical Alert of another that is not steady
// yet.
func (s state) rank() int {
	switch {
	case s.Level == store.AlertCritical:
		return 4
	case s.failing:
		return 3
	case s.Level != "":
		return 2
	case s.Unread:
		return 1
	}
	return 0
}

// judge tells how one container is.
func (t *Tracker) judge(l *life, at time.Time, c docker.Container, watches func(string) bool) state {
	if runs(c) {
		return t.judgeRunning(l, at, c, watches)
	}
	tooEarly := state{alerts.Finding{Unread: true}, l.failing != "" && watches(l.failing)}
	switch {
	case l.unmounted != "" && at.Sub(l.refused) >= t.badAfter && watches(Stopped):
		return state{alerts.Finding{Type: Stopped, Level: store.AlertCritical,
			Figures: store.AlertFigures{Stack: c.Stack, Container: c.Name, Share: l.unmounted}}, true}
	case l.unmounted != "": // whatever it ended with before
		return tooEarly
	case !l.silent.IsZero() && at.Sub(l.silent) < 2*t.badAfter: // Docker may be mounting its share
		return tooEarly
	case l.end != nil && l.end.before && l.read.IsZero():
		return tooEarly
	}
	if l.end == nil || l.end.before && !l.over() { // never ran, or Docker is still to be asked
		return tooEarly
	}
	down := at.Sub(l.end.since) >= t.badAfter
	loop, looping := t.loop(l, c)
	switch {
	case l.over(), l.end.code == 0 && down && c.State != restarting:
		return state{}
	case down && c.State != restarting && watches(Stopped):
		return critical(Stopped, c, l.told())
	case looping && watches(Looping):
		return loop
	}
	return tooEarly
}

func (t *Tracker) judgeRunning(l *life, at time.Time, c docker.Container, watches func(string) bool) state {
	failing := l.failing != "" && watches(l.failing)
	switch {
	case l.end != nil && !l.end.at.Before(at): // since the list
		return state{alerts.Finding{Unread: true}, failing}
	case l.end != nil, !l.lost.IsZero(), !l.read.IsZero(), !l.silent.IsZero():
		// The list is more recent than at: it runs again, and the event is missing.
		l.start(at)
	case l.started.IsZero():
		l.ran, l.started = true, at
	}
	if c.Health != "unhealthy" {
		l.unhealthy = time.Time{}
	} else {
		if l.wasUnhealthy = at; l.unhealthy.IsZero() {
			l.unhealthy = at
		}
	}
	steady := at.Sub(l.started) >= t.steadyAfter
	loop, looping := t.loop(l, c)
	switch {
	case steady:
	case looping && watches(Looping):
		return loop
	case failing:
		return state{alerts.Finding{Unread: true}, true}
	}
	if watches(Unhealthy) && !l.wasUnhealthy.IsZero() {
		if !l.unhealthy.IsZero() && at.Sub(l.unhealthy) >= t.badAfter {
			return state{Finding: alerts.Finding{Type: Unhealthy, Level: store.AlertWarning, Figures: store.AlertFigures{Stack: c.Stack, Container: c.Name}}}
		}
		steady = steady && at.Sub(l.wasUnhealthy) >= t.steadyAfter
	}
	if !steady {
		return unknown
	}
	return state{}
}

// loop tells whether the last ends of a container are a loop.
func (t *Tracker) loop(l *life, c docker.Container) (state, bool) {
	ends := l.counted()
	if len(ends) < loopEnds || ends[loopEnds-1].at.Sub(ends[0].at) > t.loopWithin {
		return state{}, false
	}
	return critical(Looping, c, ends[loopEnds-1]), true
}

func critical(kind string, c docker.Container, e end) state {
	return state{alerts.Finding{Type: kind, Level: store.AlertCritical,
		Figures: store.AlertFigures{Stack: c.Stack, Container: c.Name, ExitCode: e.code, OutOfMemory: e.outOfMemory, Unseen: e.unseen}}, true}
}

// forget drops the containers that are gone. One made since the list may already
// have events: it is there at the next round.
func (t *Tracker) forget(there map[string]bool) {
	for id, l := range t.lives {
		if there[id] {
			l.missed = 0
		} else if l.missed++; l.missed > 1 {
			delete(t.lives, id)
		}
	}
}

// load reads once what a former Marineris saw. The events that came since know better.
func (t *Tracker) load(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.saved != nil {
		return nil
	}
	saved, err := t.store.ContainerStates(ctx)
	if err != nil {
		return err
	}
	t.saved = map[string]store.ContainerState{}
	for id, was := range saved {
		t.saved[id] = was
		l := t.life(id)
		l.ran, l.listed = true, true
		if was.State == store.ContainerRunning || l.end != nil || !l.started.IsZero() {
			continue
		}
		l.end = &end{at: was.EndedAt, since: was.EndedAt, code: was.ExitCode, outOfMemory: was.OutOfMemory, unseen: was.Unseen, before: true}
		l.stopped = l.stopped || was.State == store.ContainerStopped
	}
	return nil
}

// lastSeen is what the store keeps of a container; false for one that nobody saw
// running.
func (l *life) lastSeen() (store.ContainerState, bool) {
	switch {
	case !l.listed || !l.ran && l.end == nil:
		return store.ContainerState{}, false
	case l.end == nil:
		return store.ContainerState{State: store.ContainerRunning}, true
	}
	e := l.told()
	out := store.ContainerState{State: store.ContainerEnded, ExitCode: e.code, OutOfMemory: e.outOfMemory, Unseen: e.unseen, EndedAt: e.at.UTC().Round(0)}
	if l.asked() {
		out.State = store.ContainerStopped
	}
	return out, true
}

// save writes what the store does not have yet. What fails is tried again with the
// next change or round.
func (t *Tracker) save() {
	if t.saved == nil {
		return
	}
	now, changed := map[string]store.ContainerState{}, map[string]store.ContainerState{}
	for id, l := range t.lives {
		if s, ok := l.lastSeen(); ok {
			if now[id] = s; t.saved[id] != s {
				changed[id] = s
			}
		}
	}
	var gone []string
	for id := range t.saved {
		if _, there := now[id]; !there {
			gone = append(gone, id)
		}
	}
	if len(changed)+len(gone) == 0 {
		return
	}
	// Also while Marineris stops.
	err := t.store.SaveContainerStates(context.Background(), changed, gone)
	if err == nil {
		t.saved = now
	} else if !t.failing {
		t.log.Error("what was last seen of the services cannot be written in the database: they are followed from memory until it works again", "err", err)
	}
	t.failing = err != nil
}
