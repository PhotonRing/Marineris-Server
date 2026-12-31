package stacks

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/format"
	"github.com/compose-spec/compose-go/v2/types"
	"gopkg.in/yaml.v3"
)

// Types of a Mount.
const (
	MountVolume = "volume"
	MountBind   = "bind"  // a host folder
	MountMemory = "tmpfs" // a folder kept in memory
	MountOther  = "other" // what the editor cannot tell, or does not know
)

// Mount is one entry of a service's volumes or tmpfs, as the stack page edits it.
//
// To add a field: read it in readShort or readLong, write it in short or
// changeLong, judge it in check. It must be comparable: an entry was changed when
// one of its fields was.
type Mount struct {
	// ID is the place of the entry in the file it was read from ("volumes/0",
	// "tmpfs/1"); empty for a new one.
	ID       string `json:"id,omitempty"`
	Type     string `json:"type"`
	Source   string `json:"source"` // volume name (empty: anonymous) or host path
	Target   string `json:"target"` // path inside the container
	ReadOnly bool   `json:"read_only"`
	// LaterDisks: the container sees the disks mounted later in a host folder.
	LaterDisks bool `json:"later_disks"`
	// SubFolder is the only folder of a named volume that is mounted; empty: all of it.
	SubFolder string `json:"sub_folder"`
	// External declares a volume that the stack does not own (an existing
	// Docker volume) when it is not declared in the file yet.
	External bool `json:"external,omitempty"`

	// Of a folder kept in memory (memory.go): its size in bytes, and its permissions
	// in octal ("1777"), if given. NoSize: the file gives no size, so Linux allows
	// half of the server's memory; it is told, never read from an edit.
	Size   int64  `json:"size,omitempty"`
	Mode   string `json:"mode,omitempty"`
	NoSize bool   `json:"no_size,omitempty"`

	// Editable: the fields above say all that the entry does. One that is not can
	// only be kept or removed; Text is then the entry, on one line.
	Editable bool   `json:"editable"`
	Text     string `json:"text,omitempty"`
}

// FieldError is a refused value of an edit: Field names it by its place in the
// request ("mounts.2.target").
type FieldError struct{ Field, Message string }

func (e *FieldError) Error() string { return e.Message }

// sameAs reports whether two mounts say the same, wherever they are.
func (m Mount) sameAs(o Mount) bool { return m.said() == o.said() }

func (m Mount) said() Mount {
	m.ID, m.External, m.Editable, m.Text, m.NoSize = "", false, false, "", false
	m.Mode = sameMode(m.Mode)
	return m
}

func (m Mount) trimmed() Mount {
	m.Source, m.Target, m.Mode, m.SubFolder = strings.TrimSpace(m.Source), strings.TrimSpace(m.Target), strings.TrimSpace(m.Mode), strings.TrimSpace(m.SubFolder)
	return m
}

// --- Reading -----------------------------------------------------------------

// The keys of a service that hold mounts, in the order they are listed.
var mountKeys = []string{"volumes", "tmpfs"}

// mountEntry is a mount and where it comes from.
type mountEntry struct {
	Mount
	node *yaml.Node // an alias when the file has one there
}

func (e *mountEntry) inTmpfs() bool { return strings.HasPrefix(e.ID, "tmpfs/") }

// mountEntries reads the mounts under one key of a service, aliases and merged
// keys included.
func mountEntries(def *yaml.Node, key string) []mountEntry {
	list, read := resolve(valueOf(def, key)), readVolume
	if key == "tmpfs" {
		read = readTmpfs
	}
	var out []mountEntry
	for i, n := range mountNodes(list, key) {
		m := read(resolve(n))
		m.ID = key + "/" + strconv.Itoa(i)
		if !m.Editable {
			m.Text = oneLine(n)
		}
		out = append(out, mountEntry{Mount: m, node: n})
	}
	return out
}

func mountNodes(list *yaml.Node, key string) []*yaml.Node {
	switch {
	case list == nil:
		return nil
	case list.Kind == yaml.SequenceNode:
		return list.Content
	case key == "tmpfs" && list.Kind == yaml.ScalarNode && list.ShortTag() != "!!null": // a single one
		return []*yaml.Node{list}
	}
	return nil
}

