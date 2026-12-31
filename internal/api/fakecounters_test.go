package api

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
)

// fakeCounters is what the containers of the fake Docker use, as the test says
// before each round of measurement: whatever puts them there (the containers
// always listed, fakeDocker.system, the engine's stacks, or runs), they are known
// by their name, and one that is replaced under the same name has another ID.
type fakeCounters struct {
	mu sync.Mutex
	// more are containers of the test's own.
	more []docker.Container
	uses map[string]docker.Usage
	// exits are the exit codes of the containers that ended, by ID.
	exits map[string]int
	// errors is why Docker could not start some of them, by ID; held are those it
	// answers nothing about, as it does while it mounts their volumes.
	errors map[string]string
	held   map[string]bool
	// now is the time of the round under way, which the answers have.
	now time.Time
	// onAsk, when set, is called each time a container is asked, by the round
	// itself.
	onAsk func(name string)
}

func (f *fakeCounters) list() []docker.Container {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.more)
}

// exited has a container of any source end with this code, for who inspects it.
func (f *fakeCounters) exited(id string, code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.exits == nil {
		f.exits = map[string]int{}
	}
	f.exits[id] = code
}

// refused has Docker fail to start a container, which keeps the code it had; hold
// begins or ends a time when it mounts its volumes.
func (f *fakeCounters) refused(id string, code int, why string) {
	f.exited(id, code)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.errors == nil {
		f.errors = map[string]string{}
	}
	f.errors[id] = why
}

func (f *fakeCounters) hold(id string, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.held == nil {
		f.held = map[string]bool{}
	}
	f.held[id] = on
}

func (f *fakeCounters) holds(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.held[id]
}

// inspect returns a container of the test's own, or one that exited has.
func (f *fakeCounters) inspect(all []docker.Container, id string) *docker.Detail {
	f.mu.Lock()
	defer f.mu.Unlock()
	code, ended := f.exits[id]
	for _, c := range append(all, f.more...) {
		if c.ID == id && (ended || slices.ContainsFunc(f.more, func(o docker.Container) bool { return o.ID == id })) {
			return &docker.Detail{Container: c, ExitCode: code, Error: f.errors[id]}
		}
	}
	return nil
}

func (f *fakeDocker) Usage(ctx context.Context, id string) (docker.Usage, error) {
	all, err := f.List(ctx)
	if err != nil {
		return docker.Usage{}, err
	}
	n := slices.IndexFunc(all, func(c docker.Container) bool { return c.ID == id })
	if n < 0 || all[n].State != "running" {
		return docker.Usage{}, docker.ErrNotRunning
	}
	name := all[n].Name
	f.counters.mu.Lock()
	hook := f.counters.onAsk
	u, ok := f.counters.uses[name]
	u.At = f.counters.now
	f.counters.mu.Unlock()
	if hook != nil {
		hook(name)
	}
	if !ok {
		return docker.Usage{}, errors.New("the daemon does not answer for " + name)
	}
	return u, nil
}

// runs adds a container to the server, or replaces the one of that name. It runs
// unless its state says otherwise.
func (m *measured) runs(c docker.Container) {
	c.ID, c.State = cmp.Or(c.ID, c.Name), cmp.Or(c.State, "running")
	f := &m.docker.counters
	f.mu.Lock()
	defer f.mu.Unlock()
	f.more = append(slices.DeleteFunc(f.more, func(o docker.Container) bool { return o.Name == c.Name }), c)
}

// uses gives the counters of a container from now on, by its name.
func (m *measured) uses(name string, u docker.Usage) {
	f := &m.docker.counters
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.uses == nil {
		f.uses = map[string]docker.Usage{}
	}
	f.uses[name] = u
}

// silent: a container does not answer from now on, until uses. All those without
// counters are.
func (m *measured) silent(name string) {
	f := &m.docker.counters
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.uses, name)
}

// gone: a container of the test's own is removed.
func (f *fakeCounters) gone(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.more = slices.DeleteFunc(f.more, func(c docker.Container) bool { return c.Name == name })
}
