package measurements

import (
	"cmp"
	"slices"
	"strings"

	"github.com/photonring/marineris-server/internal/docker"
)

// Elsewhere tells where the traffic of a service without a network of its own is
// counted: Docker gives no figure for it, or those of the other container.
type Elsewhere struct {
	Uses NetworkUsed `json:"uses"`
	// Container is the name of the container whose network is used, and Stack and
	// Service are its Compose project and service, empty for one of Marineris's.
	// All are empty when it is gone.
	Container string `json:"container,omitempty"`
	Stack     string `json:"stack,omitempty"`
	Service   string `json:"service,omitempty"`
}

// NetworkUsed is whose network a container uses instead of its own.
type NetworkUsed string

const (
	usesServer    NetworkUsed = "server"
	usesContainer NetworkUsed = "container"
	usesNone      NetworkUsed = "none" // it has no network at all
)

// seen is what a round found out about the containers of a subject.
type seen struct {
	// container is the name of one of them, the first of those that count.
	container string
	system    bool // part of Marineris
	running   bool
	elsewhere *Elsewhere // nil with a network of its own; never changed in place
}

// lastSeen is what is known of the containers of a subject, false when it has none.
func (h *History) lastSeen(s subject) (seen, bool) {
	all := h.seen.Load()
	if all == nil {
		return seen{}, false
	}
	one, ok := (*all)[s]
	return one, ok
}

// networkElsewhere is nil for a subject with a network of its own, or not known.
func (h *History) networkElsewhere(s subject) *Elsewhere {
	one, _ := h.lastSeen(s)
	if one.elsewhere == nil {
		return nil
	}
	e := *one.elsewhere
	return &e
}

// of gives the network of a container to another project, "" when that one is not
// known any more.
func (e Elsewhere) of(project string) *Elsewhere {
	e.Stack = project
	if project == "" {
		e.Service = ""
	}
	return &e
}

// keepSeen keeps what a round found out. Of the projects renamed or deleted
// since it began, what was known stays: moveSeen has corrected it.
func (h *History) keepSeen(found map[subject]seen) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s, one := range found {
		if h.moved[s.project] {
			delete(found, s)
		} else if e := one.elsewhere; e != nil && h.moved[e.Stack] {
			one.elsewhere = e.of("")
			found[s] = one
		}
	}
	if before := h.seen.Load(); before != nil {
		for s, one := range *before {
			if h.moved[s.project] {
				found[s] = one
			}
		}
	}
	h.seen.Store(&found)
}

// moveSeen gives what is known of a project to its new name, "" when it is
// deleted. The caller holds h.mu.
func (h *History) moveSeen(from, to string) {
	before := h.seen.Load()
	if before == nil {
		return
	}
	after := map[subject]seen{}
	for s, one := range *before {
		if e := one.elsewhere; e != nil {
			switch {
			case e.Stack == from && to != "":
				one.elsewhere = e.of(to)
			case e.Stack != "" && (e.Stack == from || e.Stack == to):
				one.elsewhere = e.of("") // of a project that is gone
			}
		}
		if s.kind == kindService {
			if s.project == to || (s.project == from && to == "") {
				continue
			}
			if s.project == from {
				s.project = to
			}
		}
		after[s] = one
	}
	h.seen.Store(&after)
}

// look finds the containers of each subject. Those that run count, or all of them
// when none does: a subject has no network of its own when none of these has one.
// When they differ, the first one by name is told.
func look(all []docker.Container) map[subject]seen {
	bySubject := map[subject][]docker.Container{}
	for _, c := range all {
		if !c.Helper {
			bySubject[subjectOf(c)] = append(bySubject[subjectOf(c)], c)
		}
	}
	out := map[subject]seen{}
	for s, containers := range bySubject {
		running := slices.ContainsFunc(containers, runs)
		if running {
			containers = slices.DeleteFunc(containers, func(c docker.Container) bool { return !runs(c) })
		}
		first := slices.MinFunc(containers, func(a, b docker.Container) int { return cmp.Compare(a.Name, b.Name) })
		one := seen{container: first.Name, system: first.System, running: running}
		if !slices.ContainsFunc(containers, hasOwnNetwork) {
			e := elsewhereOf(first, all)
			one.elsewhere = &e
		}
		out[s] = one
	}
	return out
}

const (
	modeServer    = "host"
	modeNone      = "none"
	modeContainer = "container:"
)

func hasOwnNetwork(c docker.Container) bool {
	return c.NetworkMode != modeServer && c.NetworkMode != modeNone && !strings.HasPrefix(c.NetworkMode, modeContainer)
}

// elsewhereOf follows a container without a network of its own to the one that
// has it: this may go through others.
func elsewhereOf(c docker.Container, all []docker.Container) Elsewhere {
	for range all { // never in circles
		ref, shared := strings.CutPrefix(c.NetworkMode, modeContainer)
		switch {
		case c.NetworkMode == modeServer:
			return Elsewhere{Uses: usesServer}
		case c.NetworkMode == modeNone:
			return Elsewhere{Uses: usesNone}
		case !shared && c.System: // no stack, whatever its project is called
			return Elsewhere{Uses: usesContainer, Container: c.Name}
		case !shared:
			return Elsewhere{Uses: usesContainer, Container: c.Name, Stack: c.Stack, Service: c.Service}
		}
		n := slices.IndexFunc(all, func(o docker.Container) bool { return o.ID == ref || o.Name == ref })
		if n < 0 {
			n = slices.IndexFunc(all, func(o docker.Container) bool { return ref != "" && strings.HasPrefix(o.ID, ref) })
		}
		if n < 0 {
			return Elsewhere{Uses: usesContainer}
		}
		c = all[n]
	}
	return Elsewhere{Uses: usesContainer}
}

// netRates is what went through the networks of a container between two samples,
// in bytes per second. After a restart, nothing is known: one of its counters is
// lower, that of the processor included.
func netRates(before, now docker.Usage) (in, out *float64) {
	secs := now.At.Sub(before.At).Seconds()
	if !before.HasNetwork || !now.HasNetwork || secs <= 0 ||
		now.CPU < before.CPU || now.NetIn < before.NetIn || now.NetOut < before.NetOut {
		return nil, nil
	}
	i, o := float64(now.NetIn-before.NetIn)/secs, float64(now.NetOut-before.NetOut)/secs
	return &i, &o
}
