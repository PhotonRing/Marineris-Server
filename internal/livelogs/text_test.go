package livelogs

import (
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

func TestOnlyTheTextOfALineIsKept(t *testing.T) {
	for raw, want := range map[string]string{
		"a line": "a line",
		"\x1b[31mred\x1b[0m, \x1b[1;38;5;208mbold\x1b[m":        "red, bold",
		"\x1b[2J\x1b[1;1Htop\x1b[?25l":                          "top",
		"\x1b]0;a title\x07text":                                "text",
		"\x1b]8;;https://example.com\x1b\\a link\x1b]8;;\x1b\\": "a link",
		"\x1bP1$r0m\x1b\\after":                                 "after",
		"\x1b(B\x1b=\x1b7ok":                                    "ok",
		"\u009b31mred\u009d0;title\u009cok\u0085":               "redok",
		// Without an end, they do not hide what follows.
		"\x1b]0;the rest": "0;the rest",
		"before\x1b[31":   "before",
		"before\x1b":      "before",
		"a\x1b[3é":        "aé",
		"a\x1b\x1b[1mb":   "ab",
		// Control characters.
		"50 %\r100 %\r":                 "50 %100 %",
		"a\x00b\x07c\bd\x7fe\nf":        "abcdef",
		"\tat main.go:12":               "        at main.go:12",
		"name\tstate":                   "name    state",
		"\x1b[1mname\x1b[0m\tstate":     "name    state",
		"12345678\tx":                   "12345678        x",
		"exe.\u202egpj\u2066\u200fx":    "exe.gpjx",
		"one\u2028two":                  "onetwo",
		"a\xffb\xc3":                    "a\ufffdb\ufffd",
		"<script>alert(1)</script>&lt;": "<script>alert(1)</script>&lt;", // text, like any other
		"日本語 👩‍👩‍👧 é":                   "日本語 👩‍👩‍👧 é",
		"":                              "",
	} {
		if got, _ := shown([]byte(raw)); got != want {
			t.Errorf("%q: %q, want %q", raw, got, want)
		}
	}
}

func FuzzPlain(f *testing.F) {
	for _, s := range []string{"\x1b[31mred", "\x1b[1;92mok\x1b[0;38;5;3m\U0001f600", "\x1b[38:2::1:2:3;34mx", "\x1b]0;t\x07", "\x9b1m", "\u009b1m", "a\tb", "\x1b", "<b>"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		got, styles := shown(raw)
		if !utf8.ValidString(got) {
			t.Fatalf("%q is not UTF-8", got)
		}
		if i := strings.IndexFunc(got, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }); i >= 0 {
			t.Fatalf("%q keeps a control character", got)
		}
		if again, more := shown([]byte(got)); again != got || more != nil {
			t.Fatalf("%q, then %q", got, again)
		}
		// Each style has a part of the text to itself, and says something.
		end := 0
		for _, s := range styles {
			if s.From < end || s.To <= s.From || s.Color == "" && !s.Bold || s.Color != "" && !slices.Contains(colors[:], s.Color) {
				t.Fatalf("%+v of %q", styles, got)
			}
			end = s.To
		}
		if end > len(utf16.Encode([]rune(got))) || len(styles) > mostStyles {
			t.Fatalf("%+v of %q", styles, got)
		}
	})
}

// A line that comes in pieces gives the same text, wherever it is cut.
func TestALineInPiecesIsTheSameText(t *testing.T) {
	const raw = "a\tb \x1b[1;31mred\x1b[0m é 日本 \U0001f600 \x1b]0;a title\x07x \x1b]8;;u\x1b\\link\x1b(B\u009b32mok\x1b7 end\r"
	want, _ := shown([]byte(raw))
	for first := range len(raw) + 1 {
		for second := first; second <= len(raw); second++ {
			var line cleaner
			got := line.adds([]byte(raw[:first]), true) + line.adds([]byte(raw[first:second]), true) + line.adds([]byte(raw[second:]), false)
			if got != want {
				t.Fatalf("cut at %d and %d: %q, want %q", first, second, got, want)
			}
		}
	}
	// What never ends is not waited for.
	var line cleaner
	held := 0
	for range 100 {
		line.adds([]byte("\x1b]0;"+strings.Repeat("x", 1000)), true)
		held = max(held, len(line.held))
	}
	if held > 2*mostHeld {
		t.Errorf("%d bytes are held", held)
	}
}
