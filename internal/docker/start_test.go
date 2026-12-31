package docker

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"
)

// Docker answers a start once it has mounted the volumes, or given up: with a share
// whose machine does not answer, that takes longer than any other request may.
func TestAStartWaitsForTheMounts(t *testing.T) {
	const why = "error while mounting volume '/var/lib/docker/volumes/blog_films/_data': failed to mount local volume: connection timed out"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/start"), strings.HasSuffix(r.URL.Path, "/restart"):
			time.Sleep(600 * time.Millisecond)
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message": "` + why + `"}`))
		default:
			_, _ = w.Write([]byte(`{"Id": "abc", "Name": "/web", "Config": {"Labels": {}}, "State": {}, "ApiVersion": "1.51"}`))
		}
	}))
	t.Cleanup(srv.Close)
	host := "tcp://" + strings.TrimPrefix(srv.URL, "http://")
	c, err := New(host, "apps", nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.api, err = client.New(client.WithHost(host), client.WithTimeout(300*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"start", "restart"} {
		if err := c.Action(t.Context(), "web", action); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", action, err)
		}
	}
}