func readMounts(def *yaml.Node) []Mount {
	out := []Mount{}
	for _, key := range mountKeys {
		for _, e := range mountEntries(def, key) {
			out = append(out, e.Mount)
		}
	}
	return out
}

func readVolume(n *yaml.Node) Mount {
	switch {
	case n.Kind == yaml.ScalarNode && n.ShortTag() == "!!str":
		return readShort(n.Value)
	case n.Kind == yaml.MappingNode:
		return readLong(n)
	}
	return Mount{Type: MountOther}
}

// readShort reads "source:target:options", as Compose does.
func readShort(s string) Mount {
	v, err := format.ParseVolume(s)
	m := Mount{Type: v.Type, Source: v.Source, Target: v.Target, ReadOnly: v.ReadOnly, LaterDisks: v.Bind != nil && v.Bind.Propagation == followsDisks}
	// Compose looks at the value of a variable to tell a folder from a volume.
	if err != nil || strings.HasPrefix(v.Source, "$") {
		m.Type = MountOther
	}
	options, ok := strings.CutPrefix(s, m.paths())
	m.Editable = m.check() == nil && ok && slices.Contains(shortOptions, options)
	return m
}

// readLong reads the syntax with one key for each option.
func readLong(n *yaml.Node) Mount {
	value := func(key string) *yaml.Node {
		if v := resolve(valueOf(n, key)); v != nil && v.Kind == yaml.ScalarNode {
			return v
		}
		return &yaml.Node{}
	}
	m := Mount{Type: value("type").Value, Source: value("source").Value, Target: value("target").Value}
	if ro := value("read_only"); ro.ShortTag() == "!!bool" {
		m.ReadOnly = strings.EqualFold(ro.Value, "true")
	}
	switch m.Type {
	case types.VolumeTypeVolume, types.VolumeTypeBind, types.VolumeTypeTmpfs:
	default:
		m.Type = MountOther
	}
	laterDisks, subFolder := m.readParts(n)
	if m.Type == MountMemory {
		understood := m.readMemory(valueOf(n, "tmpfs"))
		m.Editable = understood && m.understoodMemory()
	} else {
		m.Editable = m == m.trimmed() && m.check() == nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		v := resolve(n.Content[i+1])
		switch n.Content[i].Value {
		case "type", "source", "target":
			m.Editable = m.Editable && v.Kind == yaml.ScalarNode
		case "read_only":
			m.Editable = m.Editable && v.Kind == yaml.ScalarNode && v.ShortTag() == "!!bool"
		case "tmpfs": // readMemory told
			m.Editable = m.Editable && m.Type == MountMemory
		case "bind":
			m.Editable = m.Editable && laterDisks
		case "volume":
			m.Editable = m.Editable && subFolder
		default:
			m.Editable = false
		}
	}
	return m
}

