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
}

// Host gives the server's figures since it was last asked.
type Host interface {
	Read() sysinfo.Reading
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

	stop    context.CancelFunc
	stopped chan struct{}
}

// Each subject has its samples; the server is the only one so far.
const (
	schema = `
CREATE TABLE IF NOT EXISTS samples (
	subject      INTEGER NOT NULL,
	time         INTEGER NOT NULL, -- Unix seconds
	cpu          REAL,
	memory       INTEGER,
	memory_total INTEGER,
	PRIMARY KEY (subject, time)
) WITHOUT ROWID;`

	theServer = 0
)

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
	r := h.host.Read()
	// A second round of the same slot, after a restart, only completes the first.
	if _, err := h.db.ExecContext(ctx, `
INSERT INTO samples (subject, time, cpu, memory, memory_total) VALUES (?, ?, ?, ?, ?)
ON CONFLICT DO UPDATE SET cpu = coalesce(excluded.cpu, cpu), memory = coalesce(excluded.memory, memory),
	memory_total = coalesce(excluded.memory_total, memory_total)`,
		theServer, slot, r.CPUPercent, r.MemUsed, r.MemTotal); err != nil && ctx.Err() == nil {
		h.log.Warn("the measurements could not be written", "err", err)
	}
	// Last: until then, a series ends with the round before.
	h.last.Store(slot)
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
	out := Server{CPU: series(), Memory: series()}
	rows, err := h.db.QueryContext(ctx, `
SELECT time, cpu, memory, memory_total FROM samples WHERE subject = ? AND time BETWEEN ? AND ? ORDER BY time`, theServer, start, end)
	if err != nil {
		return Server{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var at int64
		var cpu, memory *float64
		var total *uint64
		if err := rows.Scan(&at, &cpu, &memory, &total); err != nil {
			return Server{}, err
		}
		i := (at - start) / seconds
		out.CPU.Values[i], out.Memory.Values[i] = cpu, memory
		if total != nil {
			out.MemoryTotal = total
		}
	}
	return out, rows.Err()
}
