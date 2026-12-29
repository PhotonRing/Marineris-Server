package docker

import (
	"context"
	"errors"
	"fmt"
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
	c, err := New("tcp://"+srv.Listener.Addr().String(), "marineris-apps", []string{"marineris", "marineris-caddy"})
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

// What keeps the volumes of a stopped stack is no container of it.
func TestHoldersAreNotListed(t *testing.T) {
	of := func(name, state, hash string) string {
		return `{"Id": "` + name + `", "Names": ["/` + name + `"], "State": "` + state + `", "Labels": {"com.docker.compose.project": "media", "com.docker.compose.config-hash": "` + hash + `"}}`
	}
	c := daemon(t, map[string]string{"/containers/json": "[" + of("media-app-1-volumes", "created", HolderHash) + "," +
		of("created", "created", "5f3a") + "," + of("ran", "exited", HolderHash) + "," + of("runs", "running", HolderHash) + "]"})
	cs, err := c.List(context.Background())
	var names []string
	for _, c := range cs {
		names = append(names, c.Name)
	}
	if want := []string{"created", "ran", "runs"}; err != nil || !reflect.DeepEqual(names, want) {
		t.Errorf("listed %v %v, want %v", names, err, want)
	}
}

// An image can carry any label, and gives it to its containers. A container is
// Marineris's by its label together with a name no stack takes, or with the
// Compose project of such a container.
func TestALabelAloneDoesNotMakeAContainerMarineriss(t *testing.T) {
	const label = `"io.marineris.system": "true"`
	project := func(name string) string { return `, "com.docker.compose.project": "` + name + `"` }
	containers := map[string]struct {
		names, labels string
		system        bool
	}{
		"marineris":                    {`"/app/alias", "/marineris"`, label + project("homelab"), true},
		"0123456789ab_marineris-caddy": {`"/0123456789ab_marineris-caddy"`, label + project("homelab"), true}, // being replaced by Compose
		"demo-hello":                   {`"/demo-hello"`, `"a": "b"` + project("homelab"), false},
		"media-app-1":                  {`"/media-app-1"`, label + project("media"), false},
		"by-hand":                      {`"/by-hand"`, label, false},
		"marineris-caddy":              {`"/marineris-caddy"`, `"a": "b"` + project("other"), false},
	}
	bodies := map[string]string{}
	var list []string
	for name, c := range containers {
		list = append(list, `{"Id": "id-`+name+`", "Names": [`+c.names+`], "Labels": {`+c.labels+`}}`)
		bodies["/containers/"+name+"/json"] = `{"Id": "id-` + name + `", "Name": "/` + name + `", "Config": {"Labels": {` + c.labels + `}}}`
	}
	bodies["/v1.51/containers/json"] = "[" + strings.Join(list, ",") + "]"
	c := daemon(t, bodies)
	cs, err := c.List(t.Context())
	if err != nil || len(cs) != len(containers) {
		t.Fatalf("containers %+v %v", cs, err)
	}
	for _, got := range cs {
		if want, known := containers[got.Name]; !known || got.System != want.system {
			t.Errorf("list: %s is Marineris's: %v", got.Name, got.System)
		}
	}
	for name, want := range containers {
		d, err := c.Inspect(t.Context(), name)
		if err != nil || d.System != want.system {
			t.Errorf("inspect %s: %+v %v", name, d, err)
		}
		for action, err := range map[string]error{"stop": c.Action(t.Context(), name, "stop"), "remove": c.Remove(t.Context(), name)} {
			if errors.Is(err, ErrProtected) != want.system {
				t.Errorf("%s %s: %v", action, name, err)
			}
		}
	}
}

// What tells whether a container has a network of its own.
func TestTheNetworkModeIsRead(t *testing.T) {
	c := daemon(t, map[string]string{"/containers/json": `[{"Id": "f00d", "Names": ["/browser"], "HostConfig": {"NetworkMode": "container:beef"}}]`})
	cs, err := c.List(t.Context())
	if err != nil || len(cs) != 1 || cs[0].NetworkMode != "container:beef" {
		t.Errorf("containers %+v %v", cs, err)
	}
}

// The stack policy keeps stacks out of the folders these name.
func TestTheFilesOfAComposeProjectAreRead(t *testing.T) {
	c := daemon(t, map[string]string{"/containers/json": `[{"Id": "f00d", "Names": ["/marineris"], "Labels": {
		"com.docker.compose.project.working_dir": "/srv/src/deploy",
		"com.docker.compose.project.config_files": "/srv/src/deploy/compose.yml,/srv/extra/more.yml",
		"com.docker.compose.project.environment_file": "/srv/conf/it.env"}}]`})
	cs, err := c.List(t.Context())
	if err != nil || len(cs) != 1 || cs[0].ProjectDir != "/srv/src/deploy" ||
		!reflect.DeepEqual(cs[0].ProjectFiles, []string{"/srv/src/deploy/compose.yml", "/srv/extra/more.yml", "/srv/conf/it.env"}) {
		t.Errorf("containers %+v %v", cs, err)
	}
}

// As Docker 29.10 answers a client of its API 1.44, then one of its own.
func TestTheListTellsTheHealthOnEveryVersionOfDocker(t *testing.T) {
	c := daemon(t, map[string]string{"/containers/json": `[
		{"Id":"a","Names":["/a"],"State":"running","Status":"Up 4 seconds (unhealthy)"},
		{"Id":"b","Names":["/b"],"State":"running","Status":"Up 2 days (healthy)"},
		{"Id":"c","Names":["/c"],"State":"running","Status":"Up 1 second (health: starting)"},
		{"Id":"d","Names":["/d"],"State":"running","Status":"Up 2 days"},
		{"Id":"e","Names":["/e"],"State":"running","Status":"Up 4 seconds (unhealthy)","Health":{"Status":"unhealthy","FailingStreak":3}}]`})
	list, err := c.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, one := range list {
		got[one.Name] = one.Health
	}
	if want := map[string]string{"a": "unhealthy", "b": "healthy", "c": "starting", "d": "", "e": "unhealthy"}; !reflect.DeepEqual(got, want) {
		t.Errorf("health: %v, want %v", got, want)
	}
}

// What Docker 29.10 answers, with the fields that do not matter here left out.
func TestTheRangesOfTheNetworks(t *testing.T) {
	c := daemon(t, map[string]string{"/networks": `[
			{"Name":"none","Id":"4c","Scope":"local","Driver":"null","IPAM":{"Driver":"default","Options":null,"Config":null}},
			{"Name":"bridge","Id":"b0","Scope":"local","Driver":"bridge","IPAM":{"Driver":"default","Options":null,"Config":[{"Subnet":"172.17.0.0/16","Gateway":"172.17.0.1"}]}},
			{"Name":"app","Id":"98","Scope":"local","Driver":"bridge","IPAM":{"Driver":"default","Options":{},"Config":[{"Subnet":"172.18.0.0/16","Gateway":"172.18.0.1"},{"Subnet":"fd42:4110:6713::/64","Gateway":"fd42:4110:6713::1"}]}}]`})
	got, err := SubnetsOf(c.Networks)(t.Context())
	if want := "[172.18.0.0/16 fd42:4110:6713::/64 172.17.0.0/16]"; err != nil || fmt.Sprint(got) != want {
		t.Errorf("%v %v, want %s", got, err, want)
	}
}