// oneLine writes an entry as the file does, on one line and without comments.
func oneLine(n *yaml.Node) string {
	if n = resolve(n); n.Kind == yaml.ScalarNode {
		return n.Value
	}
	var flat func(n *yaml.Node) *yaml.Node
	flat = func(n *yaml.Node) *yaml.Node {
		c := *n
		c.HeadComment, c.LineComment, c.FootComment, c.Anchor, c.Content = "", "", "", "", nil
		if n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode {
			c.Style |= yaml.FlowStyle
		}
		for _, x := range n.Content {
			c.Content = append(c.Content, flat(x))
		}
		return &c
	}
	out, err := encodeYAML(flat(n))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// --- Checking and writing ----------------------------------------------------

var (
	volumeNameRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	variable     = regexp.MustCompile(`\$\{[^{}]*\}`)
)

// cutVariables removes every ${...}, which may hold what a path may not.
func cutVariables(s string) string {
	for variable.MatchString(s) {
		s = variable.ReplaceAllString(s, "")
	}
	return s
}

// check says what is wrong with a mount that the editor writes; Field is the one
// of the mount.
func (m Mount) check() *FieldError {
	refuse := func(field, msg string, args ...any) *FieldError {
		return &FieldError{Field: field, Message: "mounts: " + fmt.Sprintf(msg, args...)}
	}
	if m.Type != MountVolume && m.Type != MountBind && m.Type != MountMemory {
		return refuse("type", "unknown type %q (volume, bind or tmpfs)", m.Type)
	}
	if !strings.HasPrefix(m.Target, "/") || strings.ContainsAny(cutVariables(m.Target), ": \t\r\n") {
		return refuse("target", "the container path %q must be absolute (/data), without ':' or spaces", m.Target)
	}
	switch {
	case m.Type == MountMemory:
		if err := m.checkMemory(refuse); err != nil {
			return err
		}
		return m.checkParts()
	case m.Size != 0:
		return refuse("size", "only a folder kept in memory has a size")
	case m.Mode != "":
		return refuse("mode", "only a folder kept in memory has permissions")
	}
	if strings.ContainsAny(m.Source, "\r\n") || strings.Contains(cutVariables(m.Source), ":") {
		return refuse("source", "the source %q cannot contain ':'", m.Source)
	}
	switch {
	case m.Type == MountBind:
		if m.Source != "." && !slices.ContainsFunc([]string{"/", "./", "../", "$"}, func(p string) bool { return strings.HasPrefix(m.Source, p) }) {
			return refuse("source", "the host path %q must be absolute (/srv/…) or relative to the stack (./data)", m.Source)
		}
	case m.Source == "":
		if m.ReadOnly {
			return refuse("read_only", "an anonymous volume cannot be read-only")
		}
	case !volumeNameRE.MatchString(m.Source):
		return refuse("source", "invalid volume name %q", m.Source)
	}
	return m.checkParts()
}

// short writes a mount in the short syntax, which may not say all of it:
// fitsShort tells.
func (m Mount) short() string {
	var options []string
	if m.ReadOnly {
		options = append(options, "ro")
	}
	if m.LaterDisks {
		options = append(options, followsDisks)
	}
	if len(options) == 0 {
		return m.paths()
	}
	return m.paths() + ":" + strings.Join(options, ",")
}

// paths is the short syntax without its options.
func (m Mount) paths() string {
	if m.Source == "" {
		return m.Target
	}
	return m.Source + ":" + m.Target
}

func (m Mount) fitsShort() bool {
	read := readShort(m.short())
	return read.Editable && read.sameAs(m)
}

// write gives the node of a mount that is new (was is nil) or that changed: in the
// syntax it had, or the long one when the short one is not enough.
func (m Mount) write(was *mountEntry) *yaml.Node {
	if was != nil && m.Type == MountMemory && was.inTmpfs() {
		return m.writeTmpfs(was)
	}
	node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	var from Mount
	if was != nil {
		node, from = clone(resolve(was.node)), was.Mount
		// The comments of an alias are its own.
		node.HeadComment, node.LineComment, node.FootComment = was.node.HeadComment, was.node.LineComment, was.node.FootComment
	}
	if (was == nil || node.Kind == yaml.ScalarNode) && m.fitsShort() {
		s := m.short()
		style := node.Style & (yaml.DoubleQuotedStyle | yaml.SingleQuotedStyle)
		if style == 0 {
			style = quoteIfNeeded(s)
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Value: s, Style: style, HeadComment: node.HeadComment, LineComment: node.LineComment, FootComment: node.FootComment}
	}
	if node.Kind == yaml.ScalarNode {
		head, line, foot := node.HeadComment, node.LineComment, node.FootComment
		node, from = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", HeadComment: head, FootComment: foot}, Mount{}
		m.changeLong(node, from)
		node.Content[1].LineComment = line
		return node
	}
	m.changeLong(node, from)
	return node
}

// changeLong writes in the long syntax what differs from the mount it had.
func (m Mount) changeLong(node *yaml.Node, from Mount) {
	set := func(key, value, old string) {
		switch value {
		case old:
		case "":
			mapDelete(node, key)
		default:
			text := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
			if was := mapGet(node, key); was != nil && was.Kind == yaml.ScalarNode {
				text.Style = was.Style & (yaml.DoubleQuotedStyle | yaml.SingleQuotedStyle)
			}
			mapSet(node, key, text)
		}
	}
	set("type", m.Type, from.Type)
	set("source", m.Source, from.Source)
	set("target", m.Target, from.Target)
	if m.ReadOnly && !from.ReadOnly {
		mapSet(node, "read_only", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
	} else if !m.ReadOnly && from.ReadOnly {
		mapDelete(node, "read_only")
	}
	m.changeMemory(node, from)
	m.changeParts(node, from)
}

// editMounts gives a service the mounts of an edit. The entries it already has keep their order, and their node
// when they were not changed; the new ones come last.
func editMounts(doc, services, def *yaml.Node, sent []Mount) error {
	entries := map[string]*mountEntry{}
	for _, key := range mountKeys {
		for _, e := range mountEntries(def, key) {
			entries[e.ID] = &e
		}
	}
	result := map[string]*yaml.Node{} // by ID, of those that stay
	given := map[string]bool{}
	var added []*yaml.Node
	var volumes []Mount // to declare
	for i, m := range sent {
		at := "mounts." + strconv.Itoa(i)
		var was *mountEntry
		if m.ID != "" {
			if was = entries[m.ID]; was == nil {
				return &FieldError{Field: at, Message: "mounts: the file has no such mount"}
			}
			if given[m.ID] {
				return &FieldError{Field: at, Message: "mounts: the same mount is given twice"}
			}
			given[m.ID] = true
			if m.sameAs(was.Mount) {
				result[m.ID] = was.node
				continue
			}
			if !was.Editable {
				return &FieldError{Field: at, Message: fmt.Sprintf("mounts: %q can only be changed in compose.yaml", was.Text)}
			}
		}
		m = m.trimmed()
		if err := m.check(); err != nil {
			err.Field = at + "." + err.Field
			return err
		}
		if m.Type == MountVolume && m.Source != "" {
			volumes = append(volumes, m)
		}
		if was == nil || was.inTmpfs() && m.Type != MountMemory { // no longer for that key
			added = append(added, m.write(was))
		} else {
			result[m.ID] = m.write(was)
		}
	}

	for _, key := range mountKeys {
		var items []*yaml.Node
		differs := key == "volumes" && len(added) > 0
		for _, e := range mountEntries(def, key) {
			node := result[e.ID]
			differs = differs || node != e.node
			if node != nil {
				items = append(items, node)
			}
		}
		if key == "volumes" {
			items = append(items, added...)
		}
		if differs {
			setMounts(services, def, key, items)
		}
	}
	for _, m := range volumes {
		declareVolume(doc, m)
	}
	return expandLostAliases(doc)
}

// setMounts gives a service its own list under a key. The other services keep
// what they had, even if they had it from this one.
func setMounts(services, def *yaml.Node, key string, items []*yaml.Node) {
	type holder struct{ def, value *yaml.Node }
	var others []holder
	for i := 1; i < len(services.Content); i += 2 {
		if other := services.Content[i]; other != def {
			others = append(others, holder{other, valueOf(other, key)})
		}
	}

	was := resolve(valueOf(def, key))
	list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	if was != nil && was.Kind == yaml.SequenceNode {
		list.Tag, list.Anchor = was.Tag, was.Anchor
		if len(was.Content) > 0 {
			list.Style = was.Style
		}
	}
	if mapGet(def, key) != was { // the list is written elsewhere, and stays there
		list.Anchor = ""
		for i, n := range items {
			items[i] = clone(n)
		}
	}
	list.Content = items
	switch {
	case len(items) == 1 && was != nil && was.Kind == yaml.ScalarNode && was.ShortTag() != "!!null": // it was a single text
		mapSet(def, key, items[0])
	case len(items) > 0:
		mapSet(def, key, list)
	case valueOf(mapGet(def, "<<"), key) != nil: // it would come back
		list.Style = yaml.FlowStyle
		mapSet(def, key, list)
	default:
		mapDelete(def, key)
	}

	for _, o := range others {
		if valueOf(o.def, key) == o.value {
			continue
		}
		makeMapping(o.def)
		if o.value == nil {
			mapSet(o.def, key, &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle})
		} else {
			mapSet(o.def, key, clone(o.value))
		}
	}
}

// declareVolume declares a named volume at the top level, if it is not.
func declareVolume(doc *yaml.Node, m Mount) {
	if valueOf(mapGet(doc.Content[0], "volumes"), m.Source) != nil {
		return
	}
	decl := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle}
	if m.External {
		decl.Content = []*yaml.Node{{Kind: yaml.ScalarNode, Value: "external"}, {Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"}}
	}
	top := volumesToChange(doc)
	top.Content = append(top.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: m.Source}, decl)
}

// volumesToChange gives the top level its own list of volumes, to add one to.
func volumesToChange(doc *yaml.Node) *yaml.Node {
	top := mapGet(doc.Content[0], "volumes")
	switch r := resolve(top); {
	case r == nil || r.Kind != yaml.MappingNode:
		top = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mapSet(doc.Content[0], "volumes", top)
	case top != r:
		top = clone(r)
		mapSet(doc.Content[0], "volumes", top)
	case len(top.Content) == 0:
		top.Style = 0
	}
	return top
}

// --- Aliases and merged keys -------------------------------------------------

// resolve follows an alias to what it stands for.
func resolve(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

// valueOf is what a mapping has under a key, of its own or merged ("<<").
func valueOf(m *yaml.Node, key string) *yaml.Node {
	seen := map[*yaml.Node]bool{}
	var find func(m *yaml.Node) *yaml.Node
	find = func(m *yaml.Node) *yaml.Node {
		if m = resolve(m); m == nil || seen[m] {
			return nil
		}
		seen[m] = true
		if m.Kind == yaml.SequenceNode { // of merged mappings: the first one wins
			for _, x := range m.Content {
				if v := find(x); v != nil {
					return v
				}
			}
			return nil
		}
		if m.Kind != yaml.MappingNode {
			return nil
		}
		if v := mapGet(m, key); v != nil {
			return v
		}
		return find(mapGet(m, "<<"))
	}
	return find(m)
}

// makeMapping makes a mapping one that can get keys of its own: an alias becomes a
// mapping that merges what it stood for.
func makeMapping(n *yaml.Node) {
	switch {
	case n.Kind == yaml.MappingNode:
	case resolve(n).Kind == yaml.MappingNode:
		alias := *n
		alias.HeadComment, alias.LineComment, alias.FootComment = "", "", ""
		*n = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", HeadComment: n.HeadComment, FootComment: n.FootComment,
			Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!merge", Value: "<<"}, &alias}}
	default:
		*n = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}
}

// clone copies a node, without the anchors: each has one place.
func clone(n *yaml.Node) *yaml.Node {
	c := *n
	c.Anchor, c.Content = "", nil
	for _, x := range n.Content {
		c.Content = append(c.Content, clone(x))
	}
	return &c
}

// maxExpanded bounds what expandLostAliases writes: aliases of aliases grow fast,
// and one can stand for a list that holds it.
const maxExpanded = 20000

// expandLostAliases writes out the aliases to what is no longer in the document.
func expandLostAliases(doc *yaml.Node) error {
	there := map[*yaml.Node]bool{}
	var mark func(n *yaml.Node)
	mark = func(n *yaml.Node) {
		there[n] = true
		for _, x := range n.Content {
			mark(x)
		}
	}
	mark(doc)
	left := maxExpanded
	var size func(n *yaml.Node) int
	size = func(n *yaml.Node) int {
		s := 1
		for _, x := range n.Content {
			s += size(x)
		}
		return s
	}
	var expand func(n *yaml.Node) error
	expand = func(n *yaml.Node) error {
		for n.Kind == yaml.AliasNode && !there[n.Alias] {
			if left -= size(n.Alias); left < 0 {
				return errors.New("mounts: the aliases of this file (*name) stand for too much: edit it in compose.yaml")
			}
			c := clone(n.Alias)
			c.HeadComment, c.LineComment, c.FootComment = n.HeadComment, n.LineComment, n.FootComment
			*n = *c
		}
		for _, x := range n.Content {
			if err := expand(x); err != nil {
				return err
			}
		}
		return nil
	}
	return expand(doc)
}
