package livelogs

import (
	"slices"
	"strings"
	"testing"
)

func TestTheColoursOfALine(t *testing.T) {
	red := Style{From: 0, To: 3, Color: "red"}
	for raw, want := range map[string][]Style{
		"plain":                                  nil,
		"\x1b[31mred\x1b[0m, \x1b[1mbold\x1b[m.": {red, {From: 5, To: 9, Bold: true}},
		"\x1b[31mred\x1b[39m, \x1b[1mbold\x1b[22m.": {red, {From: 5, To: 9, Bold: true}},
		"\x1b[1;92mok\x1b[22mok":                    {{From: 0, To: 2, Color: "bright-green", Bold: true}, {From: 2, To: 4, Color: "bright-green"}},
		"\x1b[30ma\x1b[37mb\x1b[90mc\x1b[97md":      {{From: 0, To: 1, Color: "black"}, {From: 1, To: 2, Color: "white"}, {From: 2, To: 3, Color: "bright-black"}, {From: 3, To: 4, Color: "bright-white"}},
		"\u009b31mred":                              {red},
		"\x1b[;31mred":                              {red},
		// Until the end of the line, when nothing ends it.
		"\x1b[31mr\x1b[31me\x1b[4md": {red},
		// As a browser counts: this face is two, and a tab is its spaces.
		"\U0001f600\x1b[31m\U0001f600\x1b[0m\t\x1b[34mx": {{From: 2, To: 4, Color: "red"}, {From: 10, To: 11, Color: "blue"}},
		// The basic ones, among 256.
		"\x1b[38;5;1mred":  {red},
		"\x1b[38:5:1mred":  {red},
		"\x1b[38;5;12mred": {{From: 0, To: 3, Color: "bright-blue"}},
		// Others are not shown, and their numbers are no colour of their own.
		"\x1b[38;5;208mx":               nil,
		"\x1b[38;2;31;32;33mx":          nil,
		"\x1b[38:2::31:32:33mx":         nil,
		"\x1b[31;38;5;208mx":            nil,
		"\x1b[48;5;31;1mx":              {{From: 0, To: 1, Bold: true}},
		"\x1b[48;2;31;32;33;31mred":     {red},
		"\x1b[58;5;1mx\x1b[41;7;4:31mx": nil,
		"\x1b[38;5mx\x1b[38mx":          nil,
		// Not colours, nor finished.
		"\x1b[?31mx\x1b[>1mx\x1b[31Kx\x1b[31 mx":      nil,
		"\x1b[31":                                     nil,
		"\x1b[99999999999999999999999931mx\x1b[-31mx": nil,
	} {
		if _, got := shown([]byte(raw)); !slices.Equal(got, want) {
			t.Errorf("%q: %+v, want %+v", raw, got, want)
		}
	}
}

// A line that changes colour at each letter keeps its text, and the first ones only.
func TestTheColoursOfALineAreBounded(t *testing.T) {
	text, styles := shown([]byte(strings.Repeat("\x1b[31ma\x1b[32mb", 1000)))
	if text != strings.Repeat("ab", 1000) || len(styles) != mostStyles || styles[mostStyles-1].To != mostStyles {
		t.Errorf("%d characters, %d styles, the last one %+v", len(text), len(styles), styles[len(styles)-1])
	}
}
