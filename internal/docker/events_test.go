package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/events"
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
		{ID: refuses, Name: "ev-stop-refuses", Action: EventStart, At: time.Unix(0, 1798567455563758300).UTC()},
		{ID: refuses, Name: "ev-stop-refuses", Action: EventKill, At: time.Unix(0, 1798567457227316000).UTC(), Signal: 15},
		{ID: refuses, Name: "ev-stop-refuses", Action: EventKill, At: time.Unix(0, 1798567458248653300).UTC(), Signal: 9},
		{ID: refuses, Name: "ev-stop-refuses", Action: EventStop, At: time.Unix(0, 1798567458381758200).UTC()},
		{ID: refuses, Name: "ev-stop-refuses", Action: EventDie, At: time.Unix(0, 1798567458390122200).UTC(), ExitCode: 137},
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

// Before 29.10, Docker does not say in the event that it starts the container
// again: its policy and its state do.
func TestAnOlderDockerIsAskedWhetherItStartsAContainerAgain(t *testing.T) {
	inspected := map[string]string{
		"loops":   `{"HostConfig": {"RestartPolicy": {"Name": "always"}}, "State": {"Status": "restarting", "Running": true, "Restarting": true}}`,
		"back":    `{"HostConfig": {"RestartPolicy": {"Name": "unless-stopped"}}, "State": {"Status": "running", "Running": true}}`,
		"stopped": `{"HostConfig": {"RestartPolicy": {"Name": "always"}}, "State": {"Status": "exited"}}`,
		"task":    `{"HostConfig": {"RestartPolicy": {"Name": "no"}}, "State": {"Status": "exited"}}`,
		"run":     `{"HostConfig": {"RestartPolicy": {"Name": "on-failure"}}, "State": {"Status": "running", "Running": true}}`,
	}
	ids := []string{"loops", "back", "stopped", "task", "run", "removed"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.44")
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/events") {
			for _, id := range ids {
				_, _ = io.WriteString(w, `{"Type": "container", "Action": "die", "Actor": {"ID": "`+id+`", "Attributes": {"exitCode": "0"}}, "timeNano": 1}`+"\n")
			}
			return
		}
		for id, answer := range inspected {
			if strings.HasSuffix(r.URL.Path, "/containers/"+id+"/json") {
				_, _ = io.WriteString(w, answer)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"message": "No such container"}`)
	}))
	defer srv.Close()
	c, err := New("tcp://"+srv.Listener.Addr().String(), "marineris-apps", nil)
	if err != nil {
		t.Fatal(err)
	}
	var again []string
	_ = c.Events(t.Context(), time.Time{}, func(e Event) {
		if e.Restarting {
			again = append(again, e.ID)
		}
	})
	if !slices.Equal(again, []string{"loops", "back"}) {
		t.Errorf("started again: %v", again)
	}
}

// testdata/events-compose.jsonl is what Docker 29.10 said of a service that was
// restarted, then replaced by "docker compose up".
func TestAnEventNamesTheServiceOfItsContainer(t *testing.T) {
	f, err := os.Open("testdata/events-compose.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var got []string
	for lines := bufio.NewScanner(f); lines.Scan(); {
		var m events.Message
		if err := json.Unmarshal(lines.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		e := EventOf(m)
		if e.Name != "rec05-app-1" || e.Stack != "rec05" || e.Service != "app" {
			t.Errorf("%+v", e)
		}
		got = append(got, e.ID[:4]+" "+e.Action)
	}
	want := []string{"efff start", "efff kill", "efff kill", "efff stop", "efff die", "efff start",
		"efff kill", "efff kill", "efff stop", "efff die", "3bc2 start"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
