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
}

// Host gives the server's figures since it was last asked.
type Host interface {
	Read() sysinfo.Reading
}

// History measures, keeps and gives back.
type History struct {
	path string
	host Host
	log  *slog.Logger

	// mu guards what follows, and the file.
	mu     sync.Mutex
	db     *sql.DB // nil when it is not open
	closed bool

	// round orders the rounds, and guards failing.
	round sync.Mutex
	// failing: the last round could not be written.
	failing bool
	// last is the slot of the last round, in Unix seconds; 0 before the first.
	last atomic.Int64

	stop    context.CancelFunc
	stopped chan struct{}
}

// theServer is the subject that stands for the whole server.
const theServer = 0

// New keeps the history in the file at path, created if needed. Nothing that is
// wrong with this file is an error here: it is logged, and tried again at each
// round. Nothing is measured before Start or Round.
func New(ctx context.Context, path string, host Host, log *slog.Logger) *History {
	h := &History{path: path, host: host, log: log}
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
	r := h.host.Read()
	h.report(ctx, h.use(ctx, func(db *sql.DB) error {
		return transaction(ctx, db, func(tx *sql.Tx) error {
			if err := record(ctx, tx, theServer, slot, map[figure]*float64{
				cpu: r.CPUPercent, memory: number(r.MemUsed), memoryTotal: number(r.MemTotal),
			}); err != nil {
				return err
			}
			return tidy(ctx, tx, slot)
		})
	}))
	// Last: until then, a series ends with the round before.
	h.last.Store(slot)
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
		s, err := series(ctx, db, theServer, p, end)
		if err != nil {
			return err
		}
		total, err := lastKnown(ctx, db, theServer, memoryTotal, p, end)
		out = Server{CPU: *s[cpu], Memory: *s[memory], MemoryTotal: total}
		return err
	})
	return out, err
}
