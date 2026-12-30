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

	// nearLines is how far back a view that goes on first looks for its place. Docker reads
	// all that it is asked for, for each container and at every turn: with a hundred
	// that write a lot, MostLines keeps it busy for seconds, and the lines come late.
	nearLines = 1000

	// firstBytes bounds what a view begins with, whatever the number of lines.
	firstBytes = 2 << 20

	// Lines go out in groups, this often, of so many lines and bytes at most: that is
	// the rate past which lines are skipped, for all the containers of a view.
	groupEvery = 200 * time.Millisecond
	groupLines = 200
	groupBytes = 128 << 10
	// What waits to be sent, at most: what comes on top of it pushes the oldest out.
	// It is little, so that the newest lines come soon.
	waitingLines = 5 * groupLines
	waitingBytes = 5 * groupBytes
	// A burst, such as an app that starts, may be so much longer and goes out at once.
	// It then has to be saved again, by writing less than the rate.
	burstLines = 4000
	burstBytes = 400 // for each of these lines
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
	seats  *seats

	mu sync.Mutex
	// views are those being followed, by the events they are given.
	views map[chan docker.Event]View
}

// New returns the live logs of a Docker, with the DefaultLimits. Its events are to be
// given to Happened.
func New(d Docker) *Logs {
	return &Logs{docker: d, Limits: DefaultLimits, seats: newSeats(), views: map[chan docker.Event]View{}}
}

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
	MarkerUnreadable = "unreadable" // Docker keeps no log it can give back, or not all of it
	MarkerAbsent     = "absent"     // the service, or the stack, has no container, or the container is gone
	MarkerLeftOut    = "left_out"   // it came to the view past the Limits: its log is not shown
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

func markerOf(what string, c *docker.Detail) Marker {
	return Marker{What: what, Container: c.Name, Service: c.Service}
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
// not there, or that may not be read, or no seat left (TooMany). Once the view goes on from another one, a
// container that is gone is waited for.
//
// A browser that reads slowly holds nothing back: lines are then skipped.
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
	seat, err := l.seats.take(ctx, l.Limits, wanted{
		viewer: v.Viewer, what: strings.Join([]string{v.Container, v.Stack, v.Service}, "/"), containers: len(containers), goesOn: len(from) > 0,
	})
	if err != nil {
		return err
	}
	defer func() { seat.leaves(context.Cause(ctx)) }()
	reading, stop := context.WithCancel(ctx)
	defer stop()
	t := &turn{docker: l.docker, view: v, send: send, seat: seat, members: map[string]*member{}, ended: make(chan found)}
	containers, out := fitting(containers, from, seat.room)
	first, err := t.past(reading, containers, from)
	if err != nil {
		return err
	}
	for _, c := range out {
		t.leavesOut(c)
	}
	return t.follow(reading, first, events)
}

// fitting gives the containers there is room for, those that the view had first, and
// the others.
func fitting(containers []*docker.Detail, had position, room int) (in, out []*docker.Detail) {
	if len(containers) <= room {
		return containers, nil
	}
	slices.SortStableFunc(containers, func(a, b *docker.Detail) int {
		_, a1 := had[shortID(a.ID)]
		_, b1 := had[shortID(b.ID)]
		switch {
		case a1 == b1:
			return 0
		case a1:
			return -1
		}
		return 1
	})
	return containers[:room], containers[room:]
}

