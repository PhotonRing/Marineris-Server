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
	Inspect(ctx context.Context, ref string) (*docker.Detail, error)
	FollowLog(ctx context.Context, ref string, start docker.LogStart) (*docker.Log, error)
}

// Logs gives the live logs.
type Logs struct{ docker Docker }

// New returns the live logs of a Docker.
func New(d Docker) *Logs { return &Logs{docker: d} }

// View is what someone looks at.
type View struct {
	// Container is a name, an ID or the start of one.
	Container string
	// Lines is how many it begins with: FirstLines when zero, at most MostLines.
	Lines int
	// From is the Position of the last Event of an earlier view, which this one
	// goes on from; "" for a new one. One that cannot be read counts as "".
	From string
	// MayRead returns why a container may not be read: Follow then returns that
	// error. It is given the container Docker finds, whatever Container is.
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
	// Text is safe to show as text, and only as text (plain).
	Text string `json:"text"`
	// Cut is set when the line was longer than what is shown of it.
	Cut bool `json:"cut,omitempty"`
}

// What a Marker says.
const (
	MarkerStopped    = "stopped"
	MarkerUnreadable = "unreadable" // Docker keeps no log it can give back
)

// Marker is what happened to a container, or to its log. A view that goes on from
// another one says again what still holds, with the same time.
type Marker struct {
	What      string `json:"what"`
	Container string `json:"container"`
	Service   string `json:"service,omitempty"`
	// At is when it happened, if it is known.
	At time.Time `json:"at,omitzero"`
	// ExitCode is that of a container that stopped, nil when it never ran.
	ExitCode *int `json:"exit_code,omitempty"`
}

// Skipped is a hole in the log: Lines is nil when nobody knows how many are missing.
type Skipped struct {
	Lines *int `json:"lines"`
}

// found is what the reader of a container has: a line, a mark, that it has begun
// to read (none of them), or why it cannot go on.
type found struct {
	line *Line
	mark *Event // a Marker or a Skipped, without its Position
	err  error
}

// Follow gives the events of a view to send, one after the other, until ctx ends,
// send fails or Docker does: it always returns an error. The first event has lines,
// or none for an empty log, unless a marker says that it cannot be read. What was
// read when ctx ends is still sent.
//
// An error before the first event is about the view itself: a container that is
// not there, or that may not be read.
func (l *Logs) Follow(ctx context.Context, v View, send func(Event) error) error {
	d, err := l.docker.Inspect(ctx, v.Container)
	if err != nil {
		return err
	}
	if err := v.MayRead(ctx, d.Container); err != nil {
		return err
	}
	if v.Lines <= 0 {
		v.Lines = FirstLines
	}
	v.Lines = min(v.Lines, MostLines)
	id := shortID(d.ID)
	at := position{} // of this container only, whatever else From names
	was, goesOn := readPosition(v.From)[id]
	start := docker.LogStart{Tail: v.Lines}
	if goesOn {
		at[id] = was
		start = docker.LogStart{Tail: MostLines, Since: was.at}
	}

	reading, stop := context.WithCancel(ctx)
	defer stop()
	from := make(chan found, groupLines)
	go l.read(reading, d, start, was, from)

	lines := []Line{}
	begun := false // something was sent
	flush := func() error {
		group := lines
		lines = []Line{}
		begun = true
		return send(Event{KindLines, group, at.String()})
	}
	tick := time.NewTicker(groupEvery)
	defer tick.Stop()
	opened := false
	for {
		var err error
		select {
		case f := <-from:
			switch {
			case f.err != nil:
				if len(lines) > 0 {
					_ = flush()
				}
				return f.err
			case f.mark != nil:
				if len(lines) > 0 || opened && !begun {
					err = flush()
				}
				if err == nil {
					begun = true
					err = send(Event{f.mark.Kind, f.mark.Data, at.String()})
				}
			case f.line != nil:
				at.passes(id, f.line.At) // before any sorting
				if lines = append(lines, *f.line); len(lines) == groupLines {
					err = flush()
				}
			default:
				opened = true
				at[id] = was // an empty log is a place too
			}
		case <-tick.C:
			if len(lines) > 0 || opened && !begun {
				err = flush()
			}
		case <-ctx.Done():
			if len(lines) > 0 || opened && !begun {
				_ = flush()
			}
			return ctx.Err()
		}
		if err != nil {
			return err
		}
	}
}

// read gives what a container writes from start on, but the lines that the view has
// (from), until ctx ends or its log does.
func (l *Logs) read(ctx context.Context, d *docker.Detail, start docker.LogStart, from place, to chan<- found) {
	give := func(f found) bool {
		select {
		case to <- f:
			return true
		case <-ctx.Done():
			return false
		}
	}
	log, err := l.docker.FollowLog(ctx, d.ID, start)
	says := func(m Marker) { give(found{mark: &Event{Kind: KindMarker, Data: m}}) }
	if cerrdefs.IsNotImplemented(err) {
		says(Marker{What: MarkerUnreadable, Container: d.Name, Service: d.Service})
		return
	}
	if err != nil {
		give(found{err: err})
		return
	}
	defer log.Close()
	if !give(found{}) {
		return
	}
	first := true
	goesOn := map[bool]bool{} // by output: the next piece is the rest of a line given already
	for {
		piece, err := log.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			give(found{err: err})
			return
		}
		rest := goesOn[piece.Stderr]
		goesOn[piece.Stderr] = piece.GoesOn
		if rest {
			continue
		}
		if first && from.lines > 0 && !piece.At.Equal(from.at) {
			from.lines = 0
			if !give(found{mark: &Event{Kind: KindSkipped, Data: Skipped{}}}) {
				return
			}
		}
		first = false
		if from.lines > 0 {
			from.lines-- // the view has it
			continue
		}
		line := &Line{Container: d.Name, Service: d.Service, At: piece.At, Output: "stdout", Text: plain(piece.Text), Cut: piece.GoesOn}
		if piece.Stderr {
			line.Output = "stderr"
		}
		if !give(found{line: line}) {
			return
		}
	}
	switch d.State { // as it was before the log was read
	case "exited", "dead":
		says(Marker{What: MarkerStopped, Container: d.Name, Service: d.Service, At: d.FinishedAt, ExitCode: &d.ExitCode})
	case "created":
		says(Marker{What: MarkerStopped, Container: d.Name, Service: d.Service})
	}
}
