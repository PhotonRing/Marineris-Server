package docker

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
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

func TestTheDigestsOfAnImageAreRead(t *testing.T) {
	c := daemon(t, map[string]string{"/images/app:1/json": `{"Id": "sha256:one", "RepoDigests": ["app@sha256:two"]}`})
	if d, err := c.ImageDigests(t.Context(), "app:1"); err != nil || d.ID != "sha256:one" || !slices.Equal(d.Registry, []string{"app@sha256:two"}) {
		t.Errorf("%+v %v", d, err)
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

// The answers of the socket proxy (403, before Docker) and of Docker (404) to a
// request about an image that cannot exist.
func TestWhetherImagesMayBeChangedIsAsked(t *testing.T) {
	const tag, remove = "POST /images/{none}/tag", "DELETE /images/{none}"
	for name, tc := range map[string]struct {
		tag, remove int
		want        string
		asked       []string
	}{
		"both allowed":              {404, 404, "true", []string{tag, remove}},
		"both refused":              {403, 403, "false", []string{tag}},
		"only tagging":              {404, 403, "false", []string{tag, remove}},
		"only deleting":             {403, 404, "false", []string{tag}},
		"Docker fails":              {500, 404, "error", []string{tag}},
		"Docker fails at the end":   {404, 503, "error", []string{tag, remove}},
		"found, which cannot be so": {201, 404, "error", []string{tag}},
	} {
		t.Run(name, func(t *testing.T) {
			var asked []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Api-Version", "1.51")
				_, path, found := strings.Cut(r.URL.Path, "/images/")
				if !found {
					return
				}
				asked = append(asked, r.Method+" /images/"+strings.Replace(path, "sha256:"+strings.Repeat("0", 64), "{none}", 1))
				status := tc.tag
				if r.Method == http.MethodDelete {
					status = tc.remove
				}
				http.Error(w, http.StatusText(status), status) // the proxy's are plain text
			}))
			t.Cleanup(srv.Close)
			c, err := New("tcp://"+srv.Listener.Addr().String(), "marineris-apps", nil)
			if err != nil {
				t.Fatal(err)
			}
			may, err := c.MayChangeImages(t.Context())
			got := fmt.Sprint(may)
			if err != nil {
				got = "error"
			}
			if got != tc.want || may && err != nil {
				t.Errorf("%v %v, want %s", may, err, tc.want)
			}
			if !slices.Equal(asked, tc.asked) {
				t.Errorf("asked %q, want %q", asked, tc.asked)
			}
			srv.Close()
			if may, err := c.MayChangeImages(t.Context()); may || err == nil {
				t.Errorf("without an answer: %v %v", may, err)
			}
		})
	}
}

// An image is deleted by its full ID only, and never forced.
func TestAnImageIsDeletedByItsFullID(t *testing.T) {
	id, gone, used := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64), "sha256:"+strings.Repeat("c", 64)
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.51")
		w.Header().Set("Content-Type", "application/json")
		_, ref, found := strings.Cut(r.URL.Path, "/images/")
		if !found {
			return
		}
		asked = append(asked, r.Method+" "+ref+"?"+r.URL.RawQuery)
		switch ref {
		case id:
			_, _ = io.WriteString(w, `[{"Deleted": "`+id+`"}]`)
		case used:
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"message": "conflict: a container is using it"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message": "No such image"}`)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := New("tcp://"+srv.Listener.Addr().String(), "marineris-apps", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteImage(t.Context(), id); err != nil {
		t.Error(err)
	}
	if err := c.DeleteImage(t.Context(), gone); !errors.Is(err, ErrNoImage) {
		t.Errorf("an image that is gone: %v", err)
	}
	if err := c.DeleteImage(t.Context(), used); err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Errorf("an image in use: %v", err)
	}
	for _, ref := range []string{"", "app:1", id[:19], id[7:], "app@" + id, id + "/../x"} {
		if err := c.DeleteImage(t.Context(), ref); err == nil {
			t.Errorf("deleted by %q", ref)
		}
	}
	want := "DELETE " + id + "?noprune=1, DELETE " + gone + "?noprune=1, DELETE " + used + "?noprune=1"
	if got := strings.Join(asked, ", "); got != want {
		t.Errorf("asked %s\nwant  %s", got, want)
	}
}

func TestTheNamesOfAnImageAreRead(t *testing.T) {
	id, digest := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("d", 64)
	for name, tc := range map[string]struct {
		answer string
		want   []string
	}{
		"none":                           {`"RepoTags": [], "RepoDigests": []`, nil},
		"none, with the older store":     {`"RepoTags": null, "RepoDigests": ["app@` + digest + `"]`, nil},
		"tags":                           {`"RepoTags": ["app:1", "b:2"], "RepoDigests": ["app@` + digest + `"]`, []string{"app:1", "b:2"}},
		"its digest, containerd's store": {`"RepoTags": [], "RepoDigests": ["app@` + id + `"]`, []string{"app@" + id}},
	} {
		c := daemon(t, map[string]string{"/images/" + id + "/json": `{"Id": "` + id + `", ` + tc.answer + `}`})
		if got, err := c.ImageNames(t.Context(), id); err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}

// A container that only keeps volumes has its image too.
func TestTheImagesOfEveryContainerAreInUse(t *testing.T) {
	c := daemon(t, map[string]string{"/containers/json": `[{"Id": "a", "ImageID": "sha256:runs", "State": "running"}, {"Id": "b", "ImageID": "sha256:stopped", "State": "exited"},
		{"Id": "c", "ImageID": "sha256:held", "State": "created", "Labels": {"` + configHashLabel + `": "` + HolderHash + `"}}]`})
	if got, err := c.ImagesInUse(t.Context()); err != nil || len(got) != 3 || !got["sha256:runs"] || !got["sha256:stopped"] || !got["sha256:held"] {
		t.Errorf("%v %v", got, err)
	}
}
