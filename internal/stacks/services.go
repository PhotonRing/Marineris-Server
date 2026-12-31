package stacks

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Labels a compose file can set on a service for Marineris.
const (
	// MainLabel ("true") marks the service whose icon represents the stack.
	MainLabel = "io.marineris.main"
	// IconLabel names the service's icon: a dashboard-icons name
	// ("jellyfin") or an https URL.
	IconLabel = "io.marineris.icon"
)

// EnvVar is one environment variable of a service. Null values (KEY with
// no value: taken from the environment) have Unset set.
type EnvVar struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Unset bool   `json:"unset,omitempty"`
}

// Service is the editable part of a service definition, read from the
// compose document as written (before interpolation).
type Service struct {
	Name        string   `json:"name"`
	Image       string   `json:"image"`
	Restart     string   `json:"restart"`
	User        string   `json:"user"`
	Environment []EnvVar `json:"environment"`
	Volumes     []string `json:"volumes"`
	Mounts      []Mount  `json:"mounts"`
	Ports       []string `json:"ports"`
	Networks    []string `json:"networks"`
	Labels      []EnvVar `json:"labels"`
	// Fields written with the long (mapping) syntax cannot be edited as a
	// list of strings: the UI sends the user to the compose editor. Mounts tell
	// it one by one.
	LongSyntax []string `json:"long_syntax"`
	// Build is true for services built from a Dockerfile.
	Build bool `json:"build"`
}

// Main reports whether the service is marked as the stack's main service.
func (s Service) Main() bool { return labelValue(s.Labels, MainLabel) == "true" }

// Icon returns the icon label, if any.
func (s Service) Icon() string { return labelValue(s.Labels, IconLabel) }

func labelValue(labels []EnvVar, key string) string {
	for _, l := range labels {
		if l.Key == key {
			return l.Value
		}
	}
	return ""
}

