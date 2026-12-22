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
	// Unsafe settings give a container more control of the server, and have to
	// be accepted explicitly.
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
}

// Policy configures the checks.
type Policy struct {
	// StackDir is the stack's own directory on the host.
	StackDir string
	// AllowedBindRoots are host directories bind mounts may come from, in
	// addition to StackDir. Must match the socket proxy's allow-list.
	AllowedBindRoots []string
	// ReservedNames are container names used by the Marineris stack, besides
	// the names no container of a stack takes (ownNames).
	ReservedNames []string
	// Containers and Networks are the ones that exist on the server.
	Containers, Networks []Existing
	// AppsNetwork is the network stacks join to be published.
	AppsNetwork string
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
	var docs []map[string]any
	for dec := yaml.NewDecoder(bytes.NewReader(raw)); ; {
		var doc map[string]any
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return invalid("invalid YAML: " + err.Error())
		}
		if doc != nil {
			docs = append(docs, doc)
		}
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

func checkBind(src string, pol Policy) string {
	if !filepath.IsAbs(src) {
		return fmt.Sprintf("bind mount %q is not an absolute path", src)
	}
	clean := filepath.Clean(src)
	for _, f := range forbiddenPaths {
		if clean == f {
			return fmt.Sprintf("bind mount of %s is never allowed", clean)
		}
	}
	if strings.HasSuffix(clean, "docker.sock") || strings.Contains(clean, "/docker.sock") {
		return noDockerSocket
	}
	if within(clean, pol.StackDir) {
		return ""
	}
	for _, root := range pol.AllowedBindRoots {
		if within(clean, root) {
			return ""
		}
	}
	return fmt.Sprintf("bind mount %s is outside the stack directory and the allowed roots (%s)", clean, strings.Join(pol.AllowedBindRoots, ", "))
}

// within reports whether p is root or inside root (lexically, after Clean).
func within(p, root string) bool {
	if root == "" || !filepath.IsAbs(p) {
		return false
	}
	p, root = filepath.Clean(p), filepath.Clean(root)
	return p == root || strings.HasPrefix(p, root+string(filepath.Separator))
}

// Blocking returns the violations that prevent deployment given whether the
// admin acknowledged the unsafe ones.
func Blocking(vs []Violation, unsafeAck bool) []Violation {
	var out []Violation
	for _, v := range vs {
		if v.Level != Unsafe || !unsafeAck {
			out = append(out, v)
		}
	}
	return out
}
