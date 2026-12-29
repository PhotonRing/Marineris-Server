// Package measurements measures the server every ten seconds and keeps the
// history, in a SQLite file of its own (docs/adr/0001). Nothing else opens that
// file, and losing it is harmless.
package measurements

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/sysinfo"
)

// step is the time between two rounds of measurement. A sample is kept under
// the multiple of step nearest to its round.
const step = 10 * time.Second

// Series is one figure over a Period, up to the last round.
type Series struct {
	Start time.Time `json:"start"`
	Step  int       `json:"step"` // seconds between two values
	// Values has nil where nothing was measured. Each is the average of the
	// step that begins at its time; the last step may still be under way.
	Values []*float64 `json:"values"`

	Current *float64 `json:"current"` // at the last round
	Average *float64 `json:"average"`
	// Highest is that of the rows the Period is read from: over 7 or 90 days, it
	// is an average of 1 or 15 minutes.
	Highest *float64 `json:"highest"`
}

// Server is the history of the whole server.
type Server struct {
	CPU    Series `json:"cpu"`    // percent of all the processors
	Memory Series `json:"memory"` // bytes used
	// MemoryTotal is the last one known of the Period.
	MemoryTotal *float64 `json:"memory_total"`
	Network     Network  `json:"network"`
	// Disks has the disk of Marineris's data first, then the others by name, as
	// of the last round.
	Disks []Disk `json:"disks"`
}

// Network is what goes in and out, in bytes per second.
type Network struct {
	In  Series `json:"in"`
	Out Series `json:"out"`
	// ContainerOnly: only what goes through Marineris's own container is known,
	// as of the last round.
	ContainerOnly bool `json:"container_only"`
}

// Disk is the space of one disk.
type Disk struct {
	Name string `json:"name"`
	Used Series `json:"used"` // bytes
	// Total is the last size known of the Period.
	Total *float64 `json:"total"`
	// WithData: the folder of this disk is on the filesystem of the data. It is
	// no separate disk, or it was not mounted, and it is not measured.
	WithData bool `json:"with_data"`
}

// Host gives the server's figures as of the time given, and its rates since it
// was last asked.
type Host interface {
	Read(at time.Time) sysinfo.Reading
}

// Service is the history of a service, or of a container that has none.
type Service struct {
	CPU    Series `json:"cpu"`    // percent of all the server's processors
	Memory Series `json:"memory"` // bytes, as `docker stats`
	// MemoryLimit is the last one known, whatever the Period; nil without one.
	MemoryLimit *float64       `json:"memory_limit"`
	Network     ServiceNetwork `json:"network"`
}

// ServiceNetwork is what goes in and out of the networks of a service, in bytes
// per second.
type ServiceNetwork struct {
	In  Series `json:"in"`
	Out Series `json:"out"`
	// Elsewhere is nil for a service with a network of its own, as of the last
	// round.
	Elsewhere *Elsewhere `json:"elsewhere"`
}

// History measures, keeps and gives back.
type History struct {
	path       string
	host       Host
	containers Containers
	log        *slog.Logger
	// follow is told of each round (Follow).
	follow func(context.Context, Taken)

	// mu guards what follows, and the file.
	mu     sync.Mutex
	db     *sql.DB // nil when it is not open
	closed bool
	// moved are the projects renamed, replaced or deleted since the last round
	// began: what it read of them is no longer theirs.
	moved map[string]bool

	// round orders the rounds, and guards what follows.
	round sync.Mutex
	// failing: the last round could not be written.
	failing bool
	// dockerFailing: at the last round, the containers could not be listed.
	dockerFailing bool
	// counters are the last ones of each container that runs, by ID.
	counters map[string]docker.Usage

	// last is the slot of the last round, in Unix seconds; 0 before the first.
	last atomic.Int64
	// containerNet: at the last round, the network was the container's alone.
	containerNet atomic.Bool
	// disks are the other disks of the last round; nil before the first.
	disks atomic.Pointer[[]sysinfo.Disk]
	// seen is about the containers there were at the last round where Docker
	// answered; nil before. Written under mu.
	seen atomic.Pointer[map[subject]seen]

	stop    context.CancelFunc
	stopped chan struct{}
}

