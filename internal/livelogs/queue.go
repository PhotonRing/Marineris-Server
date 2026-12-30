package livelogs

import (
	"slices"
	"sync"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
)

// queue is what was read of the containers and not sent yet. It merges their lines
// by time and never makes who adds to it wait: past its bounds, lines leave and are
// counted. Those of a container stay in the order Docker gave them, and leave from
// the oldest, so that a position can always tell what the view has.
type queue struct {
	mu sync.Mutex
	// The most lines, and bytes of what the containers wrote.
	mostLines, mostBytes int
	// fair makes the lines leave from the container that has the most of them, so
	// that one that writes without end does not push out the others. Otherwise the
	// oldest of all leave.
	fair bool

	of           []*source
	lines, bytes int // now
	gone         int // how many lines left since the last take
	hole         bool
	marks        []Marker // to send before the lines
}

// source is what the queue has of a container.
type source struct {
	id    string // its shortID
	place place  // before its first entry
	queue []entry
	bytes int
}

// entry is a line as Docker gave it, or a marker.
type entry struct {
	of   *docker.Detail
	line docker.LogLine
	mark *Marker
}

func (e entry) at() time.Time {
	if e.mark != nil {
		return e.mark.At
	}
	return e.line.At
}

// lineWeight is what a line counts for besides its text, when containers are compared.
const lineWeight = 200

func (s *source) weight() int { return s.bytes + lineWeight*len(s.queue) }

// starts adds a container, that the view has up to a place, or moves it there.
func (q *queue) starts(id string, at place) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if s := q.source(id); s != nil {
		s.place = at
		return
	}
	q.of = append(q.of, &source{id: id, place: at})
}

// source is that of a container that has started, or nil. The caller holds mu.
func (q *queue) source(id string) *source {
	for _, s := range q.of {
		if s.id == id {
			return s
		}
	}
	return nil
}

// add takes the next line of a container that has started.
func (q *queue) add(id string, e entry) {
	q.mu.Lock()
	defer q.mu.Unlock()
	s := q.source(id)
	s.queue = append(s.queue, e)
	s.bytes += len(e.line.Text)
	q.bytes += len(e.line.Text)
	q.lines++
	for q.lines > q.mostLines || q.bytes > q.mostBytes && q.lines > 1 {
		s := q.oldest()
		if q.fair {
			s = slices.MaxFunc(q.of, func(a, b *source) int { return a.weight() - b.weight() })
		}
		if left := q.pop(s); left.mark != nil {
			q.marks = append(q.marks, *left.mark)
		} else {
			q.gone++
		}
	}
}

// mark adds a marker after what a container wrote until now.
func (q *queue) mark(id string, m Marker) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if s := q.source(id); s != nil && len(s.queue) > 0 {
		s.queue = append(s.queue, entry{mark: &m})
	} else {
		q.marks = append(q.marks, m)
	}
}

// misses says that lines are missing, and that nobody knows how many.
func (q *queue) misses() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.hole = true
}

// oldest is the container of the oldest entry, nil without any. The caller holds mu.
func (q *queue) oldest() (found *source) {
	for _, s := range q.of {
		if len(s.queue) > 0 && (found == nil || s.queue[0].at().Before(found.queue[0].at())) {
			found = s
		}
	}
	return found
}

// pop takes the first entry of a container away. The caller holds mu.
func (q *queue) pop(s *source) entry {
	e := s.queue[0]
	s.queue[0] = entry{} // its text is no longer held
	s.queue = s.queue[1:]
	if e.mark == nil {
		s.place = s.place.after(e.line.At)
		s.bytes -= len(e.line.Text)
		q.bytes -= len(e.line.Text)
		q.lines--
	}
	return e
}

// end is the place of a container once the view has all that is queued of it.
func (q *queue) end(id string) place {
	q.mu.Lock()
	defer q.mu.Unlock()
	s := q.source(id)
	at := s.place
	for _, e := range s.queue {
		if e.mark == nil {
			at = at.after(e.line.At)
		}
	}
	return at
}

// position is where the view is once it has all that was taken. The caller holds mu.
func (q *queue) position() string {
	at := position{}
	for _, s := range q.of {
		at[s.id] = s.place
	}
	return at.String()
}

// batch is an Event whose lines are still as Docker gave them.
type batch struct {
	Event
	lines []entry
}

// take gives what to send next, in order: what is missing, then lines, so many at
// most, and the markers among them. It gives nothing when there is nothing.
func (q *queue) take(lines, bytes int) (out []batch) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.hole || q.gone > 0 {
		skipped := Skipped{}
		if !q.hole {
			gone := q.gone
			skipped.Lines = &gone
		}
		q.hole, q.gone = false, 0
		out = append(out, batch{Event: Event{KindSkipped, skipped, q.position()}})
	}
	marks := func() {
		for _, m := range q.marks {
			out = append(out, batch{Event: Event{KindMarker, m, q.position()}})
		}
		q.marks = nil
	}
	marks()
	var group []entry
	flush := func() {
		if len(group) > 0 {
			out = append(out, batch{Event{KindLines, nil, q.position()}, group})
			group = nil
		}
	}
	for s := q.oldest(); s != nil; s = q.oldest() {
		next := s.queue[0]
		if next.mark == nil {
			if lines--; lines < 0 || len(next.line.Text) > bytes {
				break
			}
			bytes -= len(next.line.Text)
			group = append(group, q.pop(s))
			continue
		}
		flush()
		q.marks = append(q.marks, *q.pop(s).mark)
		marks()
	}
	flush()
	return out
}
