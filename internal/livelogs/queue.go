package livelogs

import (
	"bytes"
	"slices"
	"sync"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
)

// queue is what a view is to be sent: the lines that were read, merged by time, and
// the markers, each after what was there before it. It never makes who adds to it
// wait: past its bounds, lines leave and are counted. Those of a container stay in the
// order Docker gave them, and leave from the oldest, so that a position can always
// tell what the view has.
type queue struct {
	mu sync.Mutex
	// The most lines, and bytes (weightOf).
	mostLines, mostBytes int
	// fair makes the lines leave from the container that has the most of them, so
	// that one that writes without end does not push out the others. Otherwise the
	// oldest of all leave.
	fair bool

	of           []*source // the first one has the markers
	lines, bytes int       // now
	gone         int       // how many lines left since the last take
	hole         bool      // others are missing, and nobody knows how many
	begins       bool      // a group is sent, even without a line
	turn         int       // of the next entry: see entry
}

// source is what the queue has of a container.
type source struct {
	id string // its shortID
	// left: another took its place. Its ID then no longer leads here.
	left bool
	// sent is where the view is in its log, and read where it will be once it has all
	// that is queued. The position has it once it is known: its marker is sent.
	sent, read   place
	known        bool
	queue        []entry
	lines, bytes int
}

// entry is a line as Docker gave it, or a marker.
type entry struct {
	of   *docker.Detail
	line docker.LogLine
	mark *Marker
	// joins is the container that the marker makes known, and forgets those whose
	// place is no longer kept.
	joins   *source
	forgets []*source
	// Entries come out by turn, then by time.
	turn int
	at   time.Time
}

func (e entry) before(other entry) bool {
	return e.turn < other.turn || e.turn == other.turn && e.at.Before(other.at)
}

// styleWeight is what a part of a line in colour adds to it, for a browser.
const styleWeight = 45

// weightOf is what a line counts for: its text, and its colours, of which there are no
// more than escape sequences.
func weightOf(line docker.LogLine) int {
	return len(line.Text) + styleWeight*min(mostStyles, bytes.Count(line.Text, []byte("\x1b"))+bytes.Count(line.Text, []byte("\u009b")))
}

func newQueue(lines, bytes int) *queue {
	return &queue{mostLines: lines, mostBytes: bytes, of: []*source{{}}}
}

// source is that of a container, or nil. The caller holds mu.
func (q *queue) source(id string) *source {
	for _, s := range q.of[1:] {
		if s.id == id && !s.left {
			return s
		}
	}
	return nil
}

// starts adds a container, that the view has up to a place.
func (q *queue) starts(id string, at place, known bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.of = append(q.of, &source{id: id, sent: at, read: at, known: known})
}

// place is where the view will be in the log of a container once it has all that is
// queued; had is false for one that has not started.
func (q *queue) place(id string) (at place, had bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if s := q.source(id); s != nil {
		return s.read, true
	}
	return place{}, false
}

// add takes the next line of a container that has started.
func (q *queue) add(of *docker.Detail, line docker.LogLine) {
	q.mu.Lock()
	defer q.mu.Unlock()
	s := q.source(shortID(of.ID))
	if s == nil {
		return // another took its place
	}
	s.queue = append(s.queue, entry{of: of, line: line, turn: q.turn, at: line.At})
	s.read = s.read.after(line.At)
	weight := weightOf(line)
	s.lines, s.bytes = s.lines+1, s.bytes+weight
	q.lines, q.bytes = q.lines+1, q.bytes+weight
	for q.lines > q.mostLines || q.bytes > q.mostBytes && q.lines > 1 {
		from := q.next()
		if q.fair {
			from = slices.MaxFunc(q.of, func(a, b *source) int { return a.weight() - b.weight() })
		}
		q.pop(from)
		q.gone++
	}
}

// lineWeight is what a line counts for besides its text, when containers are compared.
const lineWeight = 200

func (s *source) weight() int { return s.bytes + lineWeight*s.lines }