// The subjects there are from the start: the server, and the disk of the data.
const (
	theServer = 0
	dataDisk  = 1

	noSubject = -1 // has no history
)

// New keeps the history in the file at path, created if needed. Nothing that is
// wrong with this file is an error here: it is logged, and tried again at each
// round. Nothing is measured before Start or Round.
func New(ctx context.Context, path string, host Host, containers Containers, log *slog.Logger) *History {
	h := &History{path: path, host: host, containers: containers, log: log, moved: map[string]bool{}}
	h.round.Lock()
	defer h.round.Unlock()
	h.report(ctx, h.use(ctx, func(*sql.DB) error { return nil }))
	return h
}

// report logs a failure once, until the file works again.
func (h *History) report(ctx context.Context, err error) {
	switch {
	case ctx.Err() != nil: // Marineris is stopping
	case err != nil && !h.failing:
		h.failing = true
		h.log.Error("the measurements cannot be written: they are missing until it works again", "err", err)
	case err == nil && h.failing:
		h.failing = false
		h.log.Info("the measurements are written again")
	}
}

// Taken is what a round has read.
type Taken struct {
	At     time.Time
	Server sysinfo.Reading
	// DockerErr is why Docker did not list the containers.
	DockerErr error
	// Containers are all of them, without an order; nil when DockerErr is set.
	Containers []docker.Container
}

// Follow gives each round to f once it is over, whether or not it could be
// written: nothing has to be read a second time. The next round waits for f,
// which makes none itself. Call it before Start.
func (h *History) Follow(f func(context.Context, Taken)) { h.follow = f }

// Start makes a round now, then one every ten seconds until Close.
func (h *History) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	h.stop, h.stopped = cancel, make(chan struct{})
	go func() {
		defer close(h.stopped)
		at := time.Now()
		for {
			h.Round(ctx, at)
			now := time.Now()
			at = nextRound(at.Round(step), now)
			select {
			case <-ctx.Done():
				return
			case <-time.After(at.Sub(now)):
			}
		}
	}()
}

// nextRound is when the round after the one of slot takes place. Those whose
// time has passed are skipped.
func nextRound(slot, now time.Time) time.Time {
	next := slot.Add(step)
	// Too far away: the clock was set back.
	if next.Before(now) || next.Sub(now) > 2*step {
		next = now.Truncate(step).Add(step)
	}
	return next
}

