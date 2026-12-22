package stacks

import (
	"context"
	"slices"
	"strings"
	"testing"
)

const (
	dockerSocketPath = "/var/run/docker.sock"
	dataFolder       = "/opt/marineris/data"
)

// As deploy/compose.yml gives them: the folder of the stacks, then those of .env.
var (
	usualRoots  = []string{dataFolder + "/stacks", "/srv", "/mnt"}
	dockerRoots = append(slices.Clone(usualRoots), dockerSocketPath)
)

// The ways a stack asks for access to Docker, with the finding they give.
var dockerAccess = []struct {
	yaml string
	want Setting
}{
	{"services: {a: {image: x, use_api_socket: true}}", Setting{"a", "use_api_socket", "true"}},
	{"services: {a: {image: x, volumes: ['/var/run/docker.sock:/var/run/docker.sock']}}", Setting{"a", "volumes", "/var/run/docker.sock:/var/run/docker.sock:rw"}},
	{"services: {a: {image: x, volumes: ['/var/run/docker.sock:/d.sock:ro']}}", Setting{"a", "volumes", "/var/run/docker.sock:/d.sock:ro"}},
	{"services: {a: {image: x, volumes: [{type: bind, source: /var/run/docker.sock, target: /d, bind: {propagation: rshared}}]}}", Setting{"a", "volumes", "/var/run/docker.sock:/d:rw,rshared"}},
	{"services: {a: {image: x, pre_start: [{command: [x], use_api_socket: true}]}}", Setting{"a", "pre_start.use_api_socket", "true"}},
	{undeclared("'/var/run/docker.sock:/var/run/docker.sock'"), Setting{"a", "pre_start.volumes", "/var/run/docker.sock:/var/run/docker.sock:rw"}},
	{volume("v: {driver_opts: {type: none, o: bind, device: /var/run/docker.sock}}"), Setting{"", "volumes.v.driver_opts", "{device: /var/run/docker.sock, o: bind, type: none}"}},
	{volume("docker: {}"), Setting{"", "volumes.docker.driver_opts", "{device: /var/run/docker.sock, o: bind, type: none}"}},
	{volume("v: {driver: local, driver_opts: {type: none, o: 'ro,rbind', device: /var/run/docker.sock}}"), Setting{"", "volumes.v.driver_opts", `{device: /var/run/docker.sock, o: "ro,rbind", type: none}`}},
}

// Other ways to write the path of the socket, or other places it is at.
var otherSockets = []string{
	"/run/docker.sock", "/var/run/docker.sock/", "/var/run/../run/docker.sock", "/var//run/docker.sock", "/var/run/./docker.sock",
	"/run/user/1000/docker.sock", "/proc/1/root/run/docker.sock", "/srv/docker.sock", "/var/run/docker.sock/x",
}

func checkWithRoots(t *testing.T, roots []string, compose string) []Violation {
	t.Helper()
	m := NewManager(dataFolder+"/stacks", "", roots, nil, installation(t, "marineris", "marineris-apps"), "marineris-apps")
	vs, err := m.Check(context.Background(), "s", []byte(compose), nil)
	if err != nil {
		t.Fatalf("%s\n%v", compose, err)
	}
	return vs
}

func TestAccessToDockerNeedsTheServerThenTheOwner(t *testing.T) {
	for _, c := range dockerAccess {
		vs := withoutHook(t, c.yaml, checkWithRoots(t, usualRoots, c.yaml))
		if len(vs) != 1 || vs[0].Level != Refused || vs[0].Key() != c.want || !vs[0].DockerAccess {
			t.Errorf("not allowed on the server: %s\nfindings %+v", c.yaml, vs)
		} else {
			for _, part := range []string{"MARINERIS_ALLOWED_BIND_ROOTS=/srv,/mnt,/var/run/docker.sock ", ".env", "docker compose up -d"} {
				if !strings.Contains(vs[0].Message, part) {
					t.Errorf("%s\nmessage %q does not have %q", c.yaml, vs[0].Message, part)
				}
			}
		}
		vs = withoutHook(t, c.yaml, checkWithRoots(t, dockerRoots, c.yaml))
		if len(vs) != 1 || vs[0].Level != Unsafe || vs[0].Key() != c.want || !vs[0].DockerAccess || !strings.Contains(vs[0].Message, "control the whole server") {
			t.Errorf("allowed on the server: %s\nfindings %+v", c.yaml, vs)
			continue
		}
		if err := NewReview(vs, nil).Err(); err == nil {
			t.Errorf("%s\ndeploys before the Owner accepts it", c.yaml)
		}
		if err := NewReview(vs, []Acceptance{{Setting: c.want}}).Err(); err != nil {
			t.Errorf("%s\naccepted, yet: %v", c.yaml, err)
		}
	}
}

func TestOnlyOnePathLeadsToDocker(t *testing.T) {
	for _, path := range otherSockets {
		for form, y := range map[string]string{
			"service, short": "services: {a: {image: x, volumes: ['" + path + ":/d']}}",
			"service, long":  "services: {a: {image: x, volumes: [{type: bind, source: " + path + ", target: /d}]}}",
			"pre_start hook": undeclared("'" + path + ":/d'"),
			"volume":         volume("v: {driver_opts: {type: none, o: bind, device: " + path + "}}"),
		} {
			// Allowing that path does not make it one to use.
			vs := withoutHook(t, y, checkWithRoots(t, append(slices.Clone(dockerRoots), path), y))
			if len(vs) != 1 || vs[0].Level != Refused || vs[0].DockerAccess || !strings.Contains(vs[0].Message, "/var/run/docker.sock") {
				t.Errorf("%s, %s: findings %+v", path, form, vs)
			}
		}
	}
}

func TestAllowingTheSocketOpensNothingElse(t *testing.T) {
	for _, path := range []string{"/", "/var", "/var/run", "/var/run/", "/run", "/var/run/docker", "/var/run/docker.pid", "/run/containerd/containerd.sock", "/var/lib/docker", "/etc"} {
		for _, y := range []string{
			"services: {a: {image: x, volumes: ['" + path + ":/d']}}",
			volume("v: {driver_opts: {type: none, o: bind, device: " + path + "}}"),
		} {
			if vs := checkWithRoots(t, dockerRoots, y); len(vs) != 1 || vs[0].Level != Refused {
				t.Errorf("%s\nfindings %+v", y, vs)
			}
		}
	}
	// A folder that holds the socket does not allow it.
	for _, root := range []string{"/var/run", "/run/docker.sock", "/var", "/"} {
		if vs := checkWithRoots(t, []string{root}, dockerAccess[1].yaml); len(vs) != 1 || vs[0].Level != Refused {
			t.Errorf("with %s allowed: findings %+v", root, vs)
		}
	}
}

// The page offers these as the start of a path.
func TestTheSocketIsNotOfferedAsAFolder(t *testing.T) {
	m := NewManager(dataFolder+"/stacks", "", dockerRoots, nil, nil, "")
	if got := m.BindRoots(); !slices.Equal(got, usualRoots) {
		t.Fatalf("folders %q, want %q", got, usualRoots)
	}
}