// says adds a marker after all that is queued. joins is the container it makes known,
// or "", and forgets those whose place is no longer kept.
func (q *queue) says(m Marker, joins string, forgets []string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.turn++
	q.of[0].queue = append(q.of[0].queue, q.marker(m, joins, forgets))
	q.turn++
}

// marker makes an entry. The caller holds mu.
func (q *queue) marker(m Marker, joins string, forgets []string) entry {
	e := entry{mark: &m, joins: q.source(joins), turn: q.turn, at: m.At}
	for _, id := range forgets {
		if s := q.source(id); s != nil {
			s.left = true
			e.forgets = append(e.forgets, s)
		}
	}
	return e
}

// puts adds a marker among the lines, at its time. With first, it comes before all the
// lines of its container, whatever their time, and makes it known.
func (q *queue) puts(m Marker, id string, first bool, forgets []string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !first {
		q.of[0].queue = append(q.of[0].queue, q.marker(m, "", forgets))
		return
	}
	e, s := q.marker(m, id, forgets), q.source(id)
	if len(s.queue) > 0 && s.queue[0].at.Before(e.at) {
		e.at = s.queue[0].at
	}
	s.queue = slices.Insert(s.queue, 0, e)
}

// holds changes the bounds, for the lines to come.
func (q *queue) holds(lines, bytes int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.mostLines, q.mostBytes = lines, bytes
}

func (q *queue) empty() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.next() == nil
}

// misses says that lines are missing, and that nobody knows how many.
func (q *queue) misses() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.hole = true
}

// after is an empty queue, for a view that has all of this one.
func (q *queue) after(lines, bytes int) *queue {
	next := newQueue(lines, bytes)
	for _, s := range q.of[1:] {
		if !s.left {
			next.starts(s.id, s.read, true)
		}
	}
	return next
}

// next is the source of the entry that comes first, nil without any. The caller holds
// mu.
func (q *queue) next() (found *source) {
	for _, s := range q.of {
		if len(s.queue) > 0 && (found == nil || s.queue[0].before(found.queue[0])) {
			found = s
		}
	}
	return found
}

// pop takes the first entry of a source away. The caller holds mu.
func (q *queue) pop(s *source) entry {
	e := s.queue[0]
	s.queue[0] = entry{} // its text is no longer held
	s.queue = s.queue[1:]
	if e.mark == nil {
		s.sent = s.sent.after(e.line.At)
		weight := weightOf(e.line)
		s.lines, s.bytes = s.lines-1, s.bytes-weight
		q.lines, q.bytes = q.lines-1, q.bytes-weight
		return e
	}
	if e.joins != nil {
		e.joins.known = true
	}
	q.of = slices.DeleteFunc(q.of, func(s *source) bool { return slices.Contains(e.forgets, s) })
	return e
}

// position is where the view is once it has all that was taken. The caller holds mu.
func (q *queue) position() string {
	at := position{}
	for _, s := range q.of[1:] {
		if s.known {
			at[s.id] = s.sent
		}
	}
	return at.String()
}

// batch is an Event whose lines are still as Docker gave them.
type batch struct {
	Event
	lines []entry
}

// take gives what to send next, in order: what is missing, then so many lines and
// bytes at most, and the markers among them. It gives nothing when there is nothing.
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
	if q.begins {
		q.begins = false
		out = append(out, batch{Event: Event{KindLines, nil, q.position()}})
	}
	var group []entry
	flush := func() {
		if len(group) > 0 {
			out = append(out, batch{Event{KindLines, nil, q.position()}, group})
			group = nil
		}
	}
	for s := q.next(); s != nil; s = q.next() {
		if next := s.queue[0]; next.mark == nil {
			weight := weightOf(next.line)
			if lines == 0 || weight > bytes && len(group) > 0 {
				break
			}
			lines, bytes = lines-1, bytes-weight
			group = append(group, q.pop(s))
			continue
		}
		flush()
		mark := q.pop(s).mark
		out = append(out, batch{Event: Event{KindMarker, *mark, q.position()}})
	}
	flush()
	return out
}
