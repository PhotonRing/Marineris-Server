package livelogs

import (
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const escape = '\x1b'

// tabStop is how far apart a terminal has them.
const tabStop = 8

// shown is what a container wrote, as text to show: valid UTF-8, without any
// escape sequence, control character, or character that changes the direction of
// the text. Spaces take the place of a tab. Colours and bold are given apart
// (colours.go): the text itself holds none.
//
// What a container writes is hostile: this decides what reaches a browser, which
// shows it as text all the same.
func shown(raw []byte) (string, []Style) {
	in := []rune(strings.ToValidUTF8(string(raw), string(utf8.RuneError)))
	var out strings.Builder
	var paint painter
	column := 0
	for i := 0; i < len(in); {
		if n := sequence(in[i:]); n > 0 {
			paint.reads(in[i : i+n])
			i += n
			continue
		}
		switch r := in[i]; {
		case r == '\t':
			n := tabStop - column%tabStop
			out.WriteString(strings.Repeat(" ", n))
			column += n
			paint.adds(n)
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r), r == '\u2028', r == '\u2029':
		default:
			out.WriteRune(r)
			column++
			paint.adds(utf16.RuneLen(r))
		}
		i++
	}
	return out.String(), paint.styles
}

// sequence is the length of the escape sequence that in begins with, 0 without
// one. Of one that has no end, only the beginning counts when it would hide the
// rest of the line.
func sequence(in []rune) int {
	kind, begin := rune(0), 0
	switch {
	case in[0] == escape && len(in) == 1:
		return 1
	case in[0] == escape:
		kind, begin = in[1], 2
	case in[0] >= 0x80 && in[0] < 0xa0: // the same in one character
		kind, begin = in[0]-0x40, 1
	default:
		return 0
	}
	switch {
	case kind == '[': // parameters, then a letter or a sign
		n := begin
		for n < len(in) && in[n] >= 0x20 && in[n] < 0x40 {
			n++
		}
		if n < len(in) && in[n] >= 0x40 && in[n] < 0x7f {
			n++
		}
		return n
	case strings.ContainsRune("]PX^_", kind): // a text, up to its end
		n := begin
		for n < len(in) && !unicode.IsControl(in[n]) { // so that no character is looked at twice
			n++
		}
		switch {
		case n < len(in) && (in[n] == '\a' || in[n] == 0x9c):
			return n + 1
		case n+1 < len(in) && in[n] == escape && in[n+1] == '\\':
			return n + 2
		}
		return begin
	case begin == 1: // another control character
		return 1
	}
	// Signs, then one character.
	n := 1
	for n < len(in) && in[n] >= 0x20 && in[n] < 0x30 {
		n++
	}
	if n < len(in) && in[n] >= 0x30 && in[n] < 0x7f {
		n++
	}
	return n
}
