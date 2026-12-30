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
	// GoesOn is set when the line may have another piece: the one of which
	// Continues is true.
	GoesOn bool
}

// Continues tells whether a line is the next piece of the last one of the same output.
// All the pieces of a line have its time; a container that stops in the middle of one
// writes another line next.
func (l LogLine) Continues(last LogLine) bool { return last.GoesOn && l.At.Equal(last.At) }

// LogStart is where a followed log begins: at the first line written at Since or
// after, within the last Tail lines. Docker counts each piece of a line as one.
type LogStart struct {
	Tail  int       // zero: all that Docker keeps
	Since time.Time // zero: whatever the time
}

// Log is the log of a container, being read.
type Log struct {
	from  io.Closer
	in    *bufio.Reader
	tty   bool
	after AfterFunc
	raw   rawPlace
}

// AfterFunc tells when the first line that a container wrote at a time, or after it, was
// written: zero without one.
type AfterFunc func(time.Time) (time.Time, error)

// ErrNotALog is what Next gives, wrapped, for a log that cannot be read any further:
// asking for it again gives the same. Other errors are those of the connection.
var ErrNotALog = errors.New("docker: this log cannot be read")

// NewLog reads a log as Docker sends it: one raw stream for a container with a
// terminal, else frames that name the output. Both have the times. after is only
// asked with a terminal; without it, a line without an end is one with the next.
func NewLog(from io.ReadCloser, tty bool, after AfterFunc) *Log {
	return &Log{from: from, in: bufio.NewReader(from), tty: tty, after: after}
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
		options.Since = sinceOf(start.Since)
	}
	body, err := c.streams.ContainerLogs(ctx, res.Container.ID, options)
	if err != nil {
		return nil, err
	}
	options.Follow = false
	if start.Tail > 0 {
		options.Tail = strconv.Itoa(2*start.Tail + 1000) // more was written since
	}
	after := func(since time.Time) (time.Time, error) {
		ctx, cancel := context.WithTimeout(ctx, mostAsking)
		defer cancel()
		options := options
		options.Since = sinceOf(since)
		body, err := c.streams.ContainerLogs(ctx, res.Container.ID, options)
		if err != nil {
			return time.Time{}, err
		}
		defer body.Close()
		at, err := readTime(bufio.NewReader(body))
		if errors.Is(err, io.EOF) {
			return time.Time{}, nil
		}
		return at, err
	}
	return NewLog(body, res.Container.Config != nil && res.Container.Config.Tty, after), nil
}

func sinceOf(at time.Time) string { return fmt.Sprintf("%d.%09d", at.Unix(), at.Nanosecond()) }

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
		return LogLine{}, fmt.Errorf("%w: a piece of %d bytes", ErrNotALog, size)
	}
	frame := make([]byte, size)
	if _, err := io.ReadFull(l.in, frame); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return LogLine{}, err
	}
	if stdcopy.StdType(head[0]) == stdcopy.Systemerr {
		return LogLine{}, fmt.Errorf("%w: %s", ErrNotALog, frame)
	}
	at, text, _ := bytes.Cut(frame, []byte(" "))
	line := LogLine{Stderr: stdcopy.StdType(head[0]) == stdcopy.Stderr}
	var err error
	if line.At, err = time.Parse(time.RFC3339Nano, string(at)); err != nil {
		return LogLine{}, fmt.Errorf("%w: a line without its time: %w", ErrNotALog, err)
	}
	var ended bool
	line.Text, ended = bytes.CutSuffix(text, []byte("\n"))
	line.GoesOn = !ended && len(line.Text) >= maxLogPiece
	return line, nil
}

// How a raw stream is read. It is "time text\n" for each line, but two kinds of text have
// no end, and the time that follows is in the middle of nowhere:
//   - a piece of a long line, cut at maxLogPiece bytes. What comes next has the time of
//     the line. Its size alone does not tell: json-file gives three bytes for each one that
//     is not UTF-8, or that the cut parted from its character;
//   - the last line of a container that stopped, when it started again since.
//
// What a container writes is hostile, and may hold such times. Only two begin
// something: that of the line itself, and the one Docker gives when it is asked what
// comes after that line. An app knows neither when it writes. What stays in
// doubt is then left in the text, where it shows: a next line that is older (the
// clock was set back), and whatever is past mostAsking.

// mostAsking is how long Docker may take to answer such questions, for one log: a
// container can make every line of its log ask one.
const mostAsking = 2 * time.Second

