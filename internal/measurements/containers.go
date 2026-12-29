package measurements

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
)

// Containers is Docker, asked at each round what the containers use.
type Containers interface {
	// List has neither the holders of volumes (docker.IsHolder), nor an order.
	List(ctx context.Context) ([]docker.Container, error)
	Usage(ctx context.Context, id string) (docker.Usage, error)
}

const (
	// The time Docker has to list the containers, then to answer for each one,
	// and for all of it: the server is measured whatever Docker does, and the
	// next round has to find its time (a disk may take two seconds before).
	listTimeout       = 3 * time.Second
	usageTimeout      = 2 * time.Second
	containersTimeout = 7 * time.Second
	// How many containers are asked at the same time.
	usagesAtOnce = 4
)

// subject is whose history it is. The first two exist from the start, under a
// fixed id (theServer, dataDisk); the others get one at their first sample.
type subject struct {
	kind kind
	// project is the Compose project of a service, "" for the other kinds.
	project string
	name    string // "" for the first two
}

type kind string

const (
	kindServer kind = "server"
	kindData   kind = "data" // the disk of the data
	kindDisk   kind = "disk" // another disk, by the name it is given
	// A service of a Compose project, whether or not it is a Stack.
	kindService kind = "service"
	// A container that Compose did not make, by its name.
	kindContainer kind = "container"
)

// subjectOf tells whose history a container adds to: that of its service, which
// outlives it.
func subjectOf(c docker.Container) subject {
	if c.Stack != "" && c.Service != "" {
		return subject{kindService, c.Stack, c.Service}
	}
	return subject{kindContainer, "", c.Name}
}

// runs: a paused one still holds its memory. Of a stopped one, Docker gives zeros.
func runs(c docker.Container) bool { return c.State == "running" || c.State == "paused" }

// used is what the containers of a subject used, added up. A figure that is not
// known for one of them is not known for all: a sum without it would look like a
// drop.
type used struct {
	cpu, memory *float64
	// limit is nil when one of them has no limit; it is known with memory.
	limit *float64
	// ownNetwork: one of them has a network of its own. Those that have none are
	// left out of netIn and netOut, in bytes per second.
	ownNetwork    bool
	netIn, netOut *float64
}

func (u used) and(o used) used {
	sum := used{cpu: plus(u.cpu, o.cpu), memory: plus(u.memory, o.memory), limit: plus(u.limit, o.limit)}
	switch {
	case !o.ownNetwork:
		sum.ownNetwork, sum.netIn, sum.netOut = u.ownNetwork, u.netIn, u.netOut
	case !u.ownNetwork:
		sum.ownNetwork, sum.netIn, sum.netOut = true, o.netIn, o.netOut
	default:
		sum.ownNetwork, sum.netIn, sum.netOut = true, plus(u.netIn, o.netIn), plus(u.netOut, o.netOut)
	}
	return sum
}

// readContainers measures the containers that run. It keeps the counters of each
// for the next round, until it is gone or stopped. It also gives the list as Docker
// gave it, or why it did not.
func (h *History) readContainers(ctx context.Context, serverMemory *uint64) (list []docker.Container, uses map[subject]used, err error) {
	ctx, cancel := context.WithTimeout(ctx, containersTimeout)
	defer cancel()
	all, err := h.listContainers(ctx)
	h.reportDocker(ctx, err)
	if err != nil {
		return nil, nil, err
	}
	var running []docker.Container
	for _, c := range all {
		if !c.Helper && runs(c) {
			running = append(running, c)
		}
	}
	h.keepSeen(look(all))
	now := h.usages(ctx, running)

	out := map[subject]used{}
	counters := map[string]docker.Usage{}
	for _, c := range running {
		before, known := h.counters[c.ID]
		u, answered := now[c.ID]
		var one used
		if answered {
			counters[c.ID] = u
			one = useOf(u, serverMemory)
			if known {
				one.cpu = cpuShare(before, u)
			}
			// In the namespace of another container, Docker gives the counters of that one.
			if known && hasOwnNetwork(c) {
				one.netIn, one.netOut = netRates(before, u)
			}
		} else if known {
			counters[c.ID] = before // its next answer covers the time since then
		}
		one.ownNetwork = hasOwnNetwork(c)
		s := subjectOf(c)
		if others, more := out[s]; more {
			one = others.and(one)
		}
		out[s] = one
	}
	h.counters = counters
	return all, out, nil
}

