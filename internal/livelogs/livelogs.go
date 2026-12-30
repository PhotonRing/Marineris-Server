// Package livelogs shows the logs of containers as they are written. It stores
// nothing: a view begins with what Docker still has, or where an earlier view was.
//
// It knows neither HTTP nor Users. Whether a container may be read is a question
// it is given, and asks for each container before it reads anything of it.
package livelogs

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"

	"github.com/photonring/marineris-server/internal/docker"
)

const (
	// FirstLines is how many lines a view begins with, unless it asks for more;
	// MostLines, how many it may ask for.
	FirstLines = 500
	MostLines  = 5000

	// firstBytes bounds what a view begins with, whatever the number of lines.
	firstBytes = 2 << 20

	// Lines go out in groups, this often, of so many lines and bytes at most: that
	// is the rate past which lines are skipped (docs/testing.md has the measures).
	groupEvery = 200 * time.Millisecond
	groupLines = 200
	groupBytes = 128 << 10
	// What waits to be sent: a burst goes through whole, and what comes on top of it
	// pushes the oldest out.
	waitingLines = 5 * groupLines
	waitingBytes = 5 * groupBytes
)

// Docker is what this package needs of the Docker client.
type Docker interface {
	List(ctx context.Context) ([]docker.Container, error)
	Inspect(ctx context.Context, ref string) (*docker.Detail, error)
	PastLog(ctx context.Context, ref string, start docker.LogStart) (*docker.Log, error)
	FollowLog(ctx context.Context, ref string, start docker.LogStart) (*docker.Log, error)
}

// Logs gives the live logs.
type Logs struct {
	docker Docker
	// Limits may be changed before the first view.
	Limits Limits
	places *places
}

// New returns the live logs of a Docker, with the DefaultLimits.
func New(d Docker) *Logs { return &Logs{docker: d, Limits: DefaultLimits, places: newPlaces()} }

// View is what someone looks at: a container, or all those of a stack or of one of
// its services.
type View struct {
	// Container is a name, an ID or the start of one; "" for a stack.
	Container string
	// Stack is a Compose project, and Service one of its services, or "" for all.
	Stack, Service string
	// Lines is how many it begins with, the newest of all its containers:
	// FirstLines when zero, at most MostLines.
	Lines int
	// From is the Position of the last Event of an earlier view, which this one
	// goes on from; "" for a new one. One that cannot be read counts as "".
	From string
	// Viewer is who looks: the views of each are counted (Limits).
	Viewer string
	// MayRead returns why a container may not be read: Follow then returns that
	// error, and nothing of the others is read. It is asked for each container, and
	// given the one Docker finds, whatever Container is.
	MayRead func(ctx context.Context, c docker.Container) error
}

// The kinds of Event.
const (
	KindLines   = "lines"
	KindMarker  = "marker"
	KindSkipped = "skipped"
)

// Event is something to show: one of []Line, Marker and Skipped.
type Event struct {
	Kind string
	Data any
	// Position is where the view is once it has this event. It means something to
	// this package only.
	Position string
}

// Line is a line that a container wrote.
type Line struct {
	Container string    `json:"container"` // its name
	Service   string    `json:"service,omitempty"`
	At        time.Time `json:"at"`
	Output    string    `json:"output"` // "stdout" or "stderr"
	// Text is safe to show as text, and only as text (shown).
	Text string `json:"text"`
	// Styles are the parts of Text in colour or in bold, in order.
	Styles []Style `json:"styles,omitempty"`
	// Cut is set when the line was longer than what is shown of it.
	Cut bool `json:"cut,omitempty"`
}

// What a Marker says.
const (
	MarkerStopped    = "stopped"
	MarkerUnreadable = "unreadable" // Docker keeps no log it can give back
	MarkerAbsent     = "absent"     // the service, or the stack, has no container
	MarkerLeftOut    = "left_out"   // it came to the view past the Limits: its log is not shown
)

