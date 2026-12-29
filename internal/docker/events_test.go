package docker

import (
	"bytes"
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
)

// testdata/events.jsonl is what Docker 29.10 answered through the socket proxy,
// with the filters of Events, while a container ended in each way.
func TestTheEventsOfDockerAreFollowed(t *testing.T) {
	recorded, err := os.ReadFile("testdata/events.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	asked := make(chan http.Request, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.51")
		if !strings.HasSuffix(r.URL.Path, "/events") {
			return
		}
		asked <- *r
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(recorded)
	}))
	defer srv.Close()
	c, err := New("tcp://"+srv.Listener.Addr().String(), "marineris-apps", nil)
	if err != nil {
		t.Fatal(err)
	}

	var got []Event
	if err := c.Events(t.Context(), time.Time{}, func(e Event) { got = append(got, e) }); !errors.Is(err, io.EOF) {
		t.Errorf("the stream broke with %v", err)
	}
	q := (<-asked).URL.Query()
	if q.Has("since") {
		t.Errorf("asked since %s", q.Get("since"))
	}
	for _, want := range []string{`"container"`, `"start"`, `"kill"`, `"stop"`, `"oom"`, `"die"`} {
		if !strings.Contains(q.Get("filters"), want) {
			t.Errorf("filters %s: no %s", q.Get("filters"), want)
		}
	}
	if n := bytes.Count(recorded, []byte("\n")); len(got) != n {
		t.Fatalf("%d events, want %d", len(got), n)
	}
	const refuses = "c61ee84d83cebf1f94b3cac52bc93ebf08d4cedae6144cd9e48c5a6eb5d4793e"
	stop := []Event{
		{ID: refuses, Action: EventStart, At: time.Unix(0, 1798567455563758300).UTC()},
		{ID: refuses, Action: EventKill, At: time.Unix(0, 1798567457227316000).UTC(), Signal: 15},
		{ID: refuses, Action: EventKill, At: time.Unix(0, 1798567458248653300).UTC(), Signal: 9},
		{ID: refuses, Action: EventStop, At: time.Unix(0, 1798567458381758200).UTC()},
		{ID: refuses, Action: EventDie, At: time.Unix(0, 1798567458390122200).UTC(), ExitCode: 137},
	}
	for i, want := range stop {
		if got[4+i] != want {
			t.Errorf("event %d: %+v, want %+v", i, got[4+i], want)
		}
	}

	// Docker says which ends it follows with a start: the last of a restart policy
	// that gives up is not one.
	var again []bool
	for _, e := range got {
		if strings.HasPrefix(e.ID, "201d6bf2e771") && e.Action == EventDie {
			again = append(again, e.Restarting)
		}
	}
	if !slices.Equal(again, []bool{true, true, false}) {
		t.Errorf("restarting: %v", again)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.Events(ctx, time.Time{}, func(Event) {}); err == nil {
		t.Error("no error once the context has ended")
	}
	_ = c.Events(t.Context(), time.Unix(1798567455, 63758300), func(Event) {})
	for len(asked) > 1 {
		<-asked
	}
	if since := (<-asked).URL.Query().Get("since"); since != "1798567455.063758301" {
		t.Errorf("taken up since %s", since)
	}
}
