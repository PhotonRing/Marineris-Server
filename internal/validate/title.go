package validate

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Texts shown to every User. web/src/lib/titles.js holds the same rules, with
// the same messages, for the web UI and the demo.

const titlePunctuation = "'’()&!?,+_-."

// ordinaryLetters are letters of everyday Armenian, Thai and Lao that Unicode
// treats as a form of two others of the same script.
const ordinaryLetters = "\u0587\u0e33\u0eb3\u0edc\u0edd"

// Title checks the Hub title or the brand name, which are also sent by
// e-mail: they can never form a link or an address. Letters with their
// accents, decimal digits, spaces, simple emoji and a little punctuation; no
// dot between two letters, digits or emoji. Length is the caller's.
func Title(s string) error {
	bad, dot := []string{}, false
	rs := []rune(s)
	for i, refused := range refusedInTitle(rs) {
		switch {
		case !refused:
		case rs[i] == '.':
			dot = true
		default:
			bad = appendNew(bad, shown(rs[i]))
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("must not contain %s; allowed: letters, digits, spaces, simple emoji and . ' ’ ( ) & ! ? , + _ -", strings.Join(bad, ", "))
	}
	if dot {
		return errors.New("must not have a dot between two letters, digits or emoji")
	}
	return nil
}

// CleanTitle makes a title follow Title: what it refuses becomes a space and
// repeated spaces collapse. A title that follows it already is kept as it is.
func CleanTitle(s string) string {
	s = StripVariationSelectors(s)
	if Title(s) == nil {
		return s
	}
	rs := []rune(s)
	for i, refused := range refusedInTitle(rs) {
		if refused {
			rs[i] = ' '
		}
	}
	return strings.Join(strings.Fields(string(rs)), " ")
}

// refusedInTitle tells, for each character, whether Title refuses it there.
func refusedInTitle(rs []rune) []bool {
	refused := make([]bool, len(rs))
	letter, word := false, false // what the character before is
	for i, r := range rs {
		switch {
		case titleWord(r):
			letter, word = unicode.IsLetter(r), true
			continue
		case letter && unicode.In(r, unicode.Mn, unicode.Mc) && !hidden(r) && !otherForm(r):
			continue // an accent of the letter before
		case r == '.':
			refused[i] = word && i+1 < len(rs) && titleWord(rs[i+1])
		default:
			refused[i] = r != ' ' && !strings.ContainsRune(titlePunctuation, r)
		}
		letter, word = false, false
	}
	return refused
}

// titleWord tells whether r is a letter, a decimal digit or an emoji.
func titleWord(r rune) bool {
	return (unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(simpleEmoji, r)) && !hidden(r) && !otherForm(r)
}

// otherForm tells whether Unicode treats r as a form of other characters
// (circled or full-width letters, "℀"), which it can turn back into.
func otherForm(r rune) bool {
	return !strings.ContainsRune(ordinaryLetters, r) && norm.NFKD.String(string(r)) != norm.NFD.String(string(r))
}

// VisibleText checks a route's title or subtitle on the Hub: any text without
// control or invisible characters. Length is the caller's.
func VisibleText(s string) error {
	bad := []string{}
	for _, r := range s {
		if hidden(r) {
			bad = appendNew(bad, shown(r))
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("must not contain control or invisible characters (%s)", strings.Join(bad, ", "))
	}
	return nil
}

// CleanVisibleText makes a text follow VisibleText: line breaks and tabs
// become spaces, the other characters it refuses are removed.
func CleanVisibleText(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case !hidden(r):
			return r
		case unicode.IsSpace(r):
			return ' '
		}
		return -1
	}, StripVariationSelectors(s)))
}

// StripVariationSelectors removes the invisible characters that phones add
// after an emoji to choose how it is drawn.
func StripVariationSelectors(s string) string {
	return strings.NewReplacer("\ufe0e", "", "\ufe0f", "").Replace(s)
}

// hidden tells whether r is a control character or shows nothing. Spaces of
// any width are not hidden.
func hidden(r rune) bool {
	return r == '\u2800' || unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp,
		unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

// shown names a character in a message: itself, or its code when it would
// not be seen.
func shown(r rune) string {
	if hidden(r) || !unicode.IsGraphic(r) || unicode.In(r, unicode.Z, unicode.M) {
		return fmt.Sprintf("U+%04X", r)
	}
	return `"` + string(r) + `"`
}

func appendNew(list []string, s string) []string {
	if slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}
