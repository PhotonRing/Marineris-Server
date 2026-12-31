package stacks

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"gopkg.in/yaml.v3"
)

// Folders kept in memory: the entries of type tmpfs of a service's volumes, and
// those of its tmpfs key. Both have a size and a mode; an entry of the tmpfs key
// with any other option is not one the editor changes.

const (
	megabyte = 1 << 20
	gigabyte = 1 << 30
)

var (
	modeRE = regexp.MustCompile(`^[0-7]{3,4}$`)
	// What Linux reads the same way as everyone: a leading zero would be octal.
	tmpfsSizeRE = regexp.MustCompile(`^(0|[1-9][0-9]*)([kmgKMG]?)$`)
	tmpfsModeRE = regexp.MustCompile(`^[0-7]{1,5}$`)
)

// checkMemory says what is wrong with a folder in memory that the editor writes.
func (m Mount) checkMemory(refuse func(field, msg string, args ...any) *FieldError) *FieldError {
	switch {
	case m.Source != "":
		return refuse("source", "a folder kept in memory has no source")
	case m.ReadOnly:
		return refuse("read_only", "a folder kept in memory cannot be read-only: it starts empty")
	case m.Size == 0:
		return refuse("size", "a folder kept in memory needs a size")
	case m.Size < 0 || m.Size%megabyte != 0:
		return refuse("size", "the size must be a whole number of MB or GB, above zero")
	case m.Mode != "" && (!modeRE.MatchString(m.Mode) || strings.Trim(m.Mode, "0") == ""):
		return refuse("mode", "the permissions %q must be 3 or 4 digits from 0 to 7, such as 1777 or 0700", m.Mode)
	}
	return nil
}

// understoodMemory reports whether the editor can write what it read of a folder
// in memory. One without a size can be edited: it gets one then.
func (m Mount) understoodMemory() bool {
	if m.NoSize {
		m.Size = megabyte
	}
	return m == m.trimmed() && m.check() == nil
}

// modeText writes permissions as the editor shows them; "" for none.
func modeText(mode int64) string {
	if mode == 0 {
		return ""
	}
	return fmt.Sprintf("%04o", mode)
}

// sameMode gives one text to all the ways of entering a mode: 700 is 0700.
func sameMode(mode string) string {
	if modeRE.MatchString(mode) {
		return fmt.Sprintf("%04s", mode)
	}
	return mode
}

func sizeText(size int64) string {
	if size%gigabyte == 0 {
		return strconv.FormatInt(size/gigabyte, 10) + "g"
	}
	return strconv.FormatInt(size/megabyte, 10) + "m"
}

// --- The long syntax ----------------------------------------------------------

// readMemory reads the tmpfs options of an entry in the long syntax (nil: none),
// and reports whether it understood them all.
func (m *Mount) readMemory(options *yaml.Node) bool {
	m.NoSize = true
	if options = resolve(options); options == nil {
		return true
	}
	if options.Kind != yaml.MappingNode {
		return false
	}
	understood := true
	for i := 0; i+1 < len(options.Content); i += 2 {
		v := resolve(options.Content[i+1])
		ok := v.Kind == yaml.ScalarNode
		switch options.Content[i].Value {
		case "size":
			var size int64
			size, ok = longSize(v)
			m.Size, m.NoSize = size, ok && size == 0 // Docker takes 0 as no size
		case "mode":
			var mode int64
			mode, ok = longMode(v)
			m.Mode = modeText(mode) // and 0 as no mode
		default:
			ok = false
		}
		understood = understood && ok
	}
	return understood
}

