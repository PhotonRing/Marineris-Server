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

	// Lines go out in groups, this often at most. A group that is full does not
	// wait.
	groupEvery = 200 * time.Millisecond
	groupLines = 500
)

// Docker is what this package needs of the Docker client.
type Docker interface {
	List(ctx context.Context) ([]docker.Container, error)
	Inspect(ctx context.Context, ref string) (*docker.Detail, error)
	PastLog(ctx context.Context, ref string, start docker.LogStart) (*docker.Log, error)
	FollowLog(ctx context.Context, ref string, start docker.LogStart) (*docker.Log, error)
}

// Logs gives the live logs.
type Logs struct{ docker Docker }

// New returns the live logs of a Docker.
func New(d Docker) *Logs { return &Logs{docker: d} }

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
// not there, or that may not be read.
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
	reading, stop := context.WithCancel(ctx)
	defer stop()
	t := &turn{docker: l.docker, view: v, send: send, at: position{}, nothingRuns: !slices.ContainsFunc(containers, runs)}
	followed, err := t.past(reading, containers)
	if err != nil {
		return err
	}
	return t.follow(reading, followed)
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

// turn is a view being sent. Only one goroutine sends, and moves the position.
type turn struct {
	docker Docker
	view   View
	send   func(Event) error
	// at is where the view is, once it has all that was sent.
	at          position
	nothingRuns bool
}

func (t *turn) sends(kind string, data any) error {
	return t.send(Event{kind, data, t.at.String()})
}

// sendsLines sends a group, sorted by time. at has passed its lines already, in the
// order Docker gave them.
func (t *turn) sendsLines(group []Line) error {
	slices.SortStableFunc(group, func(a, b Line) int { return a.At.Compare(b.At) })
	return t.sends(KindLines, group)
}

func (t *turn) passes(id string, line Line) { t.at[id] = t.at[id].after(line.At) }

// past sends what the containers wrote until now, and gives those to follow: their
// log can be read.
func (t *turn) past(ctx context.Context, containers []*docker.Detail) (followed []*docker.Detail, err error) {
	most := t.view.Lines
	if most <= 0 {
		most = FirstLines
	}
	from := readPosition(t.view.From)
	goesOn := len(from) > 0
	if goesOn || most > MostLines {
		most = MostLines
	}
	// A container that an earlier view did not have is new: all of it is.
	places := make([]place, len(containers))
	for i, c := range containers {
		places[i] = from[shortID(c.ID)]
	}
	lines := newNewest(most, slices.Clone(places))
	opened, holes := make([]bool, len(containers)), make([]bool, len(containers))
	err = together(ctx, len(containers), func(ctx context.Context, i int) error {
		c := containers[i]
		log, err := t.docker.PastLog(ctx, c.ID, docker.LogStart{Tail: most, Since: places[i].at})
		if cerrdefs.IsNotImplemented(err) {
			return nil
		}
		if err != nil {
			return t.unlessGone(err)
		}
		defer log.Close()
		opened[i] = true
		err = linesOf(log, c, places[i], func() bool { holes[i] = true; return true }, func(line Line) bool {
			lines.add(i, line)
			return true
		})
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	})
	if err != nil {
		return nil, err
	}

	for i, c := range containers {
		if opened[i] {
			t.at[shortID(c.ID)] = lines.places[i] // an empty log is a place too
			followed = append(followed, c)
		}
	}
	if hole := slices.Contains(holes, true); goesOn && (hole || lines.gone > 0) {
		skipped := Skipped{}
		if !hole {
			skipped.Lines = &lines.gone
		}
		if err := t.sends(KindSkipped, skipped); err != nil {
			return nil, err
		}
	}
	for first := true; first && len(followed) > 0 || lines.kept > 0; first = false {
		group := []Line{}
		for len(group) < groupLines && lines.kept > 0 {
			i, line := lines.next()
			t.passes(shortID(containers[i].ID), line)
			group = append(group, line)
		}
		if err := t.sendsLines(group); err != nil {
			return nil, err
		}
	}
	for i, c := range containers {
		if !opened[i] {
			if err := t.sends(KindMarker, Marker{What: MarkerUnreadable, Container: c.Name, Service: c.Service}); err != nil {
				return nil, err
			}
		}
	}
	if len(containers) == 0 {
		err = t.sends(KindMarker, Marker{What: MarkerAbsent, Service: t.view.Service, NothingRuns: true})
	}
	return followed, err
}

