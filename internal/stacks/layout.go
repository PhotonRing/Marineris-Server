package stacks

import (
	"bytes"
	"regexp"
	"slices"
	"strings"

	"github.com/pmezard/go-difflib/difflib"
	"gopkg.in/yaml.v3"
)

// maxLaidOut is the number of lines above which a file is laid out by the
// library: comparing takes the square of it.
const maxLaidOut = 5000

// render writes a document that was read from original, then changed. The lines
// of what did not change are those of original: the YAML library alone would lose
// blank lines and indent everything its own way.
func render(doc *yaml.Node, original []byte) ([]byte, error) {
	next, err := encodeYAML(doc)
	if err != nil {
		return nil, err
	}
	var before yaml.Node
	if err := yaml.Unmarshal(original, &before); err != nil {
		return nil, err
	}
	base, err := encodeYAML(&before)
	if err != nil {
		return nil, err
	}
	if bytes.Equal(base, next) {
		return original, nil
	}
	if bytes.Count(original, []byte("\n")) <= maxLaidOut {
		out := []byte(keepLayout(string(original), string(base), string(next)))
		if sayTheSame(out, next) { // else lines were put together wrongly
			return out, nil
		}
	}
	return []byte(endsAs(string(next), string(original))), nil
}

// endsAs gives a text of the library the line ends of another one.
func endsAs(s, original string) string {
	if !strings.HasSuffix(original, "\n") {
		s = strings.TrimSuffix(s, "\n")
	}
	if strings.Contains(original, "\r\n") {
		s = strings.ReplaceAll(s, "\n", "\r\n")
	}
	return s
}

// sayTheSame reports whether two files hold the same document, comments included;
// where the comments are and how values are quoted do not count.
func sayTheSame(a, b []byte) bool {
	var x, y yaml.Node
	return yaml.Unmarshal(a, &x) == nil && yaml.Unmarshal(b, &y) == nil &&
		sameNodes(&x, &y) && slices.Equal(commentsOf(&x), commentsOf(&y))
}

// sayingNull returns a document whose empty values are written "null" where the
// library would write '', an empty text: in flow style, and as keys.
func sayingNull(n *yaml.Node, flow bool) *yaml.Node {
	c := *n
	if flow && n.Kind == yaml.ScalarNode && n.Value == "" && n.Tag == "!!null" {
		c.Value = "null"
	}
	flow = flow || n.Style&yaml.FlowStyle != 0
	c.Content = make([]*yaml.Node, len(n.Content))
	for i, x := range n.Content {
		c.Content[i] = sayingNull(x, flow || n.Kind == yaml.MappingNode && i%2 == 0)
	}
	return &c
}

