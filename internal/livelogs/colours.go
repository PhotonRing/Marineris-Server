package livelogs

import (
	"strconv"
	"strings"
)

// Style is a part of a line that the container wrote in colour, in bold or both.
type Style struct {
	// From and To are places in the text, as a browser counts them (UTF-16).
	From int `json:"from"`
	To   int `json:"to"`
	// Color is one of colors, or "" for that of the text.
	Color string `json:"color,omitempty"`
	Bold  bool   `json:"bold,omitempty"`
}

// colors are the 16 basic ones, in the order of their numbers.
var colors = [...]string{
	"black", "red", "green", "yellow", "blue", "magenta", "cyan", "white",
	"bright-black", "bright-red", "bright-green", "bright-yellow", "bright-blue", "bright-magenta", "bright-cyan", "bright-white",
}

// mostStyles is how many parts of a line may have a style: what follows has none, so
// that a line made for it does not weigh on the browser.
const mostStyles = 100

// painter gives the styles of a line. Each line has its own: a colour that nothing
// ends stops with the line, whatever comes next and from whichever container. A line
// thus always looks the same, wherever a view begins.
type painter struct {
	styles []Style
	now    Style // From and To are not used
	at     int
}

// adds is called when the text gains n places.
func (p *painter) adds(n int) {
	from := p.at
	p.at += n
	if p.now.Color == "" && !p.now.Bold {
		return
	}
	if last := len(p.styles) - 1; last >= 0 && p.styles[last].To == from && p.styles[last].Color == p.now.Color && p.styles[last].Bold == p.now.Bold {
		p.styles[last].To = p.at
		return
	}
	if len(p.styles) < mostStyles {
		p.styles = append(p.styles, Style{From: from, To: p.at, Color: p.now.Color, Bold: p.now.Bold})
	}
}

// reads takes an escape sequence (see sequence). Only colour, bold and what ends
// them are understood.
func (p *painter) reads(sequence []rune) {
	text, ok := strings.CutPrefix(string(sequence), "\x1b[")
	if !ok {
		text, ok = strings.CutPrefix(string(sequence), "\u009b")
	}
	text, end := strings.CutSuffix(text, "m")
	if !ok || !end || strings.Trim(text, "0123456789;:") != "" {
		return
	}
	codes := strings.Split(text, ";")
	for i := 0; i < len(codes); i++ {
		// "38:5:1" is one code, with all it needs.
		code, own, whole := strings.Cut(codes[i], ":")
		switch n := number(code); {
		case n == 38, n == 48, n == 58: // the text, what is behind it, its underline
			with := strings.Split(own, ":")
			if !whole {
				with = codes[i+1:]
				i += used(with)
			}
			if n == 38 {
				p.now.Color = basic(with)
			}
		case whole: // "4:3", a kind of underline
		case n == 0:
			p.now = Style{}
		case n == 1:
			p.now.Bold = true
		case n == 22:
			p.now.Bold = false
		case n >= 30 && n < 38:
			p.now.Color = colors[n-30]
		case n == 39:
			p.now.Color = ""
		case n >= 90 && n < 98:
			p.now.Color = colors[8+n-90]
		}
	}
}

// used is how many codes a colour takes: 5 and its number, or 2 and three parts.
func used(with []string) int {
	n := 0
	if len(with) > 0 {
		switch with[0] {
		case "5":
			n = 2
		case "2":
			n = 4
		}
	}
	return min(n, len(with))
}

// basic is the name of a colour given as "5" and its number, "" when it is not one of
// the basic ones.
func basic(with []string) string {
	if len(with) < 2 || with[0] != "5" {
		return ""
	}
	if n := number(with[1]); n >= 0 && n < len(colors) {
		return colors[n]
	}
	return ""
}

// number reads a code: none is 0, as in a terminal, and one too long is no code.
func number(code string) int {
	if code == "" {
		return 0
	}
	n, err := strconv.Atoi(code)
	if err != nil {
		return -1
	}
	return n
}
