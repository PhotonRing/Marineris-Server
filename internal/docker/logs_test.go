package docker

import (
	"context"
	"errors"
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
		log := NewLog(f, c.tty)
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

func TestALogThatIsCutIsNotOneThatEnded(t *testing.T) {
	whole, err := os.ReadFile("testdata/log-two-outputs.bin")
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{4, 20} {
		if _, err := NewLog(io.NopCloser(strings.NewReader(string(whole[:size]))), false).Next(); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("after %d bytes: %v", size, err)
		}
	}
	if _, err := NewLog(io.NopCloser(strings.NewReader("\x01\x00\x00\x00\xff\xff\xff\xff")), false).Next(); err == nil {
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
	cancel()
	for err == nil {
		_, err = log.Next()
	}
	if errors.Is(err, io.EOF) {
		t.Error("once ctx has ended, the container seems to have stopped")
	}
}
