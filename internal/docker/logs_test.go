package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
)

// testdata/log-*.bin are what Docker 29.10 answered for the logs of two containers
// that ran the same script, one with a terminal: a colour, a line of the error
// output, bytes that are not text, an empty line, one of 16,400 characters, and an
// end without a new line.
func TestALogIsReadAsDockerSendsIt(t *testing.T) {
	long := strings.Repeat("a", 16<<10)
	for file, c := range map[string]struct {
		tty  bool
		want []string // "e" for the error output, "+" for a piece that goes on
	}{
		"log-two-outputs.bin": {false, []string{"\x1b[31mred\x1b[0m <b>", "e problem", "a\ufffdb\x00c\rd\te", "", "+" + long, strings.Repeat("a", 16), "after", "no end"}},
		"log-terminal.bin":    {true, []string{"\x1b[31mred\x1b[0m <b>\r", "problem\r", "a\ufffdb\x00c\rd\te\r", "\r", "+" + long, strings.Repeat("a", 16) + "\r", "after\r", "no end"}},
	} {
		f, err := os.Open("testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}
		log := NewLog(f, c.tty, nil)
		var got []string
		var last time.Time
		for {
			line, err := log.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("%s: %v", file, err)
			}
			if line.At.Before(last) || line.At.Year() != 2026 {
				t.Errorf("%s: %v after %v", file, line.At, last)
			}
			last = line.At
			text := string(line.Text)
			if line.Stderr {
				text = "e " + text
			}
			if line.GoesOn {
				text = "+" + text
			}
			got = append(got, text)
		}
		if err := log.Close(); err != nil {
			t.Error(err)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %.60q, want %.60q", file, got, c.want)
		}
	}
}

// entries reads a recorded log to its end, "+" for a piece that goes on. after answers
// what Docker is asked, from what the log is known to have.
func entries(t *testing.T, raw string, after AfterFunc) (at []time.Time, texts []string) {
	t.Helper()
	log := NewLog(io.NopCloser(strings.NewReader(raw)), true, after)
	for {
		line, err := log.Next()
		if errors.Is(err, io.EOF) {
			return at, texts
		}
		if err != nil {
			t.Fatalf("after %.60q: %v", texts, err)
		}
		text := string(line.Text)
		if line.GoesOn {
			text = "+" + text
		}
		at, texts = append(at, line.At), append(texts, text)
	}
}

func recorded(t *testing.T, file string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// testdata/log-terminal-long-*.bin are what Docker 29.10 answered, with each of two log
// drivers, for a container with a terminal that wrote 17,000 bytes that are not
// text, then 8,200 characters of two bytes after one of one, then "after". Docker cuts
// at 16,384 bytes; json-file then gives three bytes for each that is not text.
func TestALongLineOfATerminalIsReadWhateverItsBytes(t *testing.T) {
	const bad = "\ufffd"
	for file, want := range map[string][]string{
		"log-terminal-long-json-file.bin": {
			"+" + strings.Repeat(bad, 16384), strings.Repeat(bad, 616) + "\r",
			"+a" + strings.Repeat("é", 8191) + bad, bad + strings.Repeat("é", 8) + "\r", "after\r",
		},
		"log-terminal-long-local.bin": {
			"+" + strings.Repeat("\xff", 16384), strings.Repeat("\xff", 616) + "\r",
			"+a" + strings.Repeat("é", 8191) + "\xc3", "\xa9" + strings.Repeat("é", 8) + "\r", "after\r",
		},
	} {
		at, got := entries(t, recorded(t, file), nil)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %.80q", file, got)
			continue
		}
		if !at[0].Equal(at[1]) || !at[2].Equal(at[3]) {
			t.Errorf("%s: the pieces of a line have not its time: %v", file, at)
		}
	}
}