// Marker is what happened to a container, or to its log. A view that goes on from
// another one says again what still holds, with the same time.
type Marker struct {
	What      string `json:"what"`
	Container string `json:"container,omitempty"` // "" when absent
	Service   string `json:"service,omitempty"`
	// At is when it happened, if it is known.
	At time.Time `json:"at,omitzero"`
	// ExitCode is that of a container that stopped, nil when it never ran.
	ExitCode *int `json:"exit_code,omitempty"`
	// NothingRuns is set when no container of the view runs.
	NothingRuns bool `json:"nothing_runs,omitempty"`
}

// Skipped is a hole in the log: Lines is nil when nobody knows how many are missing.
type Skipped struct {
	Lines *int `json:"lines"`
}

// Follow gives the events of a view to send, one after the other, until ctx ends,
// send fails or Docker does: it always returns an error. First what is written
// already, sorted by time: its first event has lines, or none for an empty log,
// unless a marker says that there is nothing to read. Then each new line. What was
// read when ctx ends is still sent.
//
// An error before the first event is about the view itself: a container that is
// not there, or that may not be read, or no place left (TooMany).
//
// A browser that reads slowly holds nothing back: lines are then skipped.
func (l *Logs) Follow(ctx context.Context, v View, send func(Event) error) error {
	containers, err := l.containers(ctx, v)
	if err != nil {
		return err
	}
	for _, c := range containers {
		if err := v.MayRead(ctx, c.Container); err != nil {
			return err
		}
	}
	from := readPosition(v.From)
	seat, err := l.places.take(ctx, l.Limits, v.Viewer, strings.Join([]string{v.Container, v.Stack, v.Service}, "/"), len(from) > 0, len(containers))
	if err != nil {
		return err
	}
	defer func() { seat.leaves(context.Cause(ctx)) }()
	reading, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	t := &turn{docker: l.docker, view: v, send: send, seat: seat, stop: stop, nothingRuns: !slices.ContainsFunc(containers, runs),
		news: &queue{mostLines: waitingLines, mostBytes: waitingBytes, fair: true}}
	containers = t.fitting(containers, from)
	first, followed, err := t.past(reading, containers, from)
	if err != nil {
		return err
	}
	return t.follow(reading, first, followed)
}

// runs tells whether a container writes, or will: one that restarts in a loop does.
func runs(c *docker.Detail) bool {
	return c.State != "exited" && c.State != "dead" && c.State != "created"
}

// containers finds those of a view, by name. There may be none in a stack.
func (l *Logs) containers(ctx context.Context, v View) ([]*docker.Detail, error) {
	if v.Container != "" {
		d, err := l.docker.Inspect(ctx, v.Container)
		if err != nil {
			return nil, err
		}
		return []*docker.Detail{d}, nil
	}
	all, err := l.docker.List(ctx)
	if err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(c docker.Container) bool {
		return c.Stack != v.Stack || v.Service != "" && c.Service != v.Service
	})
	found := make([]*docker.Detail, len(all))
	err = together(ctx, len(all), func(ctx context.Context, i int) (err error) {
		found[i], err = l.docker.Inspect(ctx, all[i].ID)
		return unlessGone(err)
	})
	return slices.DeleteFunc(found, func(d *docker.Detail) bool { return d == nil }), err
}

// unlessGone is err, unless it says that a container of a stack was removed since
// it was found.
func unlessGone(err error) error {
	if cerrdefs.IsNotFound(err) {
		return nil
	}
	return err
}

// together calls do for each number under n, side by side, and gives the first
// error, which ends the others.
func together(ctx context.Context, n int, do func(ctx context.Context, i int) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var all sync.WaitGroup
	for i := range n {
		all.Go(func() {
			if err := do(ctx, i); err != nil {
				cancel(err)
			}
		})
	}
	all.Wait()
	return context.Cause(ctx)
}

// turn is a view being sent.
type turn struct {
	docker      Docker
	view        View
	send        func(Event) error
	seat        *seat
	stop        context.CancelCauseFunc // ends the turn, with what failed
	news        *queue                  // what comes after the first lines
	nothingRuns bool
}

