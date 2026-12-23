package docker

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTheImageAContainerRunsIsRead(t *testing.T) {
	c := daemon(t, map[string]string{
		"/containers/json":   `[{"Id": "f00d", "Names": ["/web"], "Image": "app:1", "ImageID": "sha256:ran"}]`,
		"/containers/a/json": `{"Id": "a", "Name": "/web", "Image": "sha256:ran", "RestartCount": 2, "State": {"Status": "running"}}`,
	})
	if cs, err := c.List(t.Context()); err != nil || len(cs) != 1 || cs[0].ImageID != "sha256:ran" {
		t.Errorf("listed: %+v %v", cs, err)
	}
	if d, err := c.Inspect(t.Context(), "a"); err != nil || d.ImageID != "sha256:ran" || d.RestartCount != 2 {
		t.Errorf("inspected: %+v %v", d, err)
	}
}

func TestTheHealthcheckOfAContainerIsRead(t *testing.T) {
	c := daemon(t, map[string]string{
		"/containers/checked/json": `{"Id": "a", "Config": {"Healthcheck": {"Test": ["CMD", "true"], "StartPeriod": 4000000000, "Interval": 3000000000, "Timeout": 2000000000, "Retries": 5}}}`,
		"/containers/off/json":     `{"Id": "b", "Config": {"Healthcheck": {"Test": ["NONE"]}}}`,
		"/containers/none/json":    `{"Id": "c", "Config": {}}`,
	})
	d, err := c.Inspect(t.Context(), "checked")
	if want := (Healthcheck{StartPeriod: 4 * time.Second, Interval: 3 * time.Second, Timeout: 2 * time.Second, Retries: 5}); err != nil || d.Healthcheck == nil || *d.Healthcheck != want {
		t.Errorf("%+v %v", d, err)
	}
	for _, ref := range []string{"off", "none"} {
		if d, err := c.Inspect(t.Context(), ref); err != nil || d.Healthcheck != nil {
			t.Errorf("%s: %+v %v", ref, d, err)
		}
	}
}

// An image is tagged by its full ID only: the socket proxy refuses the rest.
func TestAnImageIsTaggedByItsFullID(t *testing.T) {
	id, gone := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.51")
		w.Header().Set("Content-Type", "application/json")
		if !strings.Contains(r.URL.Path, "/images/") {
			return
		}
		asked = append(asked, r.Method+" "+r.URL.Path[strings.Index(r.URL.Path, "/images/"):]+" "+r.URL.Query().Get("repo")+":"+r.URL.Query().Get("tag"))
		if strings.Contains(r.URL.Path, gone) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message": "No such image"}`)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(srv.Close)
	c, err := New("tcp://"+srv.Listener.Addr().String(), "marineris-apps", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.TagImage(t.Context(), id, "ghcr.io/a/app"); err != nil {
		t.Error(err)
	}
	if err := c.TagImage(t.Context(), gone, "app:1"); !errors.Is(err, ErrNoImage) {
		t.Errorf("an image that is gone: %v", err)
	}
	if _, err := c.ImageID(t.Context(), gone); !errors.Is(err, ErrNoImage) {
		t.Errorf("a name without an image: %v", err)
	}
	for _, ref := range []string{"app:1", id[:19], id[7:], "app@" + id, id + "/../x"} {
		if err := c.TagImage(t.Context(), ref, "app:2"); err == nil {
			t.Errorf("tagged by %q", ref)
		}
	}
	want := "POST /images/" + id + "/tag ghcr.io/a/app:latest, POST /images/" + gone + "/tag docker.io/library/app:1, GET /images/" + gone + "/json :"
	if got := strings.Join(asked, ", "); got != want {
		t.Errorf("asked %s\nwant  %s", got, want)
	}
}