// Close ends the rounds, the one under way included, and closes the file.
func (h *History) Close() error {
	if h.stop != nil {
		h.stop()
		<-h.stopped
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	if h.db == nil {
		return nil
	}
	return h.db.Close()
}

// Round measures everything once and keeps it as measured at that time. What
// fails is logged and leaves a gap.
func (h *History) Round(ctx context.Context, at time.Time) {
	h.round.Lock()
	defer h.round.Unlock()
	slot := at.Round(step).Unix()
	r := h.host.Read(at)
	h.containerNet.Store(!r.NetHost)
	h.disks.Store(&r.Disks)
	h.mu.Lock()
	clear(h.moved)
	h.mu.Unlock()
	all, containers, dockerErr := h.readContainers(ctx, r.MemTotal)
	h.report(ctx, h.use(ctx, func(db *sql.DB) error {
		return transaction(ctx, db, func(tx *sql.Tx) error {
			if err := record(ctx, tx, theServer, slot, map[figure]*float64{
				cpu: r.CPUPercent, memory: number(r.MemUsed), memoryTotal: number(r.MemTotal), netIn: r.NetIn, netOut: r.NetOut,
			}); err != nil {
				return err
			}
			if err := recordDisk(ctx, tx, dataDisk, slot, r.Data); err != nil {
				return err
			}
			for _, d := range r.Disks {
				if d.WithData {
					continue
				}
				id, err := subjectID(ctx, tx, subject{kind: kindDisk, name: d.Name})
				if err != nil {
					return err
				}
				if err := recordDisk(ctx, tx, id, slot, d.Space); err != nil {
					return err
				}
			}
			for s, u := range containers {
				if h.moved[s.project] {
					continue
				}
				if err := recordUse(ctx, tx, s, slot, u); err != nil {
					return err
				}
			}
			return tidy(ctx, tx, slot)
		})
	}))
	// Last: until then, a series ends with the round before.
	h.last.Store(slot)
	if h.follow != nil {
		h.follow(ctx, Taken{At: at, Server: r, DockerErr: dockerErr, Containers: all})
	}
}

func recordDisk(ctx context.Context, tx *sql.Tx, subject, slot int64, s sysinfo.Space) error {
	return record(ctx, tx, subject, slot, map[figure]*float64{diskUsed: number(s.Used), diskTotal: number(s.Total)})
}

func number(n *uint64) *float64 {
	if n == nil {
		return nil
	}
	f := float64(*n)
	return &f
}

// end is the slot a series goes up to: the last round's.
func (h *History) end() int64 {
	if end := h.last.Load(); end != 0 {
		return end
	}
	return time.Now().Round(step).Unix()
}

// Server gives the history of the whole server, up to the last round.
func (h *History) Server(ctx context.Context, p Period) (Server, error) {
	end := h.end()
	var out Server
	err := h.use(ctx, func(db *sql.DB) error {
		server, err := series(ctx, db, theServer, p, end)
		if err != nil {
			return err
		}
		out = Server{
			CPU: *server[cpu], Memory: *server[memory],
			Network: Network{In: *server[netIn], Out: *server[netOut], ContainerOnly: h.containerNet.Load()},
		}
		if out.MemoryTotal, err = lastKnown(ctx, db, theServer, memoryTotal, p, end); err != nil {
			return err
		}
		data, err := disk(ctx, db, dataDisk, p, end)
		if err != nil {
			return err
		}
		data.Name = "Data"
		out.Disks = []Disk{data}
		others := h.disks.Load()
		if others == nil {
			return nil
		}
		for _, d := range *others {
			id, _, err := findSubject(ctx, db, subject{kind: kindDisk, name: d.Name})
			if err != nil {
				return err
			}
			other, err := disk(ctx, db, id, p, end)
			if err != nil {
				return err
			}
			other.Name, other.WithData = d.Name, d.WithData
			out.Disks = append(out.Disks, other)
		}
		return nil
	})
	return out, err
}

// Service gives the history of a service of a Compose project, up to the last
// round. Its series are empty when it was never measured.
func (h *History) Service(ctx context.Context, project, service string, p Period) (Service, error) {
	return h.subject(ctx, subject{kindService, project, service}, p)
}

// Container gives the history a container adds to, up to the last round: that of
// its service, or its own when Compose did not make it.
func (h *History) Container(ctx context.Context, c docker.Container, p Period) (Service, error) {
	return h.subject(ctx, subjectOf(c), p)
}

func (h *History) subject(ctx context.Context, s subject, p Period) (Service, error) {
	end := h.end()
	var out Service
	err := h.use(ctx, func(db *sql.DB) error {
		id, limit, err := findSubject(ctx, db, s)
		if err != nil {
			return err
		}
		all, err := series(ctx, db, id, p, end)
		if err != nil {
			return err
		}
		out = Service{
			CPU: *all[cpu], Memory: *all[memory], MemoryLimit: limit,
			Network: ServiceNetwork{In: *all[netIn], Out: *all[netOut], Elsewhere: h.networkElsewhere(s)},
		}
		return nil
	})
	return out, err
}

// disk reads the history of a disk, without its name.
func disk(ctx context.Context, db *sql.DB, subject int64, p Period, end int64) (Disk, error) {
	s, err := series(ctx, db, subject, p, end)
	if err != nil {
		return Disk{}, err
	}
	total, err := lastKnown(ctx, db, subject, diskTotal, p, end)
	return Disk{Used: *s[diskUsed], Total: total}, err
}
