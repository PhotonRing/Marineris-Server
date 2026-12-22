package stacks

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"

	"github.com/photonring/marineris-server/internal/docker"
)

func manager(t *testing.T) *Manager {
	t.Helper()
	return NewManager("/opt/marineris/data/stacks", "tcp://socket-proxy:2375", []string{"/srv", "/mnt"}, []string{"marineris", "marineris-caddy"}, installation(t, "marineris", "marineris-apps"), "marineris-apps")
}

const uiNetworkID = "beefc0ffee00112233445566778899aabbccddeeff00112233445566778899aa"

type fakeDocker struct {
	containers []docker.Container
	networks   []docker.Network
	volumes    []docker.Volume
	err        error
	volumesErr error
}

func (f fakeDocker) List(context.Context) ([]docker.Container, error)   { return f.containers, f.err }
func (f fakeDocker) Networks(context.Context) ([]docker.Network, error) { return f.networks, f.err }
func (f fakeDocker) Volumes(context.Context) ([]docker.Volume, error) {
	return f.volumes, cmp.Or(f.err, f.volumesErr)
}

// installation is a server running deploy/compose.yml under a compose project,
// next to another stack.
func installation(t *testing.T, project, apps string) fakeDocker {
	t.Helper()
	f := fakeDocker{
		containers: []docker.Container{
			{ID: "abad1dea0000", Name: "marineris", Stack: project, System: true, ProjectDir: "/srv/marineris/deploy"},
			{ID: "0123456789ab", Name: "vpn", Stack: "vpn"},
			{ID: "5555", Name: "by-hand"},
		},
		networks: []docker.Network{
			{ID: "1111", Name: "bridge"},
			{ID: "2222", Name: "shared"},
			{ID: "3333", Name: "vpn_default", Stack: "vpn"},
			{ID: "4444", Name: "beef"},
		},
		volumes: []docker.Volume{
			{Name: "vpn_data", Driver: "local", Stack: "vpn"},
			{Name: "by-label", Driver: "local", System: true},
			{Name: "cloud", Driver: "rclone"},
			{Name: "s_disk", Driver: "local", Stack: "s", Options: map[string]string{"type": "ext4", "device": "/dev/sdb1"}},
			{Name: "s_docker", Driver: "local", Stack: "s", Options: map[string]string{"type": "none", "o": "bind", "device": "/var/run/docker.sock"}},
			{Name: "s_etc", Driver: "local", Stack: "s", Options: map[string]string{"type": "none", "o": "bind", "device": "/etc"}},
			{Name: "s_media", Driver: "local", Stack: "s", Options: map[string]string{"type": "none", "o": "bind", "device": "/srv/media"}},
			{Name: "s_nas", Driver: "local", Stack: "s", Options: map[string]string{"type": "nfs", "o": "addr=192.168.1.2,rw", "device": ":/media"}},
		},
	}
	for _, key := range ownKeys(t, "volumes", "caddy-admin", "crowdsec-db") {
		f.volumes = append(f.volumes, docker.Volume{Name: project + "_" + key, Driver: "local", Stack: project, Mountpoint: "/var/lib/docker/volumes/" + project + "_" + key + "/_data"})
	}
	for _, key := range ownNetworkKeys(t) {
		n := docker.Network{ID: "id-of-" + key, Name: project + "_" + key, Stack: project}
		switch key {
		case "ui":
			n.ID = uiNetworkID
		case "apps":
			n.Name = apps
		}
		f.networks = append(f.networks, n)
	}
	return f
}

// ownNetworkKeys reads the networks of deploy/compose.yml.
func ownNetworkKeys(t *testing.T) []string {
	t.Helper()
	return ownKeys(t, "networks", "ui", "apps")
}

