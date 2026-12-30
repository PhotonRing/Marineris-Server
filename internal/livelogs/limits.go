package livelogs

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Limits bound what the views take on the server.
type Limits struct {
	// Views is how many one Viewer may have at once, and Containers how many are
	// followed at once, for all: one that two views show counts twice.
	Views, Containers int
	// Downloads is how many logs may be downloaded at once, for all. Each also counts as
	// a view of one container.
	Downloads int
	// Wait is how long a view waits for a place before it is refused: whoever closes
	// a tab to open another one does not have to try twice.
	Wait time.Duration
	// Keep is how long the place of a view is kept when its turn is over.
	Keep time.Duration
}

// DefaultLimits are measured on the real stack (live-logs-limits, test/integration): the
// socket proxy, with its 64 MB and 64 threads, is what gives way first. Unlike a view, a download waits for its browser, and the proxy
// then holds what the browser does not take yet: about 10 MB each (live-logs-download).
var DefaultLimits = Limits{Views: 10, Containers: 100, Downloads: 3, Wait: 2 * time.Second, Keep: 5 * time.Second}

// TooMany says, in words for the Viewer, why there is no place for a view.
type TooMany string

func (e TooMany) Error() string { return string(e) }

// ErrTurnOver, as the cause of the end of the context of Follow, says that the view
// comes back at once: its place is kept a moment. It is a context.Canceled.
var ErrTurnOver = fmt.Errorf("the turn is over: %w", context.Canceled)

// places are those of the views.
type places struct {
	mu    sync.Mutex
	taken map[*seat]bool
	freed chan struct{} // closed at each change, for those who wait
}

// seat is the place of a view, for one turn.
type seat struct {
	of     *places
	limits Limits
	wanted
	// room is how many containers it counts for, and followed how many it follows.
	// A container that ends leaves its room to the one that takes its place.
	room, followed int
	// until is when it is given up, once its turn is over.
	until time.Time
}

// wanted is what asks for a place: a view of so many containers, or a download.
type wanted struct {
	viewer, what string
	containers   int
	// goesOn: it had a place in the turn before.
	goesOn, download bool
}

func newPlaces() *places { return &places{taken: map[*seat]bool{}, freed: make(chan struct{})} }

// take gives a place to a view, or to a download. One that goes on finds its own
// again, with room for the containers it had, at least: those that came since may
// not fit. A new view that does not fit whole has none.
func (p *places) take(ctx context.Context, l Limits, w wanted) (*seat, error) {
	if w.containers > l.Containers && !w.goesOn {
		return nil, TooMany(fmt.Sprintf("this view has %d containers, and %d can be read at once on this server: open the logs of one service", w.containers, l.Containers))
	}
	wait := time.NewTimer(l.Wait)
	defer wait.Stop()
	for last := false; ; {
		s, freed, err := p.try(l, w)
		if err == nil || last {
			return s, err
		}
		select {
		case <-freed:
		case <-wait.C:
			last = true
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	}
}

func (p *places) try(l Limits, w wanted) (s *seat, freed <-chan struct{}, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	views, followed, downloads := 0, 0, 0
	var own *seat
	for other := range p.taken {
		if !other.until.IsZero() && time.Now().After(other.until) {
			delete(p.taken, other)
			continue
		}
		followed += other.room
		if other.download {
			downloads++
		}
		if other.viewer == w.viewer {
			views++
			if w.goesOn && other.what == w.what && !other.until.IsZero() {
				own = other
			}
		}
	}
	free := l.Containers - followed
	s = &seat{of: p, limits: l, wanted: w, room: w.containers}
	switch {
	case own != nil:
		delete(p.taken, own)
		s.room = min(w.containers, own.room+max(0, free))
		p.changed()
	case w.download && downloads >= l.Downloads:
		return nil, p.freed, TooMany(fmt.Sprintf("%d logs are already being downloaded from this server, the most there can be: try again once one of them is over", l.Downloads))
	case views >= l.Views:
		return nil, p.freed, TooMany(fmt.Sprintf("you already have %d live logs open, the most there can be: close a tab that shows one, then open this log again", l.Views))
	case w.containers > free:
		return nil, p.freed, TooMany(fmt.Sprintf("too many logs are being read on this server, which reads those of %d containers at once: close a tab that shows logs, then open this one again", l.Containers))
	}
	p.taken[s] = true
	return s, nil, nil
}

// changed wakes those who wait. The caller holds mu.
func (p *places) changed() {
	close(p.freed)
	p.freed = make(chan struct{})
}

// leaves gives the place back, or keeps it a moment for the next turn.
func (s *seat) leaves(why error) {
	s.of.mu.Lock()
	defer s.of.mu.Unlock()
	if errors.Is(why, ErrTurnOver) {
		s.until = time.Now().Add(s.limits.Keep)
		return
	}
	delete(s.of.taken, s)
	s.of.changed()
}

// follows counts one more container, and tells whether there is room for it.
func (s *seat) follows() bool {
	s.of.mu.Lock()
	defer s.of.mu.Unlock()
	if s.followed == s.room {
		all := 0
		for other := range s.of.taken {
			all += other.room
		}
		if all >= s.limits.Containers {
			return false
		}
		s.room++
	}
	s.followed++
	return true
}

// ends counts one container less.
func (s *seat) ends() {
	s.of.mu.Lock()
	defer s.of.mu.Unlock()
	s.followed--
}
