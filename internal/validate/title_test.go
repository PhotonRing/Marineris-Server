package validate

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// titleCases are the texts accepted and refused, with the message shown.
// web/src/lib/titles.test.js checks the web UI and the demo against them too.
type titleCases struct {
	Accepted []string
	Refused  []struct{ Text, Error string }
}

func readTitleCases(t *testing.T) (title, text titleCases) {
	t.Helper()
	b, err := os.ReadFile("testdata/titles.json")
	if err != nil {
		t.Fatal(err)
	}
	var all struct{ Title, Text titleCases }
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	return all.Title, all.Text
}

func (c titleCases) check(t *testing.T, valid func(string) error) {
	t.Helper()
	if len(c.Accepted) == 0 || len(c.Refused) == 0 {
		t.Fatal("no cases")
	}
	for _, s := range c.Accepted {
		if err := valid(s); err != nil {
			t.Errorf("%q refused: %v", s, err)
		}
	}
	for _, r := range c.Refused {
		if err := valid(r.Text); err == nil {
			t.Errorf("%q accepted", r.Text)
		} else if err.Error() != r.Error {
			t.Errorf("%q:\n got  %s\n want %s", r.Text, err, r.Error)
		}
	}
}

func TestTitle(t *testing.T) {
	title, _ := readTitleCases(t)
	title.check(t, Title)
}

func TestVisibleText(t *testing.T) {
	_, text := readTitleCases(t)
	text.check(t, VisibleText)
}

func TestStripVariationSelectors(t *testing.T) {
	if got := StripVariationSelectors("\u2764\ufe0f Home \u2600\ufe0e"); got != "\u2764 Home \u2600" {
		t.Errorf("got %q", got)
	}
}

func TestCleanTitle(t *testing.T) {
	for in, want := range map[string]string{
		"Marineris":                 "Marineris",
		"a  b":                      "a  b", // follows the rule: kept as it is
		"":                          "",
		"❤\ufe0f Home":              "❤ Home",
		"Home: https://example.com": "Home https example com",
		"see  example.com":          "see example com",
		"a.b.c":                     "a b c",
		"Home\u200b":                "Home",
		"👨\u200d👩\u200d👧 family":    "👨 👩 👧 family",
		"👍🏽 ok":                     "👍 ok",
		"a/\u0301b":                 "a b",
		"<<>>":                      "",
		"\ufe0f":                    "",
	} {
		if got := CleanTitle(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestCleanVisibleText(t *testing.T) {
	for in, want := range map[string]string{
		"Films  & séries: a.b":   "Films  & séries: a.b",
		"❤\ufe0f Jelly\u200bfin": "❤ Jellyfin",
		"one\u2028two\tthree":    "one two three",
		"\u200b\u3164":           "",
	} {
		if got := CleanVisibleText(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

var (
	linkCharsRE = regexp.MustCompile(`[:/@<>\\]`)
	addressRE   = regexp.MustCompile(`[^\s'’()&!?,+_.-]\.[^\s'’()&!?,+_.-]`)
)

func FuzzTitle(f *testing.F) {
	for _, s := range []string{"Home", "https://example.com", "me@example.com", "a℀b", "ⓔxample.com", "e\u0301.com", "a\u200b.com", "1․2", "❤\ufe0f.ws", "a.\u0301b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		clean := CleanTitle(s)
		if err := Title(clean); err != nil {
			t.Fatalf("%q cleaned to %q, still refused: %v", s, clean, err)
		}
		for _, title := range []string{s, clean} {
			if Title(title) != nil {
				continue
			}
			for _, form := range []string{title, norm.NFC.String(title), norm.NFKC.String(title), norm.NFKD.String(title)} {
				if linkCharsRE.MatchString(form) || addressRE.MatchString(form) {
					t.Fatalf("accepted %q, which can read as a link or an address: %q", title, form)
				}
			}
		}
	})
}

func FuzzVisibleText(f *testing.F) {
	for _, s := range []string{"Films & séries", "a\u200bb", "a\nb", "\u202eab"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if clean := CleanVisibleText(s); VisibleText(clean) != nil {
			t.Fatalf("%q cleaned to %q, still refused", s, clean)
		}
		if VisibleText(s) == nil && strings.ContainsFunc(s, func(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Variation_Selector) }) {
			t.Fatalf("accepted hidden characters: %q", s)
		}
	})
}
