package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"
)

// maxLogPiece is what Docker gives of a line at once: it cuts the longer ones.
const maxLogPiece = 16 << 10

// maxLogFrame bounds what a piece may take in memory, whatever is announced.
const maxLogFrame = 1 << 20

// LogLine is a line that a container wrote, or a piece of one.
type LogLine struct {
	At time.Time
	// Stderr is set for the error output. A container with a terminal has only
	// one output.
	Stderr bool
	// Text is what the container wrote, without the end of the line: it can hold
	// anything, and need not be UTF-8.
	Text []byte
	// GoesOn is set when the line has another piece: the next LogLine of the same
	// output, with the same time.
	GoesOn bool
}

// LogStart is where a followed log begins: at the first line written at Since or
// after, within the last Tail lines. Docker counts each piece of a line as one.
type LogStart struct {
	Tail  int       // zero: all that Docker keeps
	Since time.Time // zero: whatever the time
}

// Log is the log of a container, being read.
type Log struct {
	from io.Closer
	in   *bufio.Reader
	tty  bool
}

// NewLog reads a log as Docker sends it: one raw stream for a container with a
// terminal, else frames that name the output. Both have the times.
func NewLog(from io.ReadCloser, tty bool) *Log {
	return &Log{from: from, in: bufio.NewReader(from), tty: tty}
}

// FollowLog gives the log of a container, then each line as it is written. It has
// no time limit: it lasts until the container stops, ctx ends or it is closed.
// Docker gives none for some log drivers ("none"): the error is then
// cerrdefs.IsNotImplemented.
func (c *Client) FollowLog(ctx context.Context, ref string, start LogStart) (*Log, error) {
	return c.log(ctx, ref, start, true)
}

// PastLog is FollowLog for what is written already: the log then ends, with io.EOF.
func (c *Client) PastLog(ctx context.Context, ref string, start LogStart) (*Log, error) {
	return c.log(ctx, ref, start, false)
}

func (c *Client) log(ctx context.Context, ref string, start LogStart, follow bool) (*Log, error) {
	if err := checkRef(ref); err != nil {
		return nil, err
	}
	res, err := c.api.ContainerInspect(ctx, ref, client.ContainerInspectOptions{})
	if err != nil {
		return nil, err
	}
	options := client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true, Timestamps: true, Follow: follow, Tail: "all"}
	if start.Tail > 0 {
		options.Tail = strconv.Itoa(start.Tail)
	}
	if !start.Since.IsZero() {
		options.Since = fmt.Sprintf("%d.%09d", start.Since.Unix(), start.Since.Nanosecond())
	}
	body, err := c.streams.ContainerLogs(ctx, res.Container.ID, options)
	if err != nil {
		return nil, err
	}
	return NewLog(body, res.Container.Config != nil && res.Container.Config.Tty), nil
}

// Close ends the log.
func (l *Log) Close() error { return l.from.Close() }

// Next waits for the next line. The error is io.EOF once the container has stopped,
// or at the end of a PastLog.
func (l *Log) Next() (LogLine, error) {
	if l.tty {
		return l.nextRaw()
	}
	return l.nextFrame()
}

// nextFrame reads "[output, 0, 0, 0, size (4 bytes)] time text".
func (l *Log) nextFrame() (LogLine, error) {
	var head [8]byte
	if _, err := io.ReadFull(l.in, head[:]); err != nil {
		return LogLine{}, err
	}
	size := binary.BigEndian.Uint32(head[4:])
	if size > maxLogFrame {
		return LogLine{}, fmt.Errorf("docker: a piece of log of %d bytes", size)
	}
	frame := make([]byte, size)
	if _, err := io.ReadFull(l.in, frame); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return LogLine{}, err
	}
	if stdcopy.StdType(head[0]) == stdcopy.Systemerr {
		return LogLine{}, fmt.Errorf("docker: reading the log: %s", frame)
	}
	at, text, _ := bytes.Cut(frame, []byte(" "))
	line := LogLine{Stderr: stdcopy.StdType(head[0]) == stdcopy.Stderr}
	var err error
	if line.At, err = time.Parse(time.RFC3339Nano, string(at)); err != nil {
		return LogLine{}, fmt.Errorf("docker: a line of log without its time: %w", err)
	}
	var ended bool
	line.Text, ended = bytes.CutSuffix(text, []byte("\n"))
	line.GoesOn = !ended && len(line.Text) >= maxLogPiece
	return line, nil
}

// nextRaw reads "time text\n". Nothing but its size tells a piece of a line.
func (l *Log) nextRaw() (LogLine, error) {
	at, err := l.in.ReadSlice(' ')
	if err != nil {
		if errors.Is(err, io.EOF) && len(at) > 0 {
			err = io.ErrUnexpectedEOF
		}
		return LogLine{}, err
	}
	var line LogLine
	if line.At, err = time.Parse(time.RFC3339Nano, string(at[:len(at)-1])); err != nil {
		return LogLine{}, fmt.Errorf("docker: a line of log without its time: %w", err)
	}
	for len(line.Text) < maxLogPiece {
		b, err := l.in.ReadByte()
		if errors.Is(err, io.EOF) || b == '\n' && err == nil {
			return line, nil
		}
		if err != nil {
			return LogLine{}, err
		}
		line.Text = append(line.Text, b)
	}
	line.GoesOn = true
	return line, nil
}
