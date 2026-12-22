package docker

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// daemon answers like the Docker API, with a body for the end of each path.
func daemon(t *testing.T, bodies map[string]string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.51")
		w.Header().Set("Content-Type", "application/json")
		for end, body := range bodies {
			if strings.HasSuffix(r.URL.Path, end) {
				_, _ = io.WriteString(w, body)
			}
		}
	}))
	t.Cleanup(srv.Close)
	c, err := New("tcp://"+srv.Listener.Addr().String(), "marineris-apps")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// What the stack policy compares the mounts of a stack with.
func TestVolumesAndBindMountsAreRead(t *testing.T) {
	c := daemon(t, map[string]string{
		"/volumes": `{"Volumes": [{"Name": "disk", "Driver": "local", "Mountpoint": "/d/disk/_data", "Labels": {"com.docker.compose.project": "media"}, "Options": {"type": "ext4", "device": "/dev/sdb1"}}]}`,
		"/containers/json": `[{"Id": "f00d", "Names": ["/marineris"], "Mounts": [
			{"Type": "bind", "Source": "/srv/data", "Destination": "/data"},
			{"Type": "volume", "Name": "disk", "Source": "/d/disk/_data", "Destination": "/disk"}]}]`,
	})
	vols, err := c.Volumes(context.Background())
	want := []Volume{{Name: "disk", Driver: "local", Mountpoint: "/d/disk/_data", Stack: "media", Options: map[string]string{"type": "ext4", "device": "/dev/sdb1"}}}
	if err != nil || !reflect.DeepEqual(vols, want) {
		t.Errorf("volumes %+v %v, want %+v", vols, err, want)
	}
	cs, err := c.List(context.Background())
	if err != nil || len(cs) != 1 || !reflect.DeepEqual(cs[0].Mounts, []Mount{{Source: "/srv/data", Destination: "/data"}}) {
		t.Errorf("containers %+v %v", cs, err)
	}
}
