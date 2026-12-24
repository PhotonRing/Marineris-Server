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

// networkElsewhere is nil for a subject with a network of its own, or not known.
func (h *History) networkElsewhere(s subject) *Elsewhere {
	all := h.elsewhere.Load()
	if all == nil {
		return nil
	}
	if e, ok := (*all)[s]; ok {
		return &e
	}
	return nil
}

// keepNetworks keeps what a round found out. Of the projects renamed or deleted
// since it began, what was known stays: moveNetworks has corrected it.
func (h *History) keepNetworks(found map[subject]Elsewhere) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s, e := range found {
		if h.moved[s.project] {
			delete(found, s)
		} else if h.moved[e.Stack] {
			e.Stack, e.Service = "", ""
			found[s] = e
		}
	}
	if before := h.elsewhere.Load(); before != nil {
		for s, e := range *before {
			if h.moved[s.project] {
				found[s] = e
			}
		}
	}
	h.elsewhere.Store(&found)
}

// moveNetworks gives what is known of a project to its new name, "" when it is
// deleted. The caller holds h.mu.
func (h *History) moveNetworks(from, to string) {
	before := h.elsewhere.Load()
	if before == nil {
		return
	}
	after := map[subject]Elsewhere{}
	for s, e := range *before {
		switch {
		case e.Stack == from && to != "":
			e.Stack = to
		case e.Stack != "" && (e.Stack == from || e.Stack == to):
			e.Stack, e.Service = "", "" // of a project that is gone
		}
		if s.kind == kindService {
			if s.project == to || (s.project == from && to == "") {
				continue
			}
			if s.project == from {
				s.project = to
			}
		}
		after[s] = e
	}
	h.elsewhere.Store(&after)
}

// networksElsewhere finds the subjects of which no container has a network of its
// own. Those that run decide, or all of them when none does. When they differ,
// the first one by name is told.
func networksElsewhere(all []docker.Container) map[subject]Elsewhere {
	bySubject := map[subject][]docker.Container{}
	for _, c := range all {
		if !c.Helper {
			bySubject[subjectOf(c)] = append(bySubject[subjectOf(c)], c)
		}
	}
	out := map[subject]Elsewhere{}
	for s, containers := range bySubject {
		if slices.ContainsFunc(containers, runs) {
			containers = slices.DeleteFunc(containers, func(c docker.Container) bool { return !runs(c) })
		}
		if !slices.ContainsFunc(containers, hasOwnNetwork) {
			first := slices.MinFunc(containers, func(a, b docker.Container) int { return cmp.Compare(a.Name, b.Name) })
			out[s] = elsewhereOf(first, all)
		}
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
