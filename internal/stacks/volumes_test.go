package stacks

import (
	"context"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
)

func TestStacksCannotUseMarinerisVolumes(t *testing.T) {
	for _, project := range []string{"marineris", "home"} {
		m := NewManager("/opt/marineris/data/stacks", "", nil, nil, installation(t, project, "marineris-apps"), "marineris-apps")
		for _, key := range ownKeys(t, "volumes") {
			name := project + "_" + key
			for form, y := range map[string]string{
				"external":       volume(name + ": {external: true}"),
				"external, name": volume("v: {external: true, name: " + name + "}"),
				"name":           volume("v: {name: " + name + "}"),
				"interpolated":   volume("v: {external: true, name: \"${P}_" + key + "\"}"),
				"pre_start hook": undeclared("'" + name + ":/v'"),
				"subpath":        undeclared("{type: volume, source: " + name + ", target: /v, volume: {subpath: a}}"),
			} {
				if got := refusals(t, m, "s", y, "P="+project); !strings.Contains(got, name) || !strings.Contains(got, "reserved for Marineris itself") {
					t.Errorf("%s, %s: refusals %q", name, form, got)
				}
			}
		}
	}
}

// Where the data folder and Docker's own are, whatever the allowed roots.
func TestStacksCannotMountTheDataOfMarineris(t *testing.T) {
	d := installation(t, "marineris", "marineris-apps")
	d.containers[0].Mounts = []docker.Mount{
		{Source: "/mnt/disk/data", Destination: "/srv/marineris/data"},
		{Source: "/mnt/films", Destination: "/films"},
	}
	d.volumes = append(d.volumes,
		docker.Volume{Name: "marineris_a", Driver: "local", Stack: "marineris", Mountpoint: "/srv/docker/volumes/marineris_a/_data"},
		docker.Volume{Name: "marineris_b", Driver: "local", Stack: "marineris", Options: map[string]string{"type": "none", "o": "bind", "device": "/mnt/caddy"}},
	)
	m := NewManager("/srv/marineris/data/stacks", "", []string{"/srv/marineris/data/stacks", "/srv", "/mnt"}, nil, d, "marineris-apps")
	for path, want := range map[string]Level{
		"/srv":                                    Refused,
		"/srv/marineris":                          Refused,
		"/srv/marineris/data":                     Refused,
		"/srv/marineris/data/":                    Refused,
		"/srv/films/../marineris/data/secrets":    Refused,
		"/srv/marineris/data/stacks":              Unsafe,
		"/srv/marineris/data/stacks/other":        Unsafe,
		"/srv/marineris/data/stacks/s2/.env":      Unsafe,
		"/srv/marineris/data/stacks/s":            "",
		"/srv/marineris/data/stacks/s/config":     "",
		"/srv/marineris/data2":                    "",
		"/srv/films":                              "",
		"/mnt":                                    Refused,
		"/mnt/disk":                               Refused,
		"/mnt/disk/data/secrets":                  Refused,
		"/mnt/films":                              "",
		"/mnt/caddy":                              Refused,
		"/srv/docker":                             Refused,
		"/srv/docker/volumes/marineris_a/_data/x": Refused,
	} {
		for form, y := range map[string]string{
			"service, short": "services: {a: {image: x, volumes: ['" + path + ":/d']}}",
			"service, long":  "services: {a: {image: x, volumes: [{type: bind, source: " + path + ", target: /d}]}}",
			"pre_start hook": undeclared("'" + path + ":/d'"),
			"volume":         volume("v: {driver_opts: {type: none, o: bind, device: " + path + "}}"),
		} {
			vs, err := m.Check(context.Background(), "s", []byte(y), nil)
			if err != nil {
				t.Fatal(err)
			}
			var got Level
			if len(vs) == 1 {
				got = vs[0].Level
			}
			if len(vs) > 1 || got != want {
				t.Errorf("%s, %s: findings %+v, want level %q", path, form, vs, want)
			}
		}
	}
}