// unlessGone is err, unless a container of a stack was removed meanwhile: the others
// are still read.
func (t *turn) unlessGone(err error) error {
	if t.view.Container != "" {
		return err
	}
	return unlessGone(err)
}

// found is what the reader of a container has: a line, a mark, or why it cannot go
// on.
type found struct {
	id   string // its shortID
	line *Line
	mark *Event // a Marker or a Skipped, without its Position
	err  error
}

// follow sends each new line of the containers, until ctx ends. Each of them has a
// reader, which leaves by itself once its log ends: one more may join at any time.
func (t *turn) follow(ctx context.Context, containers []*docker.Detail) error {
	from := make(chan found, groupLines)
	for _, c := range containers {
		go t.read(ctx, c, t.at[shortID(c.ID)], from)
	}
	lines := []Line{}
	flush := func() error {
		if len(lines) == 0 {
			return nil
		}
		group := lines
		lines = []Line{}
		return t.sendsLines(group)
	}
	tick := time.NewTicker(groupEvery)
	defer tick.Stop()
	for {
		var err error
		select {
		case f := <-from:
			switch {
			case f.err != nil:
				_ = flush()
				return f.err
			case f.mark != nil:
				if err = flush(); err == nil {
					err = t.sends(f.mark.Kind, f.mark.Data)
				}
			default:
				t.passes(f.id, *f.line) // before any sorting
				if lines = append(lines, *f.line); len(lines) == groupLines {
					err = flush()
				}
			}
		case <-tick.C:
			err = flush()
		case <-ctx.Done():
			_ = flush()
			return ctx.Err()
		}
		if err != nil {
			return err
		}
	}
}

// read gives what a container writes from a place on, until ctx ends or its log does.
func (t *turn) read(ctx context.Context, c *docker.Detail, from place, to chan<- found) {
	give := func(f found) bool {
		f.id = shortID(c.ID)
		select {
		case to <- f:
			return true
		case <-ctx.Done():
			return false
		}
	}
	log, err := t.docker.FollowLog(ctx, c.ID, docker.LogStart{Tail: MostLines, Since: from.at})
	if err != nil {
		if err = t.unlessGone(err); err != nil {
			give(found{err: err})
		}
		return
	}
	defer log.Close()
	err = linesOf(log, c, from,
		func() bool { return give(found{mark: &Event{Kind: KindSkipped, Data: Skipped{}}}) },
		func(line Line) bool { return give(found{line: &line}) })
	if err != nil && !errors.Is(err, io.EOF) {
		give(found{err: err})
	}
	if !errors.Is(err, io.EOF) || runs(c) { // as it was before the log was read
		return
	}
	stopped := Marker{What: MarkerStopped, Container: c.Name, Service: c.Service, NothingRuns: t.nothingRuns}
	if c.State != "created" {
		stopped.At, stopped.ExitCode = c.FinishedAt, &c.ExitCode
	}
	give(found{mark: &Event{Kind: KindMarker, Data: stopped}})
}

// linesOf gives the lines of a log but those that the view has (from), until the log
// ends, with its error, or a function returns false, without one. hole is called
// first when lines are missing after from.
func linesOf(log *docker.Log, c *docker.Detail, from place, hole func() bool, give func(Line) bool) error {
	first := true
	goesOn := map[bool]bool{} // by output: the next piece is the rest of a line given already
	for {
		piece, err := log.Next()
		if err != nil {
			return err
		}
		rest := goesOn[piece.Stderr]
		goesOn[piece.Stderr] = piece.GoesOn
		if rest {
			continue
		}
		if first && from.lines > 0 && !piece.At.Equal(from.at) {
			from.lines = 0
			if !hole() {
				return nil
			}
		}
		first = false
		if from.lines > 0 {
			from.lines-- // the view has it
			continue
		}
		text, styles := shown(piece.Text)
		line := Line{Container: c.Name, Service: c.Service, At: piece.At, Output: "stdout", Text: text, Styles: styles, Cut: piece.GoesOn}
		if piece.Stderr {
			line.Output = "stderr"
		}
		if !give(line) {
			return nil
		}
	}
}
