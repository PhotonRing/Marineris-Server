// Package measurements measures the server every ten seconds and keeps the
// history, in a SQLite file of its own (docs/adr/0001). Nothing else opens that
// file, and losing it is harmless.
package measurements

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite" // database/sql driver

	"github.com/photonring/marineris-server/internal/sysinfo"
)

// step is the time between two rounds of measurement. A sample is kept under
// the multiple of step nearest to its round.
const step = 10 * time.Second

// Period is how far back a series goes.
type Period string

const Hour Period = "1h"

// ParsePeriod reads the name of a Period.
func ParsePeriod(s string) (Period, error) {
	if s != string(Hour) {
		return "", fmt.Errorf("must be %s", Hour)
	}
	return Period(s), nil
}

// Series is one figure over a Period, up to the last round.
type Series struct {
	Start time.Time `json:"start"`
	Step  int       `json:"step"` // seconds between two values
	// Values has nil where nothing was measured.
	Values []*float64 `json:"values"`
}

// Server is the history of the whole server.
type Server struct {
	CPU    Series `json:"cpu"`    // percent of all the processors
	Memory Series `json:"memory"` // bytes used
	// MemoryTotal is the last one known of the Period.
	MemoryTotal *uint64 `json:"memory_total"`
	Network     Network `json:"network"`
	// Disks has the disk of Marineris's data first.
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
	Total *uint64 `json:"total"`
}

// Host gives the server's figures as of the time given, and its rates since it
// was last asked.
type Host interface {
	Read(at time.Time) sysinfo.Reading
}

// History measures, keeps and gives back.
type History struct {
	db   *sql.DB
	host Host
	log  *slog.Logger

	// round orders the rounds.
	round sync.Mutex
	// last is the slot of the last round, in Unix seconds; 0 before the first.
	last atomic.Int64
	// containerNet: at the last round, the network was the container's alone.
	containerNet atomic.Bool

	stop    context.CancelFunc
	stopped chan struct{}
}

// Each subject has its samples: the server, and each of its disks.
const (
	schema = `
CREATE TABLE IF NOT EXISTS samples (
	subject      INTEGER NOT NULL,
	time         INTEGER NOT NULL, -- Unix seconds
	cpu          REAL,
	memory       INTEGER,
	memory_total INTEGER,
	net_in       REAL, -- bytes per second
	net_out      REAL,
	disk_used    INTEGER,
	disk_total   INTEGER,
	PRIMARY KEY (subject, time)
) WITHOUT ROWID;`

	theServer = 0
	dataDisk  = 1
)

// sample is what one round found of a subject; nil is what was not measured,
// or what this subject does not have.
type sample struct {
	cpu                 *float64
	memory, memoryTotal *uint64
	netIn, netOut       *float64
	diskUsed, diskTotal *uint64
}

// Open opens the file at path, and creates it if needed. Nothing is measured
// before Start or Round.
func Open(ctx context.Context, path string, host Host, log *slog.Logger) (*History, error) {
	// Before SQLite does it: the files it puts next to this one have its mode.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // path from process configuration
	if err != nil {
		return nil, err
	}
	f.Close()
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // as the main database (internal/store)
	if _, err := db.ExecContext(ctx, schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &History{db: db, host: host, log: log}, nil
}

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
	h.write(ctx, theServer, slot, sample{cpu: r.CPUPercent, memory: r.MemUsed, memoryTotal: r.MemTotal, netIn: r.NetIn, netOut: r.NetOut})
	h.write(ctx, dataDisk, slot, sample{diskUsed: r.DataUsed, diskTotal: r.DataTotal})
	// Last: until then, a series ends with the round before.
	h.last.Store(slot)
}

func (h *History) write(ctx context.Context, subject, slot int64, s sample) {
	// A second round of the same slot, after a restart, only completes the first.
	if _, err := h.db.ExecContext(ctx, `
INSERT INTO samples (subject, time, cpu, memory, memory_total, net_in, net_out, disk_used, disk_total) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT DO UPDATE SET cpu = coalesce(excluded.cpu, cpu), memory = coalesce(excluded.memory, memory),
	memory_total = coalesce(excluded.memory_total, memory_total),
	net_in = coalesce(excluded.net_in, net_in), net_out = coalesce(excluded.net_out, net_out),
	disk_used = coalesce(excluded.disk_used, disk_used), disk_total = coalesce(excluded.disk_total, disk_total)`,
		subject, slot, s.cpu, s.memory, s.memoryTotal, s.netIn, s.netOut, s.diskUsed, s.diskTotal); err != nil && ctx.Err() == nil {
		h.log.Warn("the measurements could not be written", "err", err)
	}
}

// Server gives the history of the whole server, up to the last round.
func (h *History) Server(ctx context.Context, _ Period) (Server, error) {
	const points = int64(time.Hour / step)
	const seconds = int64(step / time.Second)
	end := h.last.Load()
	if end == 0 {
		end = time.Now().Round(step).Unix()
	}
	start := end - (points-1)*seconds
	series := func() Series {
		return Series{Start: time.Unix(start, 0).UTC(), Step: int(seconds), Values: make([]*float64, points)}
	}
	out := Server{
		CPU: series(), Memory: series(),
		Network: Network{In: series(), Out: series(), ContainerOnly: h.containerNet.Load()},
	}
	err := h.read(ctx, theServer, start, end, func(at int64, s sample) {
		i := (at - start) / seconds
		out.CPU.Values[i], out.Memory.Values[i] = s.cpu, float(s.memory)
		out.Network.In.Values[i], out.Network.Out.Values[i] = s.netIn, s.netOut
		if s.memoryTotal != nil {
			out.MemoryTotal = s.memoryTotal
		}
	})
	if err != nil {
		return Server{}, err
	}
	data := Disk{Name: "Data", Used: series()}
	err = h.read(ctx, dataDisk, start, end, func(at int64, s sample) {
		data.Used.Values[(at-start)/seconds] = float(s.diskUsed)
		if s.diskTotal != nil {
			data.Total = s.diskTotal
		}
	})
	if err != nil {
		return Server{}, err
	}
	out.Disks = []Disk{data}
	return out, nil
}

// read calls each with every sample of a subject between two times, both
// included, the oldest first.
func (h *History) read(ctx context.Context, subject, start, end int64, each func(at int64, s sample)) error {
	rows, err := h.db.QueryContext(ctx, `
SELECT time, cpu, memory, memory_total, net_in, net_out, disk_used, disk_total
FROM samples WHERE subject = ? AND time BETWEEN ? AND ? ORDER BY time`, subject, start, end)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var at int64
		var s sample
		if err := rows.Scan(&at, &s.cpu, &s.memory, &s.memoryTotal, &s.netIn, &s.netOut, &s.diskUsed, &s.diskTotal); err != nil {
			return err
		}
		each(at, s)
	}
	return rows.Err()
}

func float(n *uint64) *float64 {
	if n == nil {
		return nil
	}
	f := float64(*n)
	return &f
}