// rawPlace is where the reader is in a raw stream.
type rawPlace struct {
	at time.Time // of the line being read
	// inText: this time is read already. cut: the last piece was cut by its size, so its
	// line goes on after its time, which may come next.
	inText, cut bool
	// next is what comes after the line of the time nextOf, once asked.
	next, nextOf time.Time
	asked        time.Duration // how long it took, in all
}

// nextRaw reads a line, or a piece of one.
func (l *Log) nextRaw() (LogLine, error) {
	if !l.raw.inText {
		at, err := readTime(l.in)
		if err != nil {
			return LogLine{}, err
		}
		l.raw.at = at
	}
	cut := l.raw.cut
	l.raw.inText, l.raw.cut = false, false
	line := LogLine{At: l.raw.at}
	written := 0 // how many bytes of the text the container wrote, at least
	for {
		b, err := l.in.ReadByte()
		switch {
		case errors.Is(err, io.EOF) && cut && len(line.Text) == 0:
			return LogLine{}, err
		case errors.Is(err, io.EOF), err == nil && b == '\n':
			return line, nil
		case err != nil:
			return LogLine{}, err
		}
		line.Text = append(line.Text, b)
		if written++; bytes.HasSuffix(line.Text, []byte("\ufffd")) {
			written -= 2
		}
		if at, is := endsWithTime(line.Text); is && l.begins(at) {
			l.raw.at = at
			line.Text = line.Text[:len(line.Text)-len(timeShape)]
			if cut && len(line.Text) == 0 {
				line.At, cut, written = at, false, 0
				continue
			}
			line.GoesOn = at.Equal(line.At)
			l.raw.inText = true
			return line, nil
		}
		// Not in the middle of what may be a time, or one of those three bytes.
		if written >= maxLogPiece && (written >= maxLogPiece+len(timeShape) || !unfinished(line.Text)) {
			line.GoesOn = true
			l.raw.inText, l.raw.cut = true, true
			return line, nil
		}
	}
}

// begins tells whether a time found in the text of the line being read is one that
// Docker put there.
func (l *Log) begins(at time.Time) bool {
	if !at.After(l.raw.at) {
		return at.Equal(l.raw.at)
	}
	if !l.raw.nextOf.Equal(l.raw.at) {
		if l.after == nil || l.raw.asked >= mostAsking {
			return false
		}
		began := time.Now()
		next, err := l.after(l.raw.at.Add(1))
		l.raw.asked += time.Since(began)
		if err != nil {
			next = time.Time{}
		}
		l.raw.next, l.raw.nextOf = next, l.raw.at
	}
	return at.Equal(l.raw.next)
}

// readTime reads the time that a line begins with, and the space after it. The error is
// io.EOF when there is nothing more.
func readTime(in *bufio.Reader) (time.Time, error) {
	text, err := in.ReadSlice(' ')
	switch {
	case errors.Is(err, io.EOF) && len(text) > 0:
		return time.Time{}, io.ErrUnexpectedEOF
	case err != nil && !errors.Is(err, bufio.ErrBufferFull):
		return time.Time{}, err
	}
	at, err := time.Parse(time.RFC3339Nano, string(text[:len(text)-1]))
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: a line without its time: %w", ErrNotALog, err)
	}
	return at, nil
}

// timeShape is the time before each line, and the space after it, with 0 for any figure.
const timeShape = "0000-00-00T00:00:00.000000000Z "

func hasTimeShape(text []byte) bool {
	for i, b := range text {
		if want := timeShape[i]; b != want && (want != '0' || b < '0' || b > '9') {
			return false
		}
	}
	return true
}

// endsWithTime gives the time that a text ends with.
func endsWithTime(text []byte) (at time.Time, is bool) {
	from := len(text) - len(timeShape)
	if from < 0 || text[len(text)-1] != ' ' || !hasTimeShape(text[from:]) {
		return at, false
	}
	at, err := time.Parse(time.RFC3339Nano, string(text[from:len(text)-1]))
	return at, err == nil
}

// unfinished tells whether a text ends with the beginning of a time, or of U+FFFD.
func unfinished(text []byte) bool {
	if bytes.HasSuffix(text, []byte("\xef")) || bytes.HasSuffix(text, []byte("\xef\xbf")) {
		return true
	}
	for n := 1; n < len(timeShape); n++ {
		if hasTimeShape(text[len(text)-n:]) {
			return true
		}
	}
	return false
}
