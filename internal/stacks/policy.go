// Package stacks manages docker-compose stacks: safe loading, a security
// policy check, and deployment through the Docker Compose SDK.
package stacks

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"gopkg.in/yaml.v3"
)

// Level tells whether a finding can be accepted.
type Level string

const (
	// Refused settings are never deployed: they cannot work here, would hand
	// the host to the stack, or would reach Marineris itself.
	Refused Level = "refused"
	// Unsafe settings give a container more control of the server: the Owner
	// has to accept them.
	Unsafe Level = "unsafe"
)

// Violation is a policy finding for a stack.
type Violation struct {
	// Service is empty for what the services share (networks, volumes...).
	Service string `json:"service,omitempty"`
	// Setting is the path of the setting, inside the service when there is
	// one: "cap_add", "deploy.resources.reservations.devices",
	// "pre_start.privileged", "volumes.data.driver". It has no list index.
	Setting string `json:"setting"`
	// Value is what the file sets, after interpolation, written the same way
	// whatever the syntax used and the order of a list. A list of values gives
	// one finding each.
	Value   string `json:"value"`
	Message string `json:"message"`
	Level   Level  `json:"level"`
	// Accepted: the Owner accepted this unsafe setting (NewReview).
	Accepted bool `json:"accepted,omitempty"`
	// VolumeOf is the other stack whose volume this finding is about.
	VolumeOf string `json:"-"`
	// Partial: the check could not go to its end, so that other findings may
	// be missing.
	Partial bool `json:"-"`
	// DockerAccess: the setting gives the container Docker, and with it the
	// whole server. Refused, it can be accepted once the server allows it.
	DockerAccess bool `json:"docker_access,omitempty"`
}

// Policy configures the checks.
type Policy struct {
	// StackDir is the stack's own directory on the host, and StacksDir the one
	// that holds those of all stacks, in Marineris's data folder.
	StackDir, StacksDir string
	// AllowedBindRoots are host directories bind mounts may come from, in
	// addition to StackDir. Must match the socket proxy's allow-list.
	AllowedBindRoots []string
	// ReservedNames are container names used by the Marineris stack, besides
	// the names no container of a stack takes (ownNames).
	ReservedNames []string
	// AppsNetwork is the network stacks join to be published.
	AppsNetwork string
	Server
}

// Server is what exists on the server when a stack is checked.
type Server struct {
	Containers, Networks []Existing
	Volumes              []Volume
	// OwnPaths are the folders and files of the host that Docker says Marineris
	// uses: its data folder, those behind its volumes, what else it mounts, and
	// what it was started from.
	OwnPaths []string
	// LockedVolumes are those of the locked stacks (locked.go).
	LockedVolumes []LockedVolume
	// VolumeOwners tells whose each volume is (shared_volumes.go).
	VolumeOwners VolumeOwners
	// OwnProjects are the Compose projects of Marineris (names.go).
	OwnProjects map[string]bool
	// PortalHosts are the hosts of the sign-in portal, as DNS compares them
	// (portal.go).
	PortalHosts map[string]bool
}

// Volume is a volume that exists on the server.
type Volume struct {
	Name string
	// Own is set for Marineris's own, which stacks may not use.
	Own     bool
	Driver  string
	Options map[string]string
}

// Existing is a container or network that exists on the server.
type Existing struct {
	ID, Name string
	// Own is set for Marineris's own, which stacks may not join.
	Own bool
}

// Host paths that may never be bind mounted, even inside an allowed root.
var forbiddenPaths = []string{
	"/", "/etc", "/root", "/home", "/boot", "/dev", "/proc", "/sys", "/run", "/var/run",
	"/var/lib/docker", "/var/lib/containerd", "/usr", "/bin", "/sbin", "/lib", "/lib64",
}

// Models pass here to be refused with their reason by Check.
var allowedTopLevel = map[string]bool{
	"services": true, "networks": true, "volumes": true, "secrets": true, "configs": true,
	"name": true, "version": true, "models": true,
}