// longSize reads a size as Compose does: a number of bytes, or a text with a unit.
func longSize(n *yaml.Node) (int64, bool) {
	var size types.UnitBytes
	switch n.ShortTag() {
	case "!!int":
		var v int64
		if n.Decode(&v) != nil {
			return 0, false
		}
		size = types.UnitBytes(v)
	case "!!str":
		if size.DecodeMapstructure(n.Value) != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	return int64(size), size >= 0
}

// longMode reads permissions as Compose does: a number as YAML writes it (0700 and
// 448 are the same), or a text in octal.
func longMode(n *yaml.Node) (mode int64, ok bool) {
	var err error
	switch n.ShortTag() {
	case "!!int":
		err = n.Decode(&mode)
	case "!!str":
		mode, err = strconv.ParseInt(n.Value, 8, 64)
	default:
		return 0, false
	}
	if err != nil || mode < 0 || mode > 0o7777 {
		return 0, false
	}
	return mode, true
}

// changeMemory writes in the long syntax the size and the mode that differ from
// those the mount had.
func (m Mount) changeMemory(node *yaml.Node, from Mount) {
	if m.Type != MountMemory {
		mapDelete(node, "tmpfs")
		return
	}
	if m.Size == from.Size && sameMode(m.Mode) == sameMode(from.Mode) {
		return
	}
	options := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	if was := resolve(mapGet(node, "tmpfs")); was != nil {
		options = clone(was) // other entries may have the same ones
	}
	set := func(key, value, tag string) {
		n := &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value}
		if was := mapGet(options, key); was != nil && was.Kind == yaml.ScalarNode {
			if n.Style = was.Style & (yaml.DoubleQuotedStyle | yaml.SingleQuotedStyle); n.Style != 0 {
				n.Tag = "!!str"
			}
		}
		mapSet(options, key, n)
	}
	if m.Size != from.Size {
		set("size", sizeText(m.Size), "!!str")
	}
	if mode := sameMode(m.Mode); mode == "" {
		mapDelete(options, "mode")
	} else if mode != sameMode(from.Mode) {
		// The leading zero makes it octal, for Compose and for YAML.
		set("mode", "0"+strings.TrimLeft(mode, "0"), "!!int")
	}
	mapSet(node, "tmpfs", options)
}

// --- The tmpfs key ------------------------------------------------------------

// readTmpfs reads an entry of the tmpfs key: "target:options".
func readTmpfs(n *yaml.Node) Mount {
	if n.Kind != yaml.ScalarNode {
		return Mount{Type: MountOther}
	}
	target, options := cutTmpfs(n.Value)
	m := Mount{Type: MountMemory, Target: target, NoSize: true}
	understood, seen := true, map[string]bool{}
	for _, o := range options {
		key, value, _ := strings.Cut(o, "=")
		ok := !seen[key]
		seen[key] = true
		switch key {
		case "size":
			size, valid := tmpfsSize(value)
			m.Size, m.NoSize = size, valid && size == 0
			ok = ok && size > 0 // 0 is no limit at all, which the form cannot say
		case "mode":
			mode, err := strconv.ParseInt(value, 8, 64)
			valid := err == nil && tmpfsModeRE.MatchString(value) && mode > 0 && mode <= 0o7777
			if valid {
				m.Mode = modeText(mode)
			}
			ok = ok && valid
		case "ro":
			m.ReadOnly, ok = true, false
		default:
			ok = false
			if strings.Contains(o, "$") { // it may give one
				m.NoSize = false
			}
		}
		understood = understood && ok
	}
	m.Editable = understood && m.understoodMemory()
	return m
}

// cutTmpfs separates the path of an entry from its options. A variable may hold
// the ':' that does it (${DIR:-/run}).
func cutTmpfs(entry string) (target string, options []string) {
	hidden := variable.ReplaceAllStringFunc(entry, func(s string) string { return strings.Repeat("_", len(s)) })
	i := strings.Index(hidden, ":")
	if i < 0 {
		return entry, nil
	}
	return entry[:i], strings.Split(entry[i+1:], ",")
}

// tmpfsSize reads a size as Linux does.
func tmpfsSize(s string) (int64, bool) {
	part := tmpfsSizeRE.FindStringSubmatch(s)
	if part == nil {
		return 0, false
	}
	n, err := strconv.ParseInt(part[1], 10, 64)
	unit := map[string]int64{"": 1, "k": 1 << 10, "m": megabyte, "g": gigabyte}[strings.ToLower(part[2])]
	if err != nil || n > math.MaxInt64/unit {
		return 0, false
	}
	return n * unit, true
}

// writeTmpfs gives the node of an entry of the tmpfs key that changed; its options
// keep their order, and their text when they did not change.
func (m Mount) writeTmpfs(was *mountEntry) *yaml.Node {
	node := clone(resolve(was.node))
	node.HeadComment, node.LineComment, node.FootComment = was.node.HeadComment, was.node.LineComment, was.node.FootComment
	_, options := cutTmpfs(node.Value)
	set := func(key, value string) {
		i := slices.IndexFunc(options, func(o string) bool { return strings.HasPrefix(o, key+"=") })
		switch {
		case value == "" && i >= 0:
			options = slices.Delete(options, i, i+1)
		case value == "":
		case i < 0:
			options = append(options, key+"="+value)
		default:
			options[i] = key + "=" + value
		}
	}
	if m.Size != was.Size {
		set("size", sizeText(m.Size))
	}
	if mode := sameMode(m.Mode); mode != sameMode(was.Mode) {
		set("mode", mode)
	}
	node.Value = m.Target
	if len(options) > 0 {
		node.Value += ":" + strings.Join(options, ",")
	}
	if node.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) == 0 {
		node.Style = quoteIfNeeded(node.Value)
	}
	return node
}
