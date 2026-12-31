package stacks

import (
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"gopkg.in/yaml.v3"
)

// What a mount shows of its source beyond the plain folder: the disks mounted
// later in a host folder, or one folder of a volume only.

// followsDisks is the propagation of a host folder that shows the disks mounted
// in it later. The server sees nothing of what the container mounts.
const followsDisks = types.PropagationRSlave

// shortOptions are the options of the short syntax that a Mount tells whole,
// however they are written.
var shortOptions = []string{"", ":rw", ":ro", ":rslave", ":rw,rslave", ":rslave,rw", ":ro,rslave", ":rslave,ro"}

// readParts reads the "bind" and "volume" keys of the long syntax, and tells of
// each whether the mount says all of it.
func (m *Mount) readParts(n *yaml.Node) (bind, volume bool) {
	only := func(key, option string) string {
		of := resolve(valueOf(n, key))
		if of == nil || of.Kind != yaml.MappingNode || len(of.Content) != 2 || of.Content[0].Value != option {
			return ""
		}
		if v := resolve(of.Content[1]); v.Kind == yaml.ScalarNode && v.ShortTag() != "!!null" {
			return v.Value
		}
		return ""
	}
	m.LaterDisks = only("bind", "propagation") == followsDisks
	m.SubFolder = only("volume", "subpath")
	return m.LaterDisks, m.SubFolder != ""
}

func (m Mount) checkParts() *FieldError {
	switch folder := cutVariables(m.SubFolder); {
	case m.LaterDisks && m.Type != MountBind:
		return &FieldError{Field: "later_disks", Message: "mounts: only a host folder can follow the disks mounted later in it"}
	case m.SubFolder == "":
	case m.Type != MountVolume || m.Source == "":
		return &FieldError{Field: "sub_folder", Message: "mounts: only a volume with a name can be mounted by one of its folders"}
	case strings.HasPrefix(m.SubFolder, "/"), slices.Contains(strings.Split(folder, "/"), ".."), strings.ContainsAny(folder, "\r\n"):
		return &FieldError{Field: "sub_folder", Message: "mounts: the sub-folder must be a path inside the volume (films/new), without a '/' first and without '..'"}
	}
	return nil
}

// changeParts writes in the long syntax what differs from the mount it had.
func (m Mount) changeParts(node *yaml.Node, from Mount) {
	if m.LaterDisks != from.LaterDisks {
		value := ""
		if m.LaterDisks {
			value = followsDisks
		}
		setOnly(node, "bind", "propagation", value)
	}
	if m.SubFolder != from.SubFolder {
		setOnly(node, "volume", "subpath", m.SubFolder)
	}
}

// setOnly writes the only option a key of a mount has; without a value, the key
// goes.
func setOnly(node *yaml.Node, key, option, value string) {
	if value == "" {
		mapDelete(node, key)
		return
	}
	text := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
	of := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	if was := resolve(mapGet(node, key)); was != nil && was.Kind == yaml.MappingNode {
		of.Style = was.Style
		if v := mapGet(was, option); v != nil && v.Kind == yaml.ScalarNode {
			text.Style = v.Style & (yaml.DoubleQuotedStyle | yaml.SingleQuotedStyle)
		}
	}
	mapSet(of, option, text)
	mapSet(node, key, of)
}