// PreScan inspects the raw compose file before it is loaded. It refuses
// constructs that make the loader read files outside the stack directory
// (include, extends from another file) and unknown top-level keys.
func PreScan(raw []byte) []Violation {
	invalid := func(msg string) []Violation {
		return []Violation{{Message: msg, Level: Refused}}
	}
	docs, err := documents(raw)
	if err != nil {
		return invalid("invalid YAML: " + err.Error())
	}
	if len(docs) == 0 {
		return invalid("the compose file is empty")
	}
	var out []Violation
	services := 0
	for _, doc := range docs {
		out = append(out, preScanDocument(doc)...)
		s, _ := doc["services"].(map[string]any)
		services += len(s)
	}
	if services == 0 {
		out = append(out, invalid("the compose file defines no services")...)
	}
	return out
}

// documents decodes the YAML documents of a compose file, without the empty
// ones.
func documents(raw []byte) ([]map[string]any, error) {
	var docs []map[string]any
	for dec := yaml.NewDecoder(bytes.NewReader(raw)); ; {
		var doc map[string]any
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return docs, nil
		}
		if err != nil {
			return nil, err
		}
		if doc != nil {
			docs = append(docs, doc)
		}
	}
}

func preScanDocument(doc map[string]any) []Violation {
	var out []Violation
	refuse := func(service, setting, value, msg string) {
		out = append(out, Violation{Service: service, Setting: setting, Value: value, Message: msg, Level: Refused})
	}
	for _, k := range slices.Sorted(maps.Keys(doc)) {
		switch {
		case strings.HasPrefix(k, "x-") || allowedTopLevel[k]:
		case k == "include":
			refuse("", k, "", "'include' is not supported: put everything in one compose file")
		default:
			refuse("", k, "", fmt.Sprintf("unknown top-level key %q", k))
		}
	}
	// The loader reads these files while loading; refuse paths that could
	// point outside the stack directory before that happens.
	readsFiles := func(service, prefix string, spec map[string]any) {
		for _, key := range []string{"env_file", "label_file"} {
			for _, p := range filePaths(spec[key]) {
				if !relativeInside(p) {
					refuse(service, prefix+key, p, fmt.Sprintf("%s %q must be a relative path inside the stack directory", key, p))
				}
			}
		}
	}
	services, _ := doc["services"].(map[string]any)
	for _, name := range slices.Sorted(maps.Keys(services)) {
		svc, _ := services[name].(map[string]any)
		if ext, ok := svc["extends"].(map[string]any); ok {
			if file, hasFile := ext["file"]; hasFile {
				refuse(name, "extends", fmt.Sprint(file), "'extends' from another file is not supported")
			}
		}
		readsFiles(name, "", svc)
		hooks, _ := svc["pre_start"].([]any)
		for _, h := range hooks {
			hook, _ := h.(map[string]any)
			readsFiles(name, hookPrefix, hook)
		}
	}
	for _, section := range []string{"secrets", "configs"} {
		entries, _ := doc[section].(map[string]any)
		for _, name := range slices.Sorted(maps.Keys(entries)) {
			e, _ := entries[name].(map[string]any)
			if f, ok := e["file"].(string); ok && !relativeInside(f) {
				refuse("", section+"."+name+".file", f, fmt.Sprintf("%s %q: file must be a relative path inside the stack directory", section, name))
			}
		}
	}
	return out
}

// filePaths extracts paths from a string, a list of strings or a list of
// {path: ...} objects.
func filePaths(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, e := range x {
			switch y := e.(type) {
			case string:
				out = append(out, y)
			case map[string]any:
				if p, ok := y["path"].(string); ok {
					out = append(out, p)
				}
			}
		}
		return out
	}
	return nil
}

func relativeInside(p string) bool {
	if p == "" || filepath.IsAbs(p) || strings.Contains(p, "$") || strings.HasPrefix(p, "~") {
		return false
	}
	c := filepath.Clean(p)
	return c != ".." && !strings.HasPrefix(c, "../")
}

// systemLabel marks the Marineris stack's own containers, volumes and
// networks (protected from the UI); user stacks may not claim it.
const systemLabel = "io.marineris.system"

// Check applies the security policy to a loaded project: every setting it
// holds goes through its classification (settings.go).
func Check(p *types.Project, pol Policy) []Violation {
	c := &checker{pol: pol, project: p, settings: settings}
	c.fields("", reflect.ValueOf(*p))
	return c.out
}

// findOwn tells whether a reference leads to one of Marineris's own.
func findOwn(list []Existing, ref string) (Existing, bool) {
	return find(list, ref, func(e Existing) bool { return e.Own })
}