// fitting gives the containers there is room for, those that the view had first. The
// others are said.
func (t *turn) fitting(containers []*docker.Detail, had position) []*docker.Detail {
	if len(containers) <= t.seat.room {
		return containers
	}
	var before, since []*docker.Detail
	for _, c := range containers {
		if _, known := had[shortID(c.ID)]; known {
			before = append(before, c)
		} else {
			since = append(since, c)
		}
	}
	containers = append(before, since...)
	for _, c := range containers[t.seat.room:] {
		t.leavesOut(c)
	}
	return containers[:t.seat.room]
}

func (t *turn) leavesOut(c *docker.Detail) {
	t.news.mark(shortID(c.ID), Marker{What: MarkerLeftOut, Container: c.Name, Service: c.Service})
}

// past reads what the containers wrote until now, and gives those to follow: their
// log can be read.
func (t *turn) past(ctx context.Context, containers []*docker.Detail, from position) (first *queue, followed []*docker.Detail, err error) {
	most := t.view.Lines
	if most <= 0 {
		most = FirstLines
	}
	goesOn := len(from) > 0
	if goesOn || most > MostLines {
		most = MostLines
	}
	first = &queue{mostLines: most, mostBytes: firstBytes}
	for _, c := range containers {
		// A container that an earlier view did not have is new: all of it is.
		first.starts(shortID(c.ID), from[shortID(c.ID)])
	}
	opened, unreadable := make([]bool, len(containers)), make([]bool, len(containers))
	err = together(ctx, len(containers), func(ctx context.Context, i int) error {
		c := containers[i]
		id := shortID(c.ID)
		start, pieces := docker.LogStart{Tail: most, Since: from[id].at}, 0
		if goesOn && from[id].lines == 0 {
			start.Tail++ // one too many: nothing else tells that lines are missing
		}
		log, err := t.docker.PastLog(ctx, c.ID, start)
		if cerrdefs.IsNotImplemented(err) {
			unreadable[i] = true
			return nil
		}
		if err != nil {
			return t.unlessGone(err)
		}
		defer log.Close()
		opened[i] = true
		err = linesOf(log, from[id], first.misses, func(line docker.LogLine) { first.add(id, entry{of: c, line: line}) }, &pieces)
		if pieces > MostLines {
			first.misses()
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	first.of = slices.DeleteFunc(first.of, func(s *source) bool {
		return !slices.ContainsFunc(containers, func(c *docker.Detail) bool { return shortID(c.ID) == s.id && opened[slices.Index(containers, c)] })
	})
	if !goesOn { // what is missing is what was asked for, and did not fit
		first.gone = min(most, first.gone+first.lines) - first.lines
	}
	for i, c := range containers {
		switch {
		case opened[i]:
			followed = append(followed, c)
		case unreadable[i]:
			t.news.mark("", Marker{What: MarkerUnreadable, Container: c.Name, Service: c.Service})
		}
	}
	if len(containers) == 0 {
		t.news.mark("", Marker{What: MarkerAbsent, Service: t.view.Service, NothingRuns: true})
	}
	return first, followed, nil
}

// unlessGone is err, unless a container of a stack was removed meanwhile: the others
// are still read.
func (t *turn) unlessGone(err error) error {
	if t.view.Container != "" {
		return err
	}
	return unlessGone(err)
}

// follow sends the first lines, then each new line of the containers, until ctx ends.
// They are read meanwhile, whatever time it takes to send.
func (t *turn) follow(ctx context.Context, first *queue, containers []*docker.Detail) error {
	for _, c := range containers {
		t.joins(ctx, c, first.end(shortID(c.ID)))
	}
	for i := 0; i == 0 && len(containers) > 0 || first.lines > 0; i++ {
		batches := first.take(groupLines, groupBytes)
		if i == 0 && first.lines == 0 && !slices.ContainsFunc(batches, func(b batch) bool { return b.Kind == KindLines }) {
			batches = append(batches, batch{Event: Event{KindLines, nil, first.position()}}) // an empty log
		}
		if err := t.sends(batches); err != nil {
			return err
		}
	}
	tick := time.NewTicker(groupEvery)
	defer tick.Stop()
	for {
		over := ctx.Err() != nil // before the last look: what was read until then is sent
		for {
			batches := t.news.take(groupLines, groupBytes)
			if err := t.sends(batches); err != nil {
				return err
			}
			if !over || len(batches) == 0 {
				break
			}
		}
		if over {
			return context.Cause(ctx)
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
		}
	}
}

func (t *turn) sends(batches []batch) error {
	for _, b := range batches {
		if b.Kind == KindLines {
			b.Data = asLines(b.lines)
		}
		if err := t.send(b.Event); err != nil {
			return err
		}
	}
	return nil
}

// asLines is a group of lines as a browser gets it, sorted by time.
func asLines(group []entry) []Line {
	lines := make([]Line, len(group))
	for i, e := range group {
		text, styles := shown(e.line.Text)
		lines[i] = Line{Container: e.of.Name, Service: e.of.Service, At: e.line.At, Output: "stdout", Text: text, Styles: styles, Cut: e.line.GoesOn}
		if e.line.Stderr {
			lines[i].Output = "stderr"
		}
	}
	slices.SortStableFunc(lines, func(a, b Line) int { return a.At.Compare(b.At) })
	return lines
}

// joins follows a container of the view from a place on, until ctx ends or its log
// does; one may join at any time. Past the Limits the view says that it is left out.
func (t *turn) joins(ctx context.Context, c *docker.Detail, from place) {
	if !t.seat.follows() {
		t.leavesOut(c)
		return
	}
	t.news.starts(shortID(c.ID), from)
	go func() {
		defer t.seat.ends()
		t.read(ctx, c, from)
	}()
}

// read queues what a container writes from a place on, until ctx ends or its log does.
func (t *turn) read(ctx context.Context, c *docker.Detail, from place) {
	id := shortID(c.ID)
	start := docker.LogStart{Tail: MostLines, Since: from.at}
	if from.lines == 0 {
		start.Tail = 0 // it had written nothing: all of it is new
	}
	log, err := t.docker.FollowLog(ctx, c.ID, start)
	if err != nil {
		if err = t.unlessGone(err); err != nil {
			t.stop(err)
		}
		return
	}
	defer log.Close()
	err = linesOf(log, from, t.news.misses, func(line docker.LogLine) { t.news.add(id, entry{of: c, line: line}) }, new(int))
	if !errors.Is(err, io.EOF) {
		t.stop(err) // does nothing once ctx has ended
		return
	}
	if runs(c) { // as it was before the log was read
		return
	}
	stopped := Marker{What: MarkerStopped, Container: c.Name, Service: c.Service, NothingRuns: t.nothingRuns}
	if c.State != "created" {
		stopped.At, stopped.ExitCode = c.FinishedAt, &c.ExitCode
	}
	t.news.mark(id, stopped)
}

// linesOf gives the lines of a log but those that the view has (from), until the log
// ends, with its error, and counts what Docker gave in pieces. hole is called first
// when lines are missing after from.
func linesOf(log *docker.Log, from place, hole func(), give func(docker.LogLine), pieces *int) error {
	goesOn := map[bool]bool{} // by output: the next piece is the rest of a line given already
	for first := true; ; {
		piece, err := log.Next()
		if err != nil {
			return err
		}
		*pieces++
		rest := goesOn[piece.Stderr]
		goesOn[piece.Stderr] = piece.GoesOn
		if rest {
			continue
		}
		if first && from.lines > 0 && !piece.At.Equal(from.at) {
			from.lines = 0
			hole()
		}
		first = false
		if from.lines > 0 {
			from.lines-- // the view has it
			continue
		}
		give(piece)
	}
}
