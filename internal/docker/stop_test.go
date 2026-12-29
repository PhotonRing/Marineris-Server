package docker

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Docker answers a stop, then writes the state of the container, then shows it
// in its list; an inspection waits for all of it. Once a stop is over, the list
// says so.
func TestAfterAStopTheListShowsIt(t *testing.T) {
	state, stopped := "running", false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.51")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/web/stop"):
			stopped = true
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/containers/web/json"):
			if stopped {
				state = "exited"
			}
			_, _ = io.WriteString(w, `{"Id": "f00d", "Name": "/web", "Config": {"Labels": {}}, "State": {}}`)
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			_, _ = io.WriteString(w, `[{"Id": "f00d", "Names": ["/web"], "State": "`+state+`"}]`)
		}
	}))
	defer srv.Close()
	c, err := New("tcp://"+srv.Listener.Addr().String(), "marineris-apps", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Action(t.Context(), "web", "stop"); err != nil {
		t.Fatal(err)
	}
	if cs, err := c.List(t.Context()); err != nil || len(cs) != 1 || cs[0].State != "exited" {
		t.Errorf("after the stop: %+v %v", cs, err)
	}
}