// find looks a reference up as Docker does (a name or a whole ID first, then
// the start of an ID) among the entries wanted.
func find(list []Existing, ref string, wanted func(Existing) bool) (Existing, bool) {
	if ref == "" {
		return Existing{}, false
	}
	exact := false
	for _, e := range list {
		if e.Name == ref || e.ID == ref {
			if wanted(e) {
				return e, true
			}
			exact = true
		}
	}
	if !exact {
		for _, e := range list {
			if wanted(e) && strings.HasPrefix(e.ID, ref) {
				return e, true
			}
		}
	}
	return Existing{}, false
}

// verdict is what a rule says of a value; the zero one allows it.
type verdict struct {
	level        Level
	why          string
	dockerAccess bool
	volumeOf     string
}

func (v verdict) allows() bool { return v == verdict{} }

func refusal(format string, args ...any) verdict {
	return verdict{level: Refused, why: fmt.Sprintf(format, args...)}
}

// checkBind judges a folder or file of the host that a stack mounts. The path is
// compared as written: symlinks are not followed.
func checkBind(src string, pol Policy) verdict {
	if !filepath.IsAbs(src) {
		return refusal("bind mount %q is not an absolute path", src)
	}
	clean := filepath.Clean(src)
	for _, f := range forbiddenPaths {
		if clean == f {
			return refusal("bind mount of %s is never allowed", clean)
		}
	}
	if strings.HasSuffix(clean, "docker.sock") || strings.Contains(clean, "/docker.sock") {
		if src != dockerSocket {
			return refusal("the Docker socket is only accepted under its usual path: write %s instead of %s", dockerSocket, src)
		}
		return judgeDockerAccess(pol)
	}
	if within(clean, pol.StackDir) {
		return verdict{}
	}
	if within(clean, pol.StacksDir) {
		return verdict{level: Unsafe, why: fmt.Sprintf("bind mount %s gives access to the folders of other stacks", clean)}
	}
	if reachesOwnPath(clean, pol) {
		return refusal("bind mount %s reaches the files of Marineris itself", clean)
	}
	for _, root := range pol.AllowedBindRoots {
		if within(clean, root) {
			return verdict{}
		}
	}
	return refusal("bind mount %s is outside the stack directory and the allowed roots (%s)", clean, strings.Join(pol.AllowedBindRoots, ", "))
}

// dockerSocket is the one path that leads a stack to Docker. Compose mounts it
// for use_api_socket.
const dockerSocket = "/var/run/docker.sock"

// judgeDockerAccess lets the Owner accept access to Docker once the server
// allows it: the socket itself is among the allowed roots, not a folder that
// holds it. The socket proxy has the same list.
func judgeDockerAccess(pol Policy) verdict {
	if slices.Contains(pol.AllowedBindRoots, dockerSocket) {
		return verdict{level: Unsafe, why: "gives access to Docker: the container will control the whole server, Marineris included", dockerAccess: true}
	}
	// deploy/compose.yml adds the folder of the stacks to the list of .env.
	roots := slices.DeleteFunc(slices.Clone(pol.AllowedBindRoots), func(root string) bool { return root == pol.StacksDir })
	v := refusal("access to Docker is not allowed on this server. To let the Owner accept it, put this line in Marineris's .env: %s=%s and run 'docker compose up -d' again",
		"MARINERIS_ALLOWED_BIND_ROOTS", strings.Join(append(roots, dockerSocket), ","))
	v.dockerAccess = true
	return v
}

// reachesOwnPath tells whether a path is one of Marineris's, is inside one, or
// holds one. Its data folder is known without Docker: it holds the stacks.
func reachesOwnPath(path string, pol Policy) bool {
	if filepath.Clean(path) == "/" {
		return true
	}
	for _, own := range append([]string{filepath.Dir(pol.StacksDir)}, pol.OwnPaths...) {
		if within(path, own) || within(own, path) {
			return true
		}
	}
	return false
}

// within reports whether p is root or inside root (lexically, after Clean).
func within(p, root string) bool {
	if root == "" || !filepath.IsAbs(p) {
		return false
	}
	p, root = filepath.Clean(p), filepath.Clean(root)
	return p == root || strings.HasPrefix(p, root+string(filepath.Separator))
}