func (t *turn) leavesOut(c *docker.Detail) {
	t.says(markerOf(MarkerLeftOut, c), "")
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

// turn is a view being sent. One goroutine sends what is queued (sending), one reads
// each log, and one says what happens to the containers: none of them waits for the
// browser but the first.
type turn struct {
	docker Docker
	view   View
	send   func(Event) error
	seat   *seat
	// news is what comes after the first lines.
	news *queue
	// ended is what the readers say when they leave.
	ended chan found

	// members are the containers of the view, by ID (passage.go). lost are the
	// places of those that are gone, and later the IDs of those that started, to be
	// looked at once the log of the one they replace is read. The places of forgets are
	// forgotten with the next marker.
	members              map[string]*member
	lost, later, forgets []string
}

// past reads what the containers wrote until now, with a marker where one started,
// and says which ones do not run. from is where the view goes on from.
func (t *turn) past(ctx context.Context, containers []*docker.Detail, from position) (*queue, error) {
	most := t.view.Lines
	if most <= 0 {
		most = FirstLines
	}
	goesOn := len(from) > 0
	if goesOn || most > MostLines {
		most = MostLines
	}
	first := newQueue(most, firstBytes)
	for _, c := range containers {
		// A container that an earlier view did not have is new: all of it is.
		first.starts(shortID(c.ID), from[shortID(c.ID)], false)
	}
	opened, gone, broke := make([]bool, len(containers)), make([]bool, len(containers)), make([]bool, len(containers))
	err := together(ctx, len(containers), func(ctx context.Context, i int) error {
		c := containers[i]
		if c.State == "created" {
			return nil // it is new for the view until it starts
		}
		at := from[shortID(c.ID)]
		start := docker.LogStart{Tail: most, Since: at.at}
		if goesOn && at.lines == 0 {
			start.Tail++ // one too many: nothing else tells that lines are missing
		}
		log, err := open(ctx, t.docker.PastLog, c.ID, start, at)
		if cerrdefs.IsNotImplemented(err) {
			return nil
		}
		if err != nil {
			gone[i] = cerrdefs.IsNotFound(err)
			return t.unlessGone(err)
		}
		defer log.Close()
		opened[i] = true
		pieces, err := linesOf(log, at, first.misses, func(line docker.LogLine) { first.add(c, line) })
		if pieces > MostLines {
			first.misses()
		}
		if errors.Is(err, docker.ErrNotALog) { // the others can still be read
			broke[i], err = true, nil
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if !goesOn { // what is missing is what was asked for, and did not fit
		first.gone = min(most, first.gone+first.lines) - first.lines
	}

	t.loses(from, func(id string) bool {
		return slices.ContainsFunc(containers, func(c *docker.Detail) bool { return shortID(c.ID) == id && !gone[slices.Index(containers, c)] })
	})
	for _, id := range t.lost {
		first.starts(id, from[id], true)
	}
	firsts := make([]time.Time, len(containers))
	for i, c := range containers {
		s := first.source(shortID(c.ID))
		if len(s.queue) > 0 {
			firsts[i] = s.queue[0].at
		}
		if gone[i] {
			continue
		}
		t.members[c.ID] = &member{Detail: c, down: !runs(c), unreadable: (!opened[i] || broke[i]) && c.State != "created"}
		// An empty log is a place too. One that cannot be read has one as well: it is
		// not new at the next turn.
		s.known = c.State != "created"
	}
	first.of = slices.DeleteFunc(first.of, func(s *source) bool { return s.id != "" && !s.known })
	starts := slices.DeleteFunc(t.starts(containers, from, firsts), func(s start) bool { return gone[s.of] })
	for _, s := range starts {
		id := shortID(containers[s.of].ID)
		if s.joins {
			first.source(id).known = false // until its marker is sent
		}
		first.puts(s.mark, id, s.joins, s.forgets)
	}
	first.begins = slices.Contains(opened, true) && (first.lines == 0 || len(starts) > 0)
	t.news = first.after(waitingLines+burstLines, waitingBytes+burstLines*burstBytes)
	t.news.fair = true
	t.presents(containers)
	return first, nil
}

// presents says which containers cannot be read, and which do not run.
func (t *turn) presents(containers []*docker.Detail) {
	for _, c := range containers {
		m := t.members[c.ID]
		if m == nil {
			continue
		}
		if m.unreadable {
			t.says(markerOf(MarkerUnreadable, c), "")
		}
		// One that was only made is waited for while others run.
		if restarts(c) || !runs(c) && (c.State != "created" || t.nothingRuns()) {
			t.saysEnd(m)
		}
	}
	if len(t.members) == 0 {
		t.says(Marker{What: MarkerAbsent, Container: t.view.Container, Service: t.view.Service, NothingRuns: true}, "")
	}
}

// unlessGone is err, unless a container was removed meanwhile: the others of its
// stack are still read, and a view that goes on waits for the next one.
func (t *turn) unlessGone(err error) error {
	if t.view.Container != "" && len(readPosition(t.view.From)) == 0 {
		return err
	}
	return unlessGone(err)
}

// found is why the reader of a container leaves: its log ended, or there is none, or
// it failed.
type found struct {
	id  string
	err error
}

// follow sends the first lines, then each new line of the containers and what happens
// to them, until ctx ends. Each of them has a reader while it runs.
func (t *turn) follow(ctx context.Context, first *queue, events <-chan docker.Event) error {
	for _, m := range t.members {
		if !m.down && !m.ended && !m.unreadable && t.seat.follows() {
			t.reads(ctx, m)
		}
	}
	over, sent := make(chan struct{}), make(chan error, 1)
	go func() { sent <- t.sending(first, over) }()
	for {
		var err error
		select {
		case f := <-t.ended:
			if err = f.err; err == nil {
				err = t.over(ctx, f.id)
			}
		case e := <-events:
			err = t.happened(ctx, e)
		case err := <-sent:
			return err
		case <-ctx.Done():
			err = context.Cause(ctx)
		}
		if err != nil {
			close(over) // what was read until now is still sent
			if failed := <-sent; failed != nil {
				return failed
			}
			return err
		}
	}
}

// sending sends what is queued, at its rate, until it fails or the turn is over.
func (t *turn) sending(first *queue, over <-chan struct{}) error {
	for {
		batches := first.take(groupLines, groupBytes)
		if len(batches) == 0 {
			break
		}
		if err := t.sends(batches); err != nil {
			return err
		}
	}
	tick := time.NewTicker(groupEvery)
	defer tick.Stop()
	burst := burstLines
	for last := false; ; {
		sent, err := t.sendsGroup()
		for more := sent; err == nil && more > 0 && (last || burst > 0); {
			more, err = t.sendsGroup()
			sent += more
			if !last {
				burst -= more
			}
		}
		if err != nil || last {
			return err
		}
		if t.news.empty() { // sent is all that came since the last tick
			burst += max(0, groupLines-sent)
		}
		burst = min(max(burst, 0), burstLines)
		t.news.holds(waitingLines+burst, waitingBytes+burst*burstBytes)
		select {
		case <-tick.C:
		case <-over:
			last = true
		}
	}
}

// sendsGroup sends a group of what is queued, and tells how many lines and markers it had.
func (t *turn) sendsGroup() (int, error) {
	batches := t.news.take(groupLines, groupBytes)
	sent := 0
	for _, b := range batches {
		sent += max(1, len(b.lines))
	}
	return sent, t.sends(batches)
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

// reads has a reader queue what a container writes from where the view is. It has a
// seat already (seat.follows).
func (t *turn) reads(ctx context.Context, m *member) {
	m.reading = true
	c := m.Detail
	from, _ := t.news.place(shortID(c.ID))
	go func() {
		select {
		case t.ended <- found{c.ID, t.read(ctx, c, from)}:
		case <-ctx.Done():
		}
	}()
}

// read queues what a container writes from a place on, until ctx ends or its log does.
func (t *turn) read(ctx context.Context, c *docker.Detail, from place) error {
	start := docker.LogStart{Tail: MostLines, Since: from.at}
	if from.lines == 0 {
		start.Tail = 0 // it had written nothing: all of it is new
	}
	log, err := open(ctx, t.docker.FollowLog, c.ID, start, from)
	switch {
	case cerrdefs.IsNotImplemented(err):
		t.news.says(markerOf(MarkerUnreadable, c), "", nil)
		return nil
	case cerrdefs.IsNotFound(err):
		return nil
	case err != nil:
		return err
	}
	defer log.Close()
	_, err = linesOf(log, from, t.news.misses, func(line docker.LogLine) { t.news.add(c, line) })
	if errors.Is(err, docker.ErrNotALog) {
		t.news.says(markerOf(MarkerUnreadable, c), "", nil)
		return nil
	}
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// opened is a log whose first line may be read already.
type opened struct {
	*docker.Log
	first *docker.LogLine
}

func (o *opened) Next() (docker.LogLine, error) {
	if first := o.first; first != nil {
		o.first = nil
		return *first, nil
	}
	return o.Log.Next()
}

// open opens the log of a container, that a view has up to a place, in the newest lines
// first and from start if the place is not there.
func open(ctx context.Context, ask func(context.Context, string, docker.LogStart) (*docker.Log, error), id string, start docker.LogStart, at place) (*opened, error) {
	if at.lines > 0 && at.lines < nearLines && start.Tail > nearLines {
		near := start
		near.Tail = nearLines
		log, err := ask(ctx, id, near)
		if err != nil {
			return nil, err
		}
		first, err := log.Next()
		if err == nil && first.At.Equal(at.at) {
			return &opened{log, &first}, nil
		}
		_ = log.Close()
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, docker.ErrNotALog) {
			return nil, err
		}
	}
	log, err := ask(ctx, id, start)
	if err != nil {
		return nil, err
	}
	return &opened{Log: log}, nil
}

// linesOf gives the lines of a log but those that the view has (from), until the log
// ends, with its error, and tells how many pieces Docker gave. hole is called first
// when lines are missing after from.
func linesOf(log *opened, from place, hole func(), give func(docker.LogLine)) (pieces int, err error) {
	last := map[bool]docker.LogLine{} // by output
	for first := true; ; pieces++ {
		piece, err := log.Next()
		if err != nil {
			return pieces, err
		}
		rest := piece.Continues(last[piece.Stderr])
		last[piece.Stderr] = piece
		if rest {
			continue // its line is given already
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