// Services reads the services of a compose document, in file order.
func Services(composeYAML []byte) ([]Service, error) {
	_, services, err := parse(composeYAML)
	if err != nil {
		return nil, err
	}
	out := []Service{}
	for i := 0; i+1 < len(services.Content); i += 2 {
		name, def := services.Content[i].Value, services.Content[i+1]
		s := Service{Name: name, Environment: []EnvVar{}, Volumes: []string{}, Mounts: readMounts(def), Ports: []string{}, Networks: []string{}, Labels: []EnvVar{}, LongSyntax: []string{}}
		if def.Kind != yaml.MappingNode {
			out = append(out, s)
			continue
		}
		for j := 0; j+1 < len(def.Content); j += 2 {
			key, val := def.Content[j].Value, def.Content[j+1]
			switch key {
			case "image":
				s.Image = val.Value
			case "restart":
				s.Restart = val.Value
			case "user":
				s.User = val.Value
			case "build":
				s.Build = true
			case "environment", "labels":
				vars, long := keyValues(val)
				if long {
					s.LongSyntax = append(s.LongSyntax, key)
				}
				if key == "environment" {
					s.Environment = vars
				} else {
					s.Labels = vars
				}
			case "volumes", "ports":
				items, long := scalars(val)
				if key == "volumes" {
					s.Volumes = items // Mounts has them all
					continue
				}
				s.Ports = items
				if long {
					s.LongSyntax = append(s.LongSyntax, key)
				}
			case "networks":
				switch val.Kind {
				case yaml.SequenceNode:
					s.Networks, _ = scalars(val)
				case yaml.MappingNode:
					for k := 0; k+1 < len(val.Content); k += 2 {
						s.Networks = append(s.Networks, val.Content[k].Value)
						if v := val.Content[k+1]; v.Kind != yaml.ScalarNode || v.Tag != "!!null" {
							if v.Kind != yaml.MappingNode || len(v.Content) > 0 {
								s.LongSyntax = appendOnce(s.LongSyntax, "networks")
							}
						}
					}
				}
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// TopVolumes returns the volumes declared at the top level of a compose
// document.
func TopVolumes(composeYAML []byte) []string {
	out := []string{}
	doc, _, err := parse(composeYAML)
	if err != nil {
		return out
	}
	if vols := resolve(mapGet(doc.Content[0], "volumes")); vols != nil && vols.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(vols.Content); i += 2 {
			out = append(out, vols.Content[i].Value)
		}
	}
	return out
}

func appendOnce(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

// keyValues reads environment/labels in either form ("K=v" list or map).
func keyValues(n *yaml.Node) ([]EnvVar, bool) {
	out := []EnvVar{}
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			v := n.Content[i+1]
			if v.Kind != yaml.ScalarNode {
				return out, true
			}
			out = append(out, EnvVar{Key: n.Content[i].Value, Value: v.Value, Unset: v.Tag == "!!null"})
		}
	case yaml.SequenceNode:
		for _, item := range n.Content {
			if item.Kind != yaml.ScalarNode {
				return out, true
			}
			k, v, ok := strings.Cut(item.Value, "=")
			out = append(out, EnvVar{Key: k, Value: v, Unset: !ok})
		}
	}
	return out, false
}

// scalars reads a list of strings; long is set when an item is a mapping.
func scalars(n *yaml.Node) ([]string, bool) {
	out := []string{}
	long := false
	if n.Kind != yaml.SequenceNode {
		return out, n.Kind != yaml.ScalarNode || n.Tag != "!!null"
	}
	for _, item := range n.Content {
		if item.Kind != yaml.ScalarNode {
			long = true
			continue
		}
		out = append(out, item.Value)
	}
	return out, long
}

func parse(composeYAML []byte) (*yaml.Node, *yaml.Node, error) {
	if len(composeYAML) > MaxComposeSize {
		return nil, nil, errors.New("compose file too large")
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(composeYAML, &doc); err != nil {
		return nil, nil, fmt.Errorf("compose file: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil, errors.New("compose file: expected a mapping at the top level")
	}
	services := mapGet(doc.Content[0], "services")
	if services == nil || services.Kind != yaml.MappingNode {
		return nil, nil, errors.New("compose file: no services")
	}
	return &doc, services, nil
}

func mapGet(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// ServiceEdit lists the fields to change; nil fields are left untouched and
// empty values remove the key.
type ServiceEdit struct {
	Image       *string   `json:"image,omitempty"`
	Restart     *string   `json:"restart,omitempty"`
	Environment *[]EnvVar `json:"environment,omitempty"`
	Volumes     *[]string `json:"volumes,omitempty"`
	Mounts      *[]Mount  `json:"mounts,omitempty"`
	// Shares are those of the stack to create or change; the others stay.
	Shares   *[]Share  `json:"shares,omitempty"`
	Labels   *[]EnvVar `json:"labels,omitempty"`
	Ports    *[]string `json:"ports,omitempty"`
	Networks *[]string `json:"networks,omitempty"`
}

// changes leaves out the fields that have the value given already.
func (e ServiceEdit) changes(s Service) ServiceEdit {
	text := func(sent **string, has string) {
		if *sent != nil && strings.TrimSpace(**sent) == strings.TrimSpace(has) {
			*sent = nil
		}
	}
	text(&e.Image, s.Image)
	text(&e.Restart, s.Restart)
	dropSame(&e.Environment, s.Environment)
	dropSame(&e.Labels, s.Labels)
	dropSame(&e.Volumes, s.Volumes)
	dropSame(&e.Ports, s.Ports)
	dropSame(&e.Networks, s.Networks)
	if e.Mounts != nil && slices.EqualFunc(*e.Mounts, s.Mounts, func(a, b Mount) bool { return a.ID == b.ID && a.sameAs(b) }) {
		e.Mounts = nil
	}
	return e
}

func dropSame[T comparable](sent **[]T, has []T) {
	if *sent != nil && slices.Equal(**sent, has) {
		*sent = nil
	}
}

func serviceNamed(composeYAML []byte, name string) (Service, error) {
	all, err := Services(composeYAML)
	if err != nil {
		return Service{}, err
	}
	i := slices.IndexFunc(all, func(s Service) bool { return s.Name == name })
	if i < 0 {
		return Service{}, fmt.Errorf("no service %q", name)
	}
	return all[i], nil
}

// EditService returns the compose document and .env with one service changed. The
// rest of the document (other services, comments, key order, layout) is kept, and
// so is a field given with the value it has. Only the password of a share changes
// .env.
func EditService(composeYAML, env []byte, service string, e ServiceEdit) (compose, nextEnv []byte, err error) {
	doc, services, err := parse(composeYAML)
	if err != nil {
		return nil, nil, err
	}
	def := mapGet(services, service)
	if def == nil {
		return nil, nil, fmt.Errorf("no service %q", service)
	}
	current, err := serviceNamed(composeYAML, service)
	if err != nil {
		return nil, nil, err
	}
	if e = e.changes(current); e.Shares != nil && sameShares(*e.Shares, readShares(doc)) {
		e.Shares = nil
	}
	if e == (ServiceEdit{}) {
		return composeYAML, env, nil
	}
	if e.Mounts != nil && e.Volumes != nil {
		return nil, nil, errors.New("give mounts or volumes, not both")
	}
	makeMapping(def)
	str := func(key string, v *string) {
		if v == nil {
			return
		}
		if strings.TrimSpace(*v) == "" {
			mapDelete(def, key)
			return
		}
		mapSet(def, key, &yaml.Node{Kind: yaml.ScalarNode, Value: strings.TrimSpace(*v)})
	}
	list := func(key string, v *[]string) {
		if v == nil {
			return
		}
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, item := range *v {
			if item = strings.TrimSpace(item); item != "" {
				seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: item, Style: quoteIfNeeded(item)})
			}
		}
		if len(seq.Content) == 0 {
			mapDelete(def, key)
			return
		}
		mapSet(def, key, seq)
	}
	keyValues := func(key string, vars *[]EnvVar) error {
		if vars == nil {
			return nil
		}
		kv := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		seen := map[string]bool{}
		for _, v := range *vars {
			k := strings.TrimSpace(v.Key)
			if k == "" {
				continue
			}
			if strings.ContainsAny(k, "= \t\n:") {
				return fmt.Errorf("%s: invalid name %q", key, k)
			}
			if seen[k] {
				return fmt.Errorf("%s: %s is set twice", key, k)
			}
			seen[k] = true
			val := &yaml.Node{Kind: yaml.ScalarNode, Value: v.Value, Style: yaml.DoubleQuotedStyle}
			if v.Unset {
				val = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: ""}
			}
			kv.Content = append(kv.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: k}, val)
		}
		if len(kv.Content) == 0 {
			mapDelete(def, key)
		} else {
			mapSet(def, key, kv)
		}
		return nil
	}
	str("image", e.Image)
	str("restart", e.Restart)
	if err := keyValues("environment", e.Environment); err != nil {
		return nil, nil, err
	}
	if err := keyValues("labels", e.Labels); err != nil {
		return nil, nil, err
	}
	if e.Shares != nil { // first: the mounts declare the volumes that are missing
		if env, err = editShares(doc, env, *e.Shares); err != nil {
			return nil, nil, err
		}
	}
	if e.Mounts != nil {
		if err := editMounts(doc, services, def, *e.Mounts); err != nil {
			return nil, nil, err
		}
	}
	list("volumes", e.Volumes)
	list("ports", e.Ports)
	list("networks", e.Networks)
	compose, err = render(doc, composeYAML)
	return compose, env, err
}

// quotesOf is the kind of quotes a text is written with, for the one that takes its
// place; none for no text.
func quotesOf(n *yaml.Node) yaml.Style {
	if n == nil || n.Kind != yaml.ScalarNode {
		return 0
	}
	return n.Style & (yaml.DoubleQuotedStyle | yaml.SingleQuotedStyle)
}

// quoteIfNeeded quotes list items YAML would not read back as the same
// string, and port mappings ("80:80" is a base-60 number in YAML 1.1).
func quoteIfNeeded(s string) yaml.Style {
	var v any
	if err := yaml.Unmarshal([]byte(s), &v); err != nil || v != s || portLike.MatchString(s) {
		return yaml.DoubleQuotedStyle
	}
	return 0
}

var portLike = regexp.MustCompile(`^[0-9.:/a-z-]*[0-9]:[0-9]`)

func mapSet(m *yaml.Node, key string, val *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			// Keep comments attached to the old value.
			val.HeadComment, val.LineComment, val.FootComment = m.Content[i+1].HeadComment, m.Content[i+1].LineComment, m.Content[i+1].FootComment
			m.Content[i+1] = val
			return
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, val)
}