// ownKeys reads what a section of deploy/compose.yml declares.
func ownKeys(t *testing.T, section string, expected ...string) []string {
	t.Helper()
	raw, err := os.ReadFile("../../deploy/compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	declared, _ := doc[section].(map[string]any)
	keys := slices.Sorted(maps.Keys(declared))
	for _, key := range expected {
		if !slices.Contains(keys, key) {
			t.Fatalf("unexpected %s in deploy/compose.yml: %v", section, keys)
		}
	}
	return keys
}

func mustCheck(t *testing.T, m *Manager, compose string) []Violation {
	t.Helper()
	vs, err := m.Check(t.Context(), "s", []byte(compose), nil)
	if err != nil {
		t.Fatalf("%s\n%v", compose, err)
	}
	return vs
}

// withoutHook returns the findings of a file besides the refusal of its hook,
// which has to be there if it has one: what is in a hook is judged all the same.
func withoutHook(t *testing.T, compose string, vs []Violation) []Violation {
	t.Helper()
	isHook := func(v Violation) bool { return v.Setting == "pre_start" && v.Level == Refused }
	partial := slices.ContainsFunc(vs, func(v Violation) bool { return v.Partial })
	if !partial && strings.Contains(compose, "pre_start") != slices.ContainsFunc(vs, isHook) {
		t.Errorf("%s\nfindings %+v: the refusal of the hook", compose, vs)
	}
	return slices.DeleteFunc(slices.Clone(vs), isHook)
}

// refusals returns the messages of the findings that cannot be accepted.
func refusals(t *testing.T, m *Manager, stack, compose, env string) string {
	t.Helper()
	vs, err := m.Check(context.Background(), stack, []byte(compose), []byte(env))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, v := range vs {
		if v.Level != Unsafe {
			out = append(out, v.Message)
		}
	}
	return strings.Join(out, "\n")
}

func TestStacksCannotJoinMarinerisNetworks(t *testing.T) {
	for _, project := range []string{"marineris", "home"} {
		m := NewManager("/stacks", "", nil, nil, installation(t, project, "marineris-apps"), "marineris-apps")
		for _, key := range ownNetworkKeys(t) {
			if key == "apps" {
				continue
			}
			name := project + "_" + key
			for form, y := range map[string]string{
				"external":        "services: {a: {image: x, networks: [" + name + "]}}\nnetworks: {" + name + ": {external: true}}",
				"external, name":  "services: {a: {image: x, networks: [n]}}\nnetworks: {n: {external: true, name: " + name + "}}",
				"name":            "services: {a: {image: x, networks: [n]}}\nnetworks: {n: {name: " + name + "}}",
				"default network": "services: {a: {image: x}}\nnetworks: {default: {name: " + name + "}}",
				"interpolated":    "services: {a: {image: x, networks: [n]}}\nnetworks: {n: {external: true, name: \"${P}_" + key + "\"}}",
				"network_mode":    "services: {a: {image: x, network_mode: " + name + "}}",
				"pre_start hook":  "services: {a: {image: x, pre_start: [{command: [x], networks: [n]}]}}\nnetworks: {n: {external: true, name: " + name + "}}",
				"second document": "services: {a: {image: x}}\n---\nnetworks: {default: {external: true, name: " + name + "}}",
				"one of several":  "services: {a: {image: x, networks: [default, n]}}\nnetworks: {n: {external: true, name: " + name + "}}",
			} {
				got := refusals(t, m, "s", y, "P="+project)
				if !strings.Contains(got, name) || !strings.Contains(got, "marineris-apps") {
					t.Errorf("%s, %s: refusals %q", name, form, got)
				}
			}
			// A stack named like Marineris's project gets the same network names.
			if got := refusals(t, m, project, "services: {a: {image: x, networks: ["+key+"]}}\nnetworks: {"+key+": {}}", ""); !strings.Contains(got, name) {
				t.Errorf("stack %s, network %s: refusals %q", project, key, got)
			}
		}
	}
}

func TestStacksCannotJoinMarinerisNetworksByID(t *testing.T) {
	m := manager(t)
	for form, y := range map[string]string{
		"network":              "services: {a: {image: x, networks: [n]}}\nnetworks: {n: {external: true, name: " + uiNetworkID + "}}",
		"network_mode":         "services: {a: {image: x, network_mode: " + uiNetworkID + "}}",
		"network_mode, prefix": "services: {a: {image: x, network_mode: beefc0ff}}",
	} {
		if got := refusals(t, m, "s", y, ""); !strings.Contains(got, "marineris_ui") {
			t.Errorf("%s: refusals %q", form, got)
		}
	}
}

func TestStacksCannotShareTheNetworkOfAMarinerisContainer(t *testing.T) {
	m := manager(t)
	for _, ref := range []string{"marineris", "/marineris", "abad1dea0000", "abad1"} {
		for form, y := range map[string]string{
			"service":        "services: {a: {image: x, network_mode: 'container:" + ref + "'}}",
			"pre_start hook": "services: {a: {image: x, pre_start: [{command: [x], network_mode: 'container:" + ref + "'}]}}",
		} {
			if got := refusals(t, m, "s", y, ""); !strings.Contains(got, "container marineris") {
				t.Errorf("%s, %s: refusals %q", ref, form, got)
			}
		}
	}
	// Any other container stays a choice of the administrator.
	vs, err := m.Check(context.Background(), "s", []byte("services: {a: {image: x, network_mode: 'container:vpn'}}"), nil)
	if err != nil || len(vs) != 1 || vs[0].Level != Unsafe {
		t.Errorf("container:vpn: %+v %v", vs, err)
	}
}

func TestStacksJoinTheAppsAndOtherNetworks(t *testing.T) {
	for _, apps := range []string{"marineris-apps", "marineris_public"} {
		m := NewManager("/stacks", "", nil, nil, installation(t, "marineris", apps), apps)
		for _, y := range []string{
			"services: {a: {image: x, networks: [default, apps]}}\nnetworks: {apps: {external: true, name: " + apps + "}}",
			"services: {a: {image: x, network_mode: " + apps + "}}",
			"services: {a: {image: x, networks: [shared, vpn_default]}}\nnetworks: {shared: {external: true}, vpn_default: {external: true}}",
			"services: {a: {image: x, network_mode: bridge}, b: {image: x, network_mode: none}, c: {image: x, network_mode: 'service:a'}}",
			// The name of a network wins over the start of an ID, as in Docker.
			"services: {a: {image: x, network_mode: beef}}",
			// Declared but no longer used by any service.
			"services: {a: {image: x}}\nnetworks: {ui: {external: true, name: marineris_ui}}",
		} {
			if got := refusals(t, m, "s", y, ""); got != "" {
				t.Errorf("%s\nrefused: %s", y, got)
			}
		}
	}
}

func TestStacksAreRefusedWhenDockerDoesNotAnswer(t *testing.T) {
	down := errors.New("connection refused")
	for _, d := range []fakeDocker{{err: down}, {volumesErr: down}} {
		m := NewManager("/stacks", "", nil, nil, d, "marineris-apps")
		if got := refusals(t, m, "s", "services: {a: {image: x}}", ""); !strings.Contains(got, "Docker does not answer") {
			t.Fatalf("refusals %q", got)
		}
	}
}

func TestSafeStackPasses(t *testing.T) {
	m := manager(t)
	_, vs, err := m.Load(context.Background(), "media", []byte(`
services:
  jellyfin:
    image: jellyfin/jellyfin:10.10
    environment:
      TZ: ${TZ}
    volumes:
      - config:/config
      - ./cache:/cache
      - /srv/media:/media:ro
    cap_add: [CHOWN]
volumes:
  config: {}
`), []byte("TZ=Europe/Paris\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 0 {
		t.Fatalf("unexpected violations: %+v", vs)
	}
}

func TestInterpolationDoesNotSeeProcessEnv(t *testing.T) {
	t.Setenv("MARINERIS_SECRET_PROBE", "leaked-value")
	m := manager(t)
	p, vs, err := m.Load(context.Background(), "probe", []byte(`
services:
  app:
    image: alpine:3
    environment:
      X: ${MARINERIS_SECRET_PROBE:-unset}
`), nil)
	if err != nil || len(vs) != 0 {
		t.Fatalf("%v %+v", err, vs)
	}
	if v := p.Services["app"].Environment["X"]; v == nil || *v != "unset" {
		t.Fatalf("process environment leaked into stack: %v", v)
	}
}

func TestPreScanBlocksFileReadsOutsideStack(t *testing.T) {
	m := manager(t)
	for name, y := range map[string]string{
		"include":         "include: [/etc/compose.yaml]\nservices: {a: {image: x}}",
		"extends file":    "services: {a: {image: x, extends: {file: /etc/x.yaml, service: y}}}",
		"env_file abs":    "services: {a: {image: x, env_file: /opt/marineris/data/secrets/master.key}}",
		"env_file dotdot": "services: {a: {image: x, env_file: [../../secrets/master.key]}}",
		"env_file obj":    "services: {a: {image: x, env_file: [{path: /etc/shadow}]}}",
		"env_file var":    "services: {a: {image: x, env_file: ${HOME}/.env}}",
		"secret file":     "services: {a: {image: x}}\nsecrets: {s: {file: /etc/shadow}}",
		"config file":     "services: {a: {image: x}}\nconfigs: {c: {file: ../x}}",
		"hook env_file":   "services: {a: {image: x, pre_start: [{command: [x], env_file: [/etc/shadow]}]}}",
		"hook label_file": "services: {a: {image: x, pre_start: [{command: [x], label_file: ../x}]}}",
		"second document": "services: {a: {image: x}}\n---\nservices: {a: {env_file: /etc/shadow}}",
		"jobs":            "services: {a: {image: x}}\njobs: {j: {image: x}}",
		"unknown key":     "services: {a: {image: x}}\nunknown: {}",
		"no services":     "volumes: {}",
		"not yaml":        "{{{",
	} {
		_, vs, err := m.Load(context.Background(), "s", []byte(y), nil)
		if err == nil && len(vs) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestStackNameValidated(t *testing.T) {
	m := manager(t)
	for _, n := range []string{"", "../x", "a/b", "UPPER", strings.Repeat("a", 64)} {
		if _, _, err := m.Load(context.Background(), n, []byte("services: {a: {image: x}}"), nil); err == nil {
			t.Errorf("name %q accepted", n)
		}
	}
}

// The list of stacks loads every file, each time it is shown.
func TestAVariableThatIsNotSetIsNotLogged(t *testing.T) {
	var log bytes.Buffer
	logrus.SetOutput(&log)
	t.Cleanup(func() { logrus.SetOutput(os.Stderr) })
	p, vs, err := manager(t).Load(t.Context(), "s", []byte("services: {a: {image: 'x:${TAG}', environment: {A: '${B:-c}', D: $$E}}}"), nil)
	if err != nil || len(vs) != 0 || p.Services["a"].Image != "x:" || *p.Services["a"].Environment["A"] != "c" || *p.Services["a"].Environment["D"] != "$E" {
		t.Fatalf("%+v %+v %v", p, vs, err)
	}
	if log.Len() != 0 {
		t.Errorf("logged: %s", &log)
	}
}

func TestParseEnv(t *testing.T) {
	env, err := parseEnv([]byte("# comment\nA=1\nexport B=\"two words\"\nC='x'\n\n"))
	if err != nil || env["A"] != "1" || env["B"] != "two words" || env["C"] != "x" {
		t.Fatalf("%v %v", env, err)
	}
	for _, bad := range []string{"NOEQUALS", "=x", "A B=1", "$X=1"} {
		if _, err := parseEnv([]byte(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func FuzzPreScan(f *testing.F) {
	f.Add("services: {a: {image: x}}")
	f.Add("include: [a]")
	f.Fuzz(func(t *testing.T, y string) {
		_ = PreScan([]byte(y)) // must not panic
	})
}