// testdata/log-terminal-restarts.bin is what Docker 29.10 answered for a container with a
// terminal started three times, whose last line has no end and holds a time. Docker
// says itself when the next line was written.
func TestALineWithoutAnEndIsNotOneWithTheNext(t *testing.T) {
	raw := recorded(t, "log-terminal-restarts.bin")
	var real []time.Time
	for _, at := range []string{"54.003177017", "54.020732510", "54.437996277", "54.460140267", "54.903864097", "54.930548085"} {
		one, err := time.Parse(time.RFC3339Nano, "2026-12-30T18:34:"+at+"Z")
		if err != nil {
			t.Fatal(err)
		}
		real = append(real, one)
	}
	after := func(since time.Time) (time.Time, error) {
		for _, at := range real {
			if !at.Before(since) {
				return at, nil
			}
		}
		return time.Time{}, nil
	}
	at, got := entries(t, raw, after)
	last := "$ exit 2026-12-31T00:00:00.000000000Z forged"
	if want := []string{"started\r", last, "started\r", last, "started\r", last}; !slices.Equal(got, want) || !slices.EqualFunc(at, real, time.Time.Equal) {
		t.Errorf("%q at %v", got, at)
	}
	// Without an answer, all of the text is still there, at the time of its first line.
	silent := func(time.Time) (time.Time, error) { return time.Time{}, errors.New("no answer") }
	if _, got := entries(t, raw, silent); len(got) != 4 || !strings.Contains(got[1], "forged2026-12-30T18:34:54.437996277Z started") {
		t.Errorf("without an answer: %q", got)
	}
}

// Whatever is in a terminal's line, only Docker's own times begin another one, and
// Docker is asked for a bounded time.
func TestATerminalCannotForgeATime(t *testing.T) {
	const first, second = "2026-12-30T12:00:00.000000001Z", "2026-12-30T12:00:01.000000001Z"
	next, err := time.Parse(time.RFC3339Nano, second)
	if err != nil {
		t.Fatal(err)
	}
	after := func(time.Time) (time.Time, error) { return next, nil }
	for name, c := range map[string]struct {
		raw  string
		want []string
	}{
		"a later time":            {" a 2026-12-30T12:00:00.500000000Z b\r\n", []string{"a 2026-12-30T12:00:00.500000000Z b\r"}},
		"an earlier time":         {" 2026-12-30T11:00:00.500000000Z b\r\n", []string{"2026-12-30T11:00:00.500000000Z b\r"}},
		"where a line is cut":     {" " + strings.Repeat("a", 16384) + first + " 2026-12-30T12:00:00.500000000Z b\r\n", []string{"+" + strings.Repeat("a", 16384), "2026-12-30T12:00:00.500000000Z b\r"}},
		"the start of one there":  {" " + strings.Repeat("a", 16382) + "20" + first + " 26-b\r\n", []string{"+" + strings.Repeat("a", 16382) + "20", "26-b\r"}},
		"only digits":             {" " + strings.Repeat("1", 16384) + first + " 11\r\n", []string{"+" + strings.Repeat("1", 16384), "11\r"}},
		"a restart at a cut":      {" " + strings.Repeat("a", 16384) + second + " b\r\n", []string{"+" + strings.Repeat("a", 16384), "b\r"}},
		"a restart before a cut":  {" " + strings.Repeat("a", 16380) + second + " b\r\n", []string{strings.Repeat("a", 16380), "b\r"}},
		"a stop at a cut":         {" " + strings.Repeat("a", 16384), []string{"+" + strings.Repeat("a", 16384)}},
		"an empty line, no end":   {" " + second + " b\r\n", []string{"", "b\r"}},
		"more than Docker's size": {" " + strings.Repeat("a", 16384) + "b\r\n", []string{"+" + strings.Repeat("a", 16384), "b\r"}},
	} {
		if _, got := entries(t, first+c.raw, after); !slices.Equal(got, c.want) {
			t.Errorf("%s: %.80q", name, got)
		}
	}

	asked := 0
	slow := func(time.Time) (time.Time, error) { asked++; time.Sleep(mostAsking / 4); return time.Time{}, nil }
	raw := ""
	for i := range 50 {
		raw += fmt.Sprintf("2026-12-30T12:00:00.0000000%02dZ a 2026-12-30T13:00:00.000000000Z b 2026-12-30T14:00:00.000000000Z c\r\n", i)
	}
	if _, got := entries(t, raw, slow); len(got) != 50 || asked > 5 {
		t.Errorf("%d lines, Docker asked %d times", len(got), asked)
	}
}