func encodeYAML(n *yaml.Node) ([]byte, error) {
	n = sayingNull(n, false)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(n); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// textLine is a line that says something, with the blank ones above it.
type textLine struct {
	blank string // with their line ends
	text  string
}

func textLines(s string) (lines []textLine, end string) {
	blank := ""
	for line := range strings.Lines(s) {
		if strings.TrimSpace(line) == "" {
			blank += line
			continue
		}
		lines = append(lines, textLine{blank: blank, text: strings.TrimSuffix(line, "\n")})
		blank = ""
	}
	return lines, blank
}

func (l textLine) indent() int { return len(l.text) - len(strings.TrimLeft(l.text, " ")) }

// item tells the lines of a list from the others: files indent them in two ways.
func (l textLine) item() bool {
	t := strings.TrimSpace(l.text)
	return t == "-" || strings.HasPrefix(t, "- ")
}

var beforeComment = regexp.MustCompile(`\s+#`)

// part is a piece of the original file, and the lines of base that say the same.
type part struct {
	loose    []textLine // above, that base does not have, such as "---"
	lines    []textLine
	from, to int // in base
}

// keepLayout applies to original the difference between base and next, both
// written by the library: base says what original does.
func keepLayout(original, base, next string) string {
	cr := ""
	if strings.Contains(original, "\r\n") {
		cr = "\r"
	}
	lastEnd := ""
	if !strings.HasSuffix(original, "\n") {
		lastEnd = cr + "\n"
	}
	olds, end := textLines(original + lastEnd)
	bases, _ := textLines(base)
	nexts, _ := textLines(next)

	// Which lines of the original are those of base.
	same := func(lines []textLine) (out []string) {
		for _, l := range lines {
			out = append(out, beforeComment.ReplaceAllString(strings.TrimSpace(l.text), " #"))
		}
		return out
	}
	var parts []part
	var loose []textLine
	for _, op := range opCodes(same(olds), same(bases)) {
		switch {
		case op.Tag == 'e':
			for i := range op.I2 - op.I1 {
				parts = append(parts, part{loose: loose, lines: olds[op.I1+i : op.I1+i+1], from: op.J1 + i, to: op.J1 + i + 1})
				loose = nil
			}
		case op.J1 == op.J2:
			loose = append(loose, olds[op.I1:op.I2]...)
		default:
			parts = append(parts, part{loose: loose, lines: olds[op.I1:op.I2], from: op.J1, to: op.J2})
			loose = nil
		}
	}

	exact := func(lines []textLine) (out []string) {
		for _, l := range lines {
			out = append(out, l.text)
		}
		return out
	}
	ops := opCodes(exact(bases), exact(nexts))
	kept := make([]bool, len(bases))
	for _, op := range ops {
		if op.Tag == 'e' {
			for j := op.I1; j < op.I2; j++ {
				kept[j] = true
			}
		}
	}
	partOf := make([]*part, len(bases))
	for i := range parts {
		for j := parts[i].from; j < parts[i].to; j++ {
			partOf[j] = &parts[i]
		}
	}
	whole := func(p *part) bool { return !slices.Contains(kept[p.from:p.to], false) }

	var out strings.Builder
	write := func(l textLine) { out.WriteString(l.blank + l.text + "\n") }
	for _, op := range ops {
		if op.Tag == 'e' {
			for j := op.I1; j < op.I2; j++ {
				p := partOf[j]
				switch {
				case p == nil: // the original says it elsewhere
				case !whole(p):
					write(nexts[op.J1+j-op.I1])
				case j == p.from:
					for _, l := range slices.Concat(p.loose, p.lines) {
						write(l)
					}
				}
			}
			continue
		}
		written := nexts[op.J1:op.J2]
		head, shift := 0, 0 // of the line that the next ones are under
		for i, l := range written {
			if i == 0 || l.indent() <= head {
				head, shift = l.indent(), shiftAt(partOf, bases, op.I1, l)
			}
			if i == 0 {
				l.blank = ""
				if op.Tag == 'r' && partOf[op.I1] != nil {
					l.blank = partOf[op.I1].lines[0].blank
				}
			}
			l.text = strings.Repeat(" ", max(l.indent()+shift, 0)) + strings.TrimLeft(l.text, " ") + cr
			write(l)
		}
	}
	for _, l := range loose {
		write(l)
	}
	return strings.TrimSuffix(out.String()+end, lastEnd)
}

// shiftAt is how much further than the library the original indents a line to
// put at a place of base: as the closest line of its kind and depth, or else as
// the one it is under.
func shiftAt(partOf []*part, bases []textLine, at int, l textLine) int {
	shift := func(j int) (int, bool) {
		if j < 0 || j >= len(bases) || partOf[j] == nil || partOf[j].from != j {
			return 0, false
		}
		return partOf[j].lines[0].indent() - bases[j].indent(), true
	}
	for d := range len(bases) + 1 {
		for _, j := range []int{at - 1 - d, at + d} {
			if s, ok := shift(j); ok && bases[j].indent() == l.indent() && bases[j].item() == l.item() {
				return s
			}
		}
	}
	for j := at - 1; j >= 0; j-- {
		if s, ok := shift(j); ok && bases[j].indent() < l.indent() {
			return s
		}
	}
	return 0
}

// opCodes is what turns a into b. What they start and end with in common, nearly
// everything here, is set apart: the library is slow on long files.
func opCodes(a, b []string) []difflib.OpCode {
	n := min(len(a), len(b))
	start := 0
	for start < n && a[start] == b[start] {
		start++
	}
	end := 0
	for end < n-start && a[len(a)-1-end] == b[len(b)-1-end] {
		end++
	}
	var out []difflib.OpCode
	if start > 0 {
		out = append(out, difflib.OpCode{Tag: 'e', I2: start, J2: start})
	}
	for _, op := range difflib.NewMatcher(a[start:len(a)-end], b[start:len(b)-end]).GetOpCodes() {
		op.I1, op.I2, op.J1, op.J2 = op.I1+start, op.I2+start, op.J1+start, op.J2+start
		out = append(out, op)
	}
	if end > 0 {
		out = append(out, difflib.OpCode{Tag: 'e', I1: len(a) - end, I2: len(a), J1: len(b) - end, J2: len(b)})
	}
	return out
}

func sameNodes(a, b *yaml.Node) bool {
	isNull := a.ShortTag() == "!!null" // however it is written
	if a.Kind != b.Kind || a.Value != b.Value && !isNull || a.Anchor != b.Anchor || a.ShortTag() != b.ShortTag() || len(a.Content) != len(b.Content) {
		return false
	}
	for i := range a.Content {
		if !sameNodes(a.Content[i], b.Content[i]) {
			return false
		}
	}
	return true
}

func commentsOf(n *yaml.Node) []string {
	var out []string
	var walk func(*yaml.Node)
	walk = func(n *yaml.Node) {
		for line := range strings.Lines(n.HeadComment + "\n" + n.LineComment + "\n" + n.FootComment) {
			if line = strings.TrimSpace(line); line != "" {
				out = append(out, line)
			}
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(n)
	slices.Sort(out)
	return out
}
