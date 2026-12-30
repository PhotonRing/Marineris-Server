package livelogs

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const escape = '\x1b'

// tabStop is how far apart a terminal has them.
const tabStop = 8

// mostHeld is how much of an escape sequence, in characters, waits for its end in the
// next piece of a line. A longer one has none.
const mostHeld = 4 << 10

// shown is what a container wrote, as text to show: valid UTF-8, without any
// escape sequence, control character, or character that changes the direction of
// the text. Spaces take the place of a tab. Colours and bold are given apart
// (colours.go): the text itself holds none.
//
// What a container writes is hostile: this decides what reaches a browser, which
// shows it as text all the same.
func shown(raw []byte) (string, []Style) {
	var line cleaner
	text := line.adds(raw, false)
	return text, line.paint.styles
}

// cleaner is shown for a line that comes in pieces, whatever its length.
type cleaner struct {
	paint  painter
	column int
	// held is the end of the last piece, when only the next one tells what it is: the
	// beginning of a character or of an escape sequence.
	held []byte
}

// adds gives the text of the next piece. goesOn: it is not the last one.
func (c *cleaner) adds(raw []byte, goesOn bool) string {
	if len(c.held) == 0 && len(raw) > 0 && isPlain(raw) { // most lines, and much faster
		c.column += len(raw)
		c.paint.adds(len(raw))
		return string(raw)
	}
	raw = append(c.held, raw...)
	c.held = nil
	if goesOn {
		whole := len(raw) - cutRune(raw)
		raw, c.held = raw[:whole], slices.Clone(raw[whole:])
	}
	in := []rune(strings.ToValidUTF8(string(raw), string(utf8.RuneError)))
	var out strings.Builder
	for i := 0; i < len(in); {
		if n, open := sequence(in[i:]); n > 0 {
			if goesOn && open && len(in)-i < mostHeld {
				c.held = append([]byte(string(in[i:])), c.held...)
				break
			}
			c.paint.reads(in[i : i+n])
			i += n
			continue
		}
		switch r := in[i]; {
		case r == '\t':
			n := tabStop - c.column%tabStop
			out.WriteString(strings.Repeat(" ", n))
			c.column += n
			c.paint.adds(n)
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r), r == '\u2028', r == '\u2029':
		default:
			out.WriteRune(r)
			c.column++
			c.paint.adds(utf16.RuneLen(r))
		}
		i++
	}
	return out.String()
}

// isPlain tells whether there is nothing but the visible characters of ASCII.
func isPlain(raw []byte) bool {
	for _, b := range raw {
		if b < ' ' || b > '~' {
			return false
		}
	}
	return true
}

// cutRune is how many bytes at the end begin a character that is not all there.
func cutRune(raw []byte) int {
	for n := 1; n < utf8.UTFMax && n <= len(raw); n++ {
		if last := raw[len(raw)-n:]; utf8.RuneStart(last[0]) {
			if utf8.FullRune(last) {
				return 0
			}
			return n
		}
	}
	return 0
}

// sequence is the length of the escape sequence that in begins with, 0 without
// one. Of one that has no end, only the beginning counts when it would hide the
// rest of the line. open: more text could change the answer.
func sequence(in []rune) (length int, open bool) {
	kind, begin := rune(0), 0
	switch {
	case in[0] == escape && len(in) == 1:
		return 1, true
	case in[0] == escape:
		kind, begin = in[1], 2
	case in[0] >= 0x80 && in[0] < 0xa0: // the same in one character
		kind, begin = in[0]-0x40, 1
	default:
		return 0, false
	}
	switch {
	case kind == '[': // parameters, then a letter or a sign
		n := begin
		for n < len(in) && in[n] >= 0x20 && in[n] < 0x40 {
			n++
		}
		if n < len(in) && in[n] >= 0x40 && in[n] < 0x7f {
			return n + 1, false
		}
		return n, n == len(in)
	case strings.ContainsRune("]PX^_", kind): // a text, up to its end
		n := begin
		for n < len(in) && !unicode.IsControl(in[n]) { // so that no character is looked at twice
			n++
		}
		switch {
		case n < len(in) && (in[n] == '\a' || in[n] == 0x9c):
			return n + 1, false
		case n+1 < len(in) && in[n] == escape && in[n+1] == '\\':
			return n + 2, false
		}
		return begin, n == len(in) || n+1 == len(in) && in[n] == escape
	case begin == 1: // another control character
		return 1, false
	}
	// Signs, then one character.
	n := 1
	for n < len(in) && in[n] >= 0x20 && in[n] < 0x30 {
		n++
	}
	if n < len(in) && in[n] >= 0x30 && in[n] < 0x7f {
		return n + 1, false
	}
	return n, n == len(in)
}
