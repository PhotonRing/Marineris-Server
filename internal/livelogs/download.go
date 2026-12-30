package livelogs

import (
	"bufio"
	"context"
	"errors"
	"io"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
)

// mostWaiting is how much of one output waits for the end of a long line of the
// other. Past it, that line goes on below.
const mostWaiting = 1 << 20

// Download is all that Docker keeps of the log of a container, to send as a file. It is
// read as it is sent, and never held in memory.
type Download struct {
	// Container is the one Docker found.
	Container docker.Container
	log       *docker.Log
	seat      *seat
}

// Download opens the log of v.Container, for v.Viewer, until ctx ends. MayRead is asked
// first, as Follow does; the error is TooMany when there is no place left, and
// cerrdefs.IsNotImplemented when Docker has no log to give back.
func (l *Logs) Download(ctx context.Context, v View) (*Download, error) {
	c, err := l.docker.Inspect(ctx, v.Container)
	if err != nil {
		return nil, err
	}
	if err := v.MayRead(ctx, c.Container); err != nil {
		return nil, err
	}
	seat, err := l.places.take(ctx, l.Limits, wanted{viewer: v.Viewer, what: c.ID, containers: 1, download: true})
	if err != nil {
		return nil, err
	}
	log, err := l.docker.PastLog(ctx, c.ID, docker.LogStart{})
	if err != nil {
		seat.leaves(nil)
		return nil, err
	}
	return &Download{Container: c.Container, log: log, seat: seat}, nil
}

// Close ends the download, and frees its place.
func (d *Download) Close() {
	_ = d.log.Close()
	d.seat.leaves(nil)
}

// Send writes the log, a line after its time in UTC, as shown but whole. Without an
// error, all of it is written.
func (d *Download) Send(to io.Writer) error {
	f := file{out: bufio.NewWriterSize(to, 64<<10)}
	for {
		piece, err := d.log.Next()
		if errors.Is(err, io.EOF) {
			for f.line != nil {
				f.ends()
			}
			return f.out.Flush()
		}
		if err != nil {
			return err
		}
		f.adds(piece)
		if f.failed != nil {
			return f.failed
		}
	}
}

// file writes the pieces of a log as lines, those of each output whole.
type file struct {
	out    *bufio.Writer
	failed error
	// line is the one being written, and last its last piece; nil between two lines.
	line *cleaner
	last docker.LogLine
	// waiting are pieces of the other output.
	waiting []docker.LogLine
	bytes   int
}

func (f *file) adds(piece docker.LogLine) {
	if f.line != nil && piece.Stderr == f.last.Stderr && !piece.Continues(f.last) {
		f.ends() // the container stopped in the middle of it
	}
	if f.line != nil && piece.Stderr != f.last.Stderr {
		f.waiting = append(f.waiting, piece)
		if f.bytes += len(piece.Text) + 100; f.bytes > mostWaiting { // what a piece takes beside its text
			f.ends()
		}
		return
	}
	if f.line == nil {
		f.line = &cleaner{}
		f.writes(piece.At.UTC().Format(time.RFC3339Nano) + " ")
	}
	f.last = piece
	f.writes(f.line.adds(piece.Text, piece.GoesOn))
	if !piece.GoesOn {
		f.ends()
	}
}

// ends ends the line being written, and writes what waited for it.
func (f *file) ends() {
	f.writes("\n")
	waiting := f.waiting
	f.line, f.waiting, f.bytes = nil, nil, 0
	for _, piece := range waiting {
		f.adds(piece)
	}
}

func (f *file) writes(text string) {
	if _, err := f.out.WriteString(text); err != nil {
		f.failed = err
	}
}
