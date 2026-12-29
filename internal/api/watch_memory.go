package api

import (
	"slices"
	"time"

	"github.com/photonring/marineris-server/internal/alerts"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/sysinfo"
)

const (
	alertMemoryFull = "memory_full"

	// The Alert opens on the average over memoryOpens, and closes on the one over
	// memoryCloses.
	memoryOpens  = 10 * time.Minute
	memoryCloses = 5 * time.Minute
	// memoryGap is the longest time without a figure that an average may span. A
	// server short of memory may well miss a round.
	memoryGap = time.Minute
)

// memoryWatch holds how full the memory was lately. Only the rounds use it, one
// at a time.
type memoryWatch struct {
	// since is the first figure without a gap up to the last one.
	since time.Time
	// figures are those of the last memoryOpens, the oldest first.
	figures []memoryFigure
}

type memoryFigure struct {
	at      time.Time
	percent float64
}

// add takes the figure of a round, if it has one.
func (w *memoryWatch) add(at time.Time, r sysinfo.Reading) {
	if r.MemUsed == nil || r.MemTotal == nil || *r.MemTotal == 0 {
		return
	}
	last := len(w.figures) - 1
	// Before the last one: the clock was set back.
	if last < 0 || at.Before(w.figures[last].at) || at.Sub(w.figures[last].at) > memoryGap {
		w.since, w.figures = at, nil
	}
	w.figures = slices.DeleteFunc(w.figures, func(f memoryFigure) bool { return at.Sub(f.at) >= memoryOpens })
	w.figures = append(w.figures, memoryFigure{at, 100 * float64(*r.MemUsed) / float64(*r.MemTotal)})
}

// average is the one over this long before a time, when it is known for all of it.
func (w *memoryWatch) average(at time.Time, over time.Duration) (percent float64, known bool) {
	last := len(w.figures) - 1
	if last < 0 || !w.figures[last].at.Equal(at) || at.Sub(w.since) < over {
		return 0, false
	}
	sum, n := 0.0, 0
	for _, f := range w.figures {
		if at.Sub(f.at) < over {
			sum += f.percent
			n++
		}
	}
	return sum / float64(n), true
}

// finding tells how full the memory is, on average.
func (w *memoryWatch) finding(at time.Time, threshold float64) alerts.Finding {
	recent, known := w.average(at, memoryCloses)
	switch {
	case !known:
		return alerts.Finding{Unread: true}
	case recent < threshold:
		return alerts.Finding{}
	}
	f := alerts.Finding{Type: alertMemoryFull, Holds: store.AlertWarning, Figures: store.AlertFigures{Percent: int(recent)}}
	if long, known := w.average(at, memoryOpens); known && long > threshold {
		f.Level = store.AlertWarning
	}
	return f
}
