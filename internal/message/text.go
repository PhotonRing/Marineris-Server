package message

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// The words of a message for a person, in plain text: a receiver that reads
// markup escapes them whole.

const (
	// A title fits in what every app takes, even with each of its characters escaped.
	maxTitle = 120
	// maxName is longer than any name Marineris accepts, a domain included.
	maxName = 300

	timeLayout = "2 Jan 2006, 15:04"
)

// Title sums the message up on one line.
func (m Message) Title() string {
	var critical, over, still int
	for _, a := range m.Alerts {
		switch {
		case a.Event == Resolved:
			over++
		case a.Level == Critical:
			critical++
		}
		if a.Event == Reminder {
			still++
		}
	}
	alerts := "Alerts"
	if still == len(m.Alerts) {
		alerts = "Alerts still open"
	}
	title := ""
	switch n := len(m.Alerts); {
	case n == 0:
		title = "Test from " + m.Server
	case n == 1:
		title = m.Alerts[0].state() + " on " + m.Server + ": " + m.Alerts[0].Title
	case over == n:
		title = fmt.Sprintf("%d Alerts resolved on %s", n, m.Server)
	case critical > 0:
		title = fmt.Sprintf("%d %s on %s, %d critical", n, alerts, m.Server, critical)
	default:
		title = fmt.Sprintf("%d %s on %s", n, alerts, m.Server)
	}
	return line(title, maxTitle)
}

// Texts returns what to say of each Alert, the most serious first and those
// that are over last. A test has one text, which says that it is one.
func (m Message) Texts() []string {
	if len(m.Alerts) == 0 {
		return []string{"Marineris can send its Alerts here. Nothing is wrong."}
	}
	alerts := slices.Clone(m.Alerts)
	slices.SortStableFunc(alerts, func(a, b Alert) int { return cmp.Compare(a.rank(), b.rank()) })
	texts := make([]string, len(alerts))
	for i, a := range alerts {
		texts[i] = a.text()
	}
	return texts
}

func (a Alert) rank() int {
	switch {
	case a.Event == Resolved:
		return 4
	case a.Level == Critical && a.Event == Opened:
		return 0
	case a.Level == Critical:
		return 1
	case a.Event == Opened:
		return 2
	}
	return 3
}

func (a Alert) state() string {
	switch {
	case a.Event == Resolved:
		return "Resolved"
	case a.Event == Reminder && a.Level == Critical:
		return "Still critical"
	case a.Event == Reminder:
		return "Still open"
	case a.Level == Critical:
		return "Critical"
	}
	return "Warning"
}

func (a Alert) text() string {
	what := line(a.Subject, maxName)
	if a.Value != "" {
		what += ": " + line(a.Value, maxName)
	}
	when := "Since " + a.OpenedAt.Format(timeLayout)
	if !a.ResolvedAt.IsZero() {
		when = "From " + a.OpenedAt.Format(timeLayout) + " to " + a.ResolvedAt.In(a.OpenedAt.Location()).Format(timeLayout)
	}
	return fmt.Sprintf("%s: %s\n%s\n%s (%s)", a.state(), line(a.Title, maxName), what, when, a.OpenedAt.Location())
}

// line keeps a text on one line, of so many characters at most.
func line(s string, most int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD"))
	if r := []rune(s); len(r) > most {
		return string(r[:most-1]) + "…"
	}
	return s
}
