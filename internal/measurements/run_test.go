package measurements

import (
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/photonring/marineris-server/internal/sysinfo"
)

// slowHost takes a time to read, and counts its readings.
type slowHost struct {
	takes    func(reading int64) time.Duration
	readings atomic.Int64
	at       []time.Time
}

func (h *slowHost) Read(time.Time) sysinfo.Reading {
	n := h.readings.Add(1)
	h.at = append(h.at, time.Now())
	time.Sleep(h.takes(n))
	return sysinfo.Reading{}
}

func TestARoundEveryTenSecondsUntilItIsClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The third round takes 25 seconds.
		host := &slowHost{takes: func(reading int64) time.Duration {
			if reading == 3 {
				return 25 * time.Second
			}
			return 50 * time.Millisecond
		}}
		h, err := Open(t.Context(), filepath.Join(t.TempDir(), "m.db"), host, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Second) // Marineris starts between two rounds
		from := time.Now().Add(-3 * time.Second)
		h.Start()
		time.Sleep(65 * time.Second)
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
		// Those of 30 and 40 seconds are skipped.
		want := []time.Duration{3, 10, 20, 50, 60}
		if len(host.at) != len(want) {
			t.Fatalf("rounds at %v", host.at)
		}
		for i, at := range host.at {
			if at.Sub(from) != want[i]*time.Second {
				t.Errorf("round %d after %s, want %ds", i, at.Sub(from), want[i])
			}
		}
		time.Sleep(time.Minute)
		if n := host.readings.Load(); n != int64(len(want)) {
			t.Errorf("%d rounds once closed, %d before", n, len(want))
		}
	})
}

func TestTheNextRound(t *testing.T) {
	at := func(seconds float64) time.Time {
		return time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC).Add(time.Duration(seconds * float64(time.Second)))
	}
	for _, c := range []struct {
		what            string
		slot, now, want float64
	}{
		{"on time", 10, 10.1, 20},
		{"woken a little early", 10, 9.99, 20},
		{"a long round, still in time", 10, 19, 20},
		{"a round that overran", 10, 21, 30},
		{"the clock went forward", 10, 3605, 3610},
		{"the clock went back", 3600, 12, 20},
	} {
		if got := nextRound(at(c.slot), at(c.now)); !got.Equal(at(c.want)) {
			t.Errorf("%s: %s, want %s", c.what, got, at(c.want))
		}
	}
}