func mapDelete(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}

// PinVolumeNames gives every volume the stack owns an explicit name equal to
// the one Docker already uses (<project>_<key>), so the stack keeps its data
// when its project name changes (rename). External volumes and volumes that
// already have a name are left alone, and so are those the server does not have
// (exists): the file can declare some that no deployment has created yet.
func PinVolumeNames(composeYAML []byte, project string, exists func(volume string) bool) ([]byte, error) {
	doc, _, err := parse(composeYAML)
	if err != nil {
		return nil, err
	}
	vols := mapGet(doc.Content[0], "volumes")
	if vols == nil || vols.Kind != yaml.MappingNode || len(vols.Content) == 0 {
		return composeYAML, nil
	}
	changed := false
	for i := 0; i+1 < len(vols.Content); i += 2 {
		key, decl := vols.Content[i].Value, vols.Content[i+1]
		if mapGet(decl, "name") != nil {
			continue
		}
		if ext := mapGet(decl, "external"); ext != nil && ext.Value != "false" {
			continue
		}
		if !exists(project + "_" + key) {
			continue
		}
		if decl.Kind != yaml.MappingNode {
			*decl = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		decl.Style = 0 // block style, for readability
		mapSet(decl, "name", &yaml.Node{Kind: yaml.ScalarNode, Value: project + "_" + key})
		changed = true
	}
	if !changed {
		return composeYAML, nil
	}
	return render(doc, composeYAML)
}
