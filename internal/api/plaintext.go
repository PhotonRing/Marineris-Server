package api

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/photonring/marineris-server/internal/validate"
)

// How much is shown of what a visitor wrote.
const (
	shownHost    = 100
	shownNetwork = 80
	shownName    = 100 // of a scenario
	shownWord    = 20  // a method or a status
	shownPath    = 300 // with the query
	shownAgent   = 300
)

// shortText is a text an Administrator typed in a field, as it is kept: plain,
// visible, at most limit characters.
func shortText(field, typed string, limit int) (string, error) {
	text := sharedText(typed)
	if utf8.RuneCountInString(text) > limit {
		return "", fieldError(field, fmt.Sprintf("is limited to %d characters", limit))
	}
	if err := validate.VisibleText(text); err != nil {
		return "", fieldError(field, err.Error())
	}
	return text, nil
}

// plainText makes safe to show a text that whoever sent a request may have
// chosen: at most limit characters, and whatever is not seen, changes the
// direction of the text or piles up on other characters is written as its code
// ("\u202e"). The result is still only text: the UI never makes it a link.
func plainText(s string, limit int) string {
	var out strings.Builder
	n := 0
	for _, r := range s {
		shown := string(r)
		if hidden(r) {
			shown = strings.Trim(strconv.QuoteRuneToASCII(r), "'")
		}
		// The codes are ASCII, and any other is one character.
		width := 1
		if hidden(r) {
			width = len(shown)
		}
		if n+width > limit {
			out.WriteString("…")
			break
		}
		n += width
		out.WriteString(shown)
	}
	return out.String()
}

// hidden tells the characters nobody would see as they are.
func hidden(r rune) bool {
	switch r {
	case '\u115f', '\u1160', '\u2800', '\u3164', '\uffa0': // printable, and blank
		return true
	}
	return !strconv.IsPrint(r) || unicode.Is(unicode.M, r)
}