// recordUse keeps what the containers of a subject used. Of their memory limit,
// only the last one matters: it is with the subject.
func recordUse(ctx context.Context, tx *sql.Tx, s subject, slot int64, u used) error {
	if u.cpu == nil && u.memory == nil && u.netIn == nil {
		return nil
	}
	id, err := subjectID(ctx, tx, s)
	if err != nil {
		return err
	}
	if u.memory != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE subjects SET memory_limit = :limit WHERE id = :id AND memory_limit IS NOT :limit`,
			sql.Named("limit", u.limit), sql.Named("id", id)); err != nil {
			return err
		}
	}
	return record(ctx, tx, id, slot, map[figure]*float64{cpu: u.cpu, memory: u.memory, netIn: u.netIn, netOut: u.netOut})
}

func (h *History) listContainers(ctx context.Context) ([]docker.Container, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	return h.containers.List(ctx)
}

// usages asks for the usage of containers, a few at a time, by ID. One that does
// not answer in time is not in the result.
func (h *History) usages(ctx context.Context, containers []docker.Container) map[string]docker.Usage {
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		out  = map[string]docker.Usage{}
		next = make(chan docker.Container)
	)
	for range min(usagesAtOnce, len(containers)) {
		wg.Go(func() {
			for c := range next {
				one, cancel := context.WithTimeout(ctx, usageTimeout)
				u, err := h.containers.Usage(one, c.ID)
				cancel()
				if err != nil {
					// Often one that stopped since the list.
					h.log.Debug("a container was not measured", "container", c.Name, "err", err)
					continue
				}
				mu.Lock()
				out[c.ID] = u
				mu.Unlock()
			}
		})
	}
	for _, c := range containers {
		next <- c
	}
	close(next)
	wg.Wait()
	return out
}

// reportDocker logs once that the containers cannot be listed, until they can.
func (h *History) reportDocker(ctx context.Context, err error) {
	switch {
	case errors.Is(ctx.Err(), context.Canceled): // Marineris is stopping
	case err != nil && !h.dockerFailing:
		h.dockerFailing = true
		h.log.Warn("Docker does not answer: the containers are not measured until it does", "err", err)
	case err == nil && h.dockerFailing:
		h.dockerFailing = false
		h.log.Info("Docker answers: the containers are measured again")
	}
}

// useOf is what a container uses now, without its processor and its network:
// they take two samples.
func useOf(u docker.Usage, serverMemory *uint64) used {
	var out used
	if u.Memory == 0 {
		return out // the kernel does not count it
	}
	out.memory = number(&u.Memory)
	// Docker gives the server's memory when there is no limit.
	if u.MemoryLimit > 0 && serverMemory != nil && u.MemoryLimit < *serverMemory {
		out.limit = number(&u.MemoryLimit)
	}
	return out
}

// cpuShare is the share of all the processors a container used between two
// samples, in percent. After a restart its counter is lower, and nothing is
// known; if it already went past the former one, the share is too low, never a
// peak.
func cpuShare(before, now docker.Usage) *float64 {
	if now.CPU < before.CPU || now.SystemCPU <= before.SystemCPU {
		return nil
	}
	share := 100 * float64(now.CPU-before.CPU) / float64(now.SystemCPU-before.SystemCPU)
	return &share
}

func plus(a, b *float64) *float64 {
	if a == nil || b == nil {
		return nil
	}
	sum := *a + *b
	return &sum
}
