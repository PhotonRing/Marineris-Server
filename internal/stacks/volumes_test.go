package stacks

import (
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
				"pre_start hook": hooked("v:/v") + "\nvolumes: {v: {external: true, name: " + name + "}}",
				"subpath":        hooked("{type: volume, source: v, target: /v, volume: {subpath: a}}") + "\nvolumes: {v: {external: true, name: " + name + "}}",
			} {
				if got := refusals(t, m, "s", y, "P="+project); !strings.Contains(got, name) || !strings.Contains(got, "reserved for Marineris itself") {
					t.Errorf("%s, %s: refusals %q", name, form, got)
				}
			}
		}
	}
}

// A later version may add a volume: no stack prepares one under its name.
func TestStacksCannotCreateVolumesUnderMarinerisNames(t *testing.T) {
	for _, key := range ownKeys(t, "volumes") {
		if strings.Contains(key, "_") {
			t.Errorf("volume %s of deploy/compose.yml: use '-', names with '_' are not reserved (ownVolumeName)", key)
		}
	}
	d := installation(t, "home", "marineris-apps")
	d.volumes = append(d.volumes, docker.Volume{Name: "marineris_old", Driver: "local", Stack: "s"})
	m := NewManager("/opt/marineris/data/stacks", "", nil, nil, d, "marineris-apps")
	for name, reserved := range map[string]bool{
		"home_later": true, "marineris_later": true, "marineris_later-one": true,
		"marineris_old":   false, // the data a stack already has
		"home_media_data": false, // of the stack home_media
		"s_later":         false, "homes_later": false, "marineris": false, "marineris-later": false,
	} {
		for form, y := range map[string]string{
			"name":           volume("v: {name: " + name + "}"),
			"external":       volume("v: {external: true, name: " + name + "}"),
			"pre_start hook": hooked("v:/v") + "\nvolumes: {v: {external: true, name: " + name + "}}",
		} {
			if got := refusals(t, m, "s", y, ""); strings.Contains(got, "reserved for Marineris itself") != reserved {
				t.Errorf("%s, %s: refusals %q, want reserved %v", name, form, got, reserved)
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
		"/mnt/films":                              Refused, // given to Marineris too
		"/mnt/caddy":                              Refused,
		"/srv/docker":                             Refused,
		"/srv/docker/volumes/marineris_a/_data/x": Refused,
	} {
		for form, y := range map[string]string{
			"service, short": "services: {a: {image: x, volumes: ['" + path + ":/d']}}",
			"service, long":  "services: {a: {image: x, volumes: [{type: bind, source: " + path + ", target: /d}]}}",
			"pre_start hook": hooked("'" + path + ":/d'"),
			"volume":         volume("v: {driver_opts: {type: none, o: bind, device: " + path + "}}"),
		} {
			vs := withoutHook(t, y, mustCheck(t, m, y))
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

// Where the installation was started from: compose.yml and .env decide what the
// server allows.
func TestStacksCannotMountTheFilesMarinerisStartsFrom(t *testing.T) {
	type start struct {
		dir   string
		files []string
	}
	for name, tc := range map[string]struct {
		from start
		want map[string]Level
	}{
		"a folder of its own": {start{"/srv/marineris/src/deploy", []string{"/srv/marineris/src/deploy/compose.yml", "/mnt/conf/it.env"}}, map[string]Level{
			"/srv/marineris/src/deploy":               Refused,
			"/srv/marineris/src/deploy/.env":          Refused,
			"/srv/marineris/src/deploy/crowdsec":      Refused,
			"/srv/marineris/src":                      Refused,
			"/srv/marineris":                          Refused,
			"/srv":                                    Refused,
			"/srv/marineris/src/docs":                 "",
			"/srv/marineris/src/deploy2":              "",
			"/srv/films":                              "",
			"/mnt/conf":                               Refused,
			"/mnt/conf/it.env":                        Refused,
			"/mnt/conf/other.env":                     "",
			"/opt/marineris/data/stacks/s/deploy":     "",
			"/opt/marineris/data/stacks/other/deploy": Unsafe,
		}},
		// An allowed folder stays usable: only the files are out of reach.
		"an allowed folder": {start{"/srv", []string{"/srv/compose.yml"}}, map[string]Level{
			"/srv":             Refused,
			"/srv/compose.yml": Refused,
			"/srv/.env":        Refused,
			"/srv/films":       "",
		}},
		"the whole disk": {start{"/", []string{"/compose.yml"}}, map[string]Level{"/srv": "", "/srv/films": "", "/mnt": ""}},
	} {
		d := installation(t, "marineris", "marineris-apps")
		d.containers[0].ProjectDir, d.containers[0].ProjectFiles = tc.from.dir, tc.from.files
		// Another stack's say nothing of Marineris.
		d.containers[1].ProjectDir = "/srv/films"
		m := NewManager("/opt/marineris/data/stacks", "", []string{"/opt/marineris/data/stacks", "/srv", "/mnt"}, nil, d, "marineris-apps")
		for path, want := range tc.want {
			for form, y := range map[string]string{
				"bind mount": "services: {a: {image: x, volumes: ['" + path + ":/d']}}",
				"volume":     volume("v: {driver_opts: {type: none, o: bind, device: " + path + "}}"),
				"overlay":    volume("v: {driver_opts: {type: overlay, o: 'lowerdir=" + path + "', device: overlay}}"),
			} {
				want := want
				if form == "overlay" && want != Refused {
					want = Unsafe // whatever it is made of
				}
				var got Level
				vs := mustCheck(t, m, y)
				if len(vs) == 1 {
					got = vs[0].Level
				}
				if len(vs) > 1 || got != want {
					t.Errorf("%s: %s, %s: findings %+v, want level %q", name, path, form, vs, want)
				}
			}
		}
	}
}

func TestStacksCannotMountWhatMarinerisMounts(t *testing.T) {
	d := installation(t, "marineris", "marineris-apps")
	d.containers[0].Mounts = []docker.Mount{{Source: "/srv/crowdsec/acquis.yaml", Destination: "/etc/crowdsec/acquis.d/caddy.yaml"}, {Source: "/mnt", Destination: "/mnt"}}
	m := NewManager("/opt/marineris/data/stacks", "", []string{"/srv", "/mnt"}, nil, d, "marineris-apps")
	for path, want := range map[string]Level{
		"/srv/crowdsec/acquis.yaml": Refused, "/srv/crowdsec": Refused, "/srv": Refused, "/srv/crowdsec2": "",
		"/mnt/films": "", // Marineris was given an allowed folder: it stays one
	} {
		vs := mustCheck(t, m, "services: {a: {image: x, volumes: ['"+path+":/d']}}")
		if want == "" && len(vs) != 0 || want != "" && (len(vs) != 1 || vs[0].Level != want) {
			t.Errorf("%s: findings %+v, want level %q", path, vs, want)
		}
	}
}
