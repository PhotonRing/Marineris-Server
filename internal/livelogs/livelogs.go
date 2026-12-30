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
type Logs struct {
	docker Docker

	mu sync.Mutex
	// views are those being followed, by the events they are given.
	views map[chan docker.Event]View
}

// New returns the live logs of a Docker, whose events are to be given to Happened.
func New(d Docker) *Logs { return &Logs{docker: d, views: map[chan docker.Event]View{}} }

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
	// error, and nothing of the others is read. It is asked for each container, those
	// that join the view later included, and given the one Docker finds, whatever
	// Container is.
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
	MarkerStarted    = "started"    // for the first time in this view, or again
	MarkerReplaced   = "replaced"   // the container is new, and takes the place of another
	MarkerUnreadable = "unreadable" // Docker keeps no log it can give back
	MarkerAbsent     = "absent"     // the service, or the stack, has no container, or the container is gone
)

// Marker is what happened to a container, or to its log. A view that goes on from
// another one says again what still holds, with the same time.
type Marker struct {
	What      string `json:"what"`
	Container string `json:"container,omitempty"` // "" for a service or a stack that has none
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
// unless a marker says that there is nothing to read. Then each new line, also of
// the containers that start later. What was read when ctx ends is still sent.
//
// An error before the first event is about the view itself: a container that is
// not there, or that may not be read. Once the view goes on from another one, a
// container that is gone is waited for.
func (l *Logs) Follow(ctx context.Context, v View, send func(Event) error) error {
	events, leave := l.watch(v) // before the list: what comes after it is not missed
	defer leave()
	from := readPosition(v.From)
	containers, err := l.containers(ctx, v)
	if err != nil && (len(from) == 0 || !cerrdefs.IsNotFound(err)) {
		return err
	}
	for _, c := range containers {
		if err := v.MayRead(ctx, c.Container); err != nil {
			return err
		}
	}
	reading, stop := context.WithCancel(ctx)
	defer stop()
	t := &turn{docker: l.docker, view: v, send: send, at: position{}, members: map[string]*member{}, from: make(chan found, groupLines)}
	if err := t.past(reading, containers, from); err != nil {
		return err
	}
	return t.follow(reading, events)
}

// runs tells whether a container writes, or will: one that restarts in a loop does.
func runs(c *docker.Detail) bool {
	return !slices.Contains([]string{"exited", "dead", "created", "removing"}, c.State)
}

// restarts tells whether a container stopped, and waits for Docker to start it.
func restarts(c *docker.Detail) bool { return c.State == "restarting" }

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
	at position
	// lines were read, and are not sent yet.
	lines []Line
	// from is what the readers give.
	from chan found

	// members are the containers of the view, by ID (passage.go). lost are the
	// places of those that are gone, and later the IDs of those that started, to be
	// looked at once the log of the one they replace is read.
	members     map[string]*member
	lost, later []string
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

// flush sends the lines read so far, if any.
func (t *turn) flush() error {
	if len(t.lines) == 0 {
		return nil
	}
	group := t.lines
	t.lines = nil
	return t.sendsLines(group)
}

func (t *turn) passes(id string, line Line) { t.at[id] = t.at[id].after(line.At) }

// past sends what the containers wrote until now, with a marker where one started,
// and says which ones do not run. from is where the view goes on from.
func (t *turn) past(ctx context.Context, containers []*docker.Detail, from position) error {
	most := t.view.Lines
	if most <= 0 {
		most = FirstLines
	}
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
	opened, gone := make([]bool, len(containers)), make([]bool, len(containers))
	holes := make([]bool, len(containers))
	err := together(ctx, len(containers), func(ctx context.Context, i int) error {
		c := containers[i]
		if c.State == "created" {
			return nil // it is new for the view until it starts
		}
		log, err := t.docker.PastLog(ctx, c.ID, docker.LogStart{Tail: most, Since: places[i].at})
		if cerrdefs.IsNotImplemented(err) {
			return nil
		}
		if err != nil {
			gone[i] = cerrdefs.IsNotFound(err)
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
		return err
	}

	t.loses(from, func(id string) bool {
		return slices.ContainsFunc(containers, func(c *docker.Detail) bool { return shortID(c.ID) == id && !gone[slices.Index(containers, c)] })
	})
	firsts := make([]time.Time, len(containers))
	for i, c := range containers {
		if !gone[i] {
			t.members[c.ID] = &member{Detail: c, down: !runs(c), unreadable: !opened[i] && c.State != "created"}
		}
		if len(lines.of[i]) > 0 {
			firsts[i] = lines.of[i][0].At
		}
	}
	starts := slices.DeleteFunc(t.starts(containers, from, firsts), func(s start) bool { return gone[s.of] })
	for i, c := range containers {
		// One that joins has a place once its marker is sent. One that cannot be read
		// has one too: it is not new at the next turn.
		if t.members[c.ID] != nil && c.State != "created" && !slices.ContainsFunc(starts, func(s start) bool { return s.joins && s.of == i }) {
			t.at[shortID(c.ID)] = lines.places[i] // an empty log is a place too
		}
	}
	if hole := slices.Contains(holes, true); goesOn && (hole || lines.gone > 0) {
		skipped := Skipped{}
		if !hole {
			skipped.Lines = &lines.gone
		}
		if err := t.sends(KindSkipped, skipped); err != nil {
			return err
		}
	}
	readable := slices.Contains(opened, true)
	if readable && (lines.kept == 0 || len(starts) > 0) {
		if err := t.sendsLines([]Line{}); err != nil {
			return err
		}
	}
	// begin sends the markers of the starts that come before a line, or all of them.
	begin := func(of int, line *Line) error {
		for len(starts) > 0 {
			s := starts[0]
			n := 0
			if line != nil && s.mark.At.After(line.At) {
				// The lines of a container stay after its marker, whatever their time.
				if n = slices.IndexFunc(starts, func(s start) bool { return s.joins && s.of == of }); n < 0 {
					return nil
				}
				s = starts[n]
			}
			starts = slices.Delete(starts, n, n+1)
			if s.joins {
				if err := t.flush(); err != nil {
					return err
				}
				t.at[shortID(containers[s.of].ID)] = lines.places[s.of]
			}
			if err := t.says(s.mark); err != nil {
				return err
			}
		}
		return nil
	}
	for lines.kept > 0 {
		i, line := lines.next()
		if err := begin(i, &line); err != nil {
			return err
		}
		t.passes(shortID(containers[i].ID), line)
		if t.lines = append(t.lines, line); len(t.lines) == groupLines {
			if err := t.flush(); err != nil {
				return err
			}
		}
	}
	if err := begin(-1, nil); err != nil {
		return err
	}
	if err := t.flush(); err != nil {
		return err
	}
	return t.presents(containers)
}

// presents says which containers cannot be read, and which do not run.
func (t *turn) presents(containers []*docker.Detail) error {
	for _, c := range containers {
		m := t.members[c.ID]
		if m == nil {
			continue
		}
		if m.unreadable {
			if err := t.says(Marker{What: MarkerUnreadable, Container: c.Name, Service: c.Service}); err != nil {
				return err
			}
		}
		// One that was only made is waited for while others run.
		if restarts(c) || !runs(c) && (c.State != "created" || t.nothingRuns()) {
			if err := t.saysEnd(m); err != nil {
				return err
			}
		}
	}
	if len(t.members) == 0 {
		return t.says(Marker{What: MarkerAbsent, Container: t.view.Container, Service: t.view.Service, NothingRuns: true})
	}
	return nil
}

// unlessGone is err, unless a container was removed meanwhile: the others of its
// stack are still read, and a view that goes on waits for the next one.
func (t *turn) unlessGone(err error) error {
	if t.view.Container != "" && len(readPosition(t.view.From)) == 0 {
		return err
	}
	return unlessGone(err)
}

// found is what the reader of a container has: a line, a mark, or why it leaves.
type found struct {
	id   string
	line *Line
	mark *Event // a Marker or a Skipped, without its Position
	// over: the log ended, or there is none. The reader left.
	over bool
	err  error
}

// follow sends each new line of the containers, and what happens to them, until ctx
// ends. Each of them has a reader while it runs.
func (t *turn) follow(ctx context.Context, events <-chan docker.Event) error {
	for _, m := range t.members {
		if !m.down && !m.ended && !m.unreadable {
			t.reads(ctx, m)
		}
	}
	tick := time.NewTicker(groupEvery)
	defer tick.Stop()
	for {
		var err error
		select {
		case f := <-t.from:
			switch {
			case f.err != nil:
				err = f.err
			case f.over:
				err = t.over(ctx, f.id)
			case f.mark != nil:
				if err = t.flush(); err == nil {
					err = t.sends(f.mark.Kind, f.mark.Data)
				}
			default:
				t.passes(shortID(f.id), *f.line) // before any sorting
				if t.lines = append(t.lines, *f.line); len(t.lines) == groupLines {
					err = t.flush()
				}
			}
		case e := <-events:
			err = t.happened(ctx, e)
		case <-tick.C:
			err = t.flush()
		case <-ctx.Done():
			err = ctx.Err()
		}
		if err != nil {
			_ = t.flush()
			return err
		}
	}
}

// reads has a reader give what a container writes from where the view is.
func (t *turn) reads(ctx context.Context, m *member) {
	m.reading = true
	go t.read(ctx, m.Detail, t.at[shortID(m.ID)], t.from)
}

// read gives what a container writes from a place on, until ctx ends or its log does.
func (t *turn) read(ctx context.Context, c *docker.Detail, from place, to chan<- found) {
	give := func(f found) bool {
		f.id = c.ID
		select {
		case to <- f:
			return true
		case <-ctx.Done():
			return false
		}
	}
	log, err := t.docker.FollowLog(ctx, c.ID, docker.LogStart{Tail: MostLines, Since: from.at})
	switch {
	case cerrdefs.IsNotImplemented(err):
		if !give(found{mark: &Event{Kind: KindMarker, Data: Marker{What: MarkerUnreadable, Container: c.Name, Service: c.Service}}}) {
			return
		}
		give(found{over: true})
		return
	case cerrdefs.IsNotFound(err):
		give(found{over: true})
		return
	case err != nil:
		give(found{err: err})
		return
	}
	defer log.Close()
	err = linesOf(log, c, from,
		func() bool { return give(found{mark: &Event{Kind: KindSkipped, Data: Skipped{}}}) },
		func(line Line) bool { return give(found{line: &line}) })
	switch {
	case errors.Is(err, io.EOF):
		give(found{over: true})
	case err != nil:
		give(found{err: err})
	}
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