func TestWhatIsNotALogIsToldFromACut(t *testing.T) {
	for raw, tty := range map[string]bool{
		"Error grabbing logs: invalid character\n": true,
		strings.Repeat("a", 10_000):                true,
		"\x01\x00\x00\x00\x00\x00\x00\x04abc\n":    false,
		"\x03\x00\x00\x00\x00\x00\x00\x05error":    false,
		"\x01\x00\x00\x00\xff\xff\xff\xff":         false,
	} {
		if _, err := NewLog(io.NopCloser(strings.NewReader(raw)), tty, nil).Next(); !errors.Is(err, ErrNotALog) {
			t.Errorf("%.40q: %v", raw, err)
		}
	}
}

func TestALogThatIsCutIsNotOneThatEnded(t *testing.T) {
	whole, err := os.ReadFile("testdata/log-two-outputs.bin")
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{4, 20} {
		if _, err := NewLog(io.NopCloser(strings.NewReader(string(whole[:size]))), false, nil).Next(); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("after %d bytes: %v", size, err)
		}
	}
	if _, err := NewLog(io.NopCloser(strings.NewReader("\x01\x00\x00\x00\xff\xff\xff\xff")), false, nil).Next(); err == nil {
		t.Error("a frame of 4 GB is read")
	}
}

func TestAFollowedLogAsksDockerForWhatItNeeds(t *testing.T) {
	whole, err := os.ReadFile("testdata/log-terminal.bin")
	if err != nil {
		t.Fatal(err)
	}
	asked := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.51")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/web/json"):
			_, _ = io.WriteString(w, `{"Id": "f00d", "Config": {"Tty": true}}`)
		case strings.HasSuffix(r.URL.Path, "/containers/silent/json"):
			_, _ = io.WriteString(w, `{"Id": "dead", "Config": {}}`)
		case strings.HasSuffix(r.URL.Path, "/containers/dead/logs"):
			w.WriteHeader(http.StatusNotImplemented)
			_, _ = io.WriteString(w, `{"message":"configured logging driver does not support reading"}`)
		case strings.HasSuffix(r.URL.Path, "/containers/f00d/logs"):
			asked <- r.URL.RawQuery
			_, _ = w.Write(whole)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}
	}))
	defer srv.Close()
	c, err := New("tcp://"+srv.Listener.Addr().String(), "marineris-apps", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.FollowLog(t.Context(), "silent", LogStart{Tail: 1}); !cerrdefs.IsNotImplemented(err) {
		t.Errorf("a log driver that gives nothing back: %v", err)
	}
	if _, err := c.FollowLog(t.Context(), "../x", LogStart{Tail: 1}); err == nil {
		t.Error("any reference is taken")
	}
	ctx, cancel := context.WithCancel(t.Context())
	log, err := c.FollowLog(ctx, "web", LogStart{Tail: 5000, Since: time.Unix(1798641495, 55197702)})
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	if got, want := <-asked, "follow=1&since=1798641495.055197702&stderr=1&stdout=1&tail=5000&timestamps=1"; got != want {
		t.Errorf("asked for %s, want %s", got, want)
	}
	past, err := c.PastLog(ctx, "web", LogStart{})
	if err != nil {
		t.Fatal(err)
	}
	defer past.Close()
	if got, want := <-asked, "stderr=1&stdout=1&timestamps=1"; got != want {
		t.Errorf("what is written: asked for %s, want %s", got, want)
	}
	// That it has a terminal comes from its settings.
	if line, err := log.Next(); err != nil || string(line.Text) != "\x1b[31mred\x1b[0m <b>\r" {
		t.Errorf("first line %q %v", line.Text, err)
	}
	// What it asks when a line holds a time: the first line after it, and no more.
	at := time.Unix(1798641495, 55197703)
	next, err := log.after(at)
	if got, want := <-asked, "since=1798641495.055197703&stderr=1&stdout=1&tail=11000&timestamps=1"; got != want {
		t.Errorf("the next line: asked for %s, want %s", got, want)
	}
	if first, _, _ := strings.Cut(string(whole), " "); err != nil || next.Format("2006-01-02T15:04:05.000000000Z") != first {
		t.Errorf("the next line is at %v %v, want %s", next, err, first)
	}
	cancel()
	for err == nil {
		_, err = log.Next()
	}
	if errors.Is(err, io.EOF) {
		t.Error("once ctx has ended, the container seems to have stopped")
	}
}
