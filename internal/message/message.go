// Package message is what Marineris says about its Alerts, before it is
// written for whoever gets it: a webhook in the format of its app
// (internal/webhooks), or an e-mail.
//
// A message leaves the server: it never holds logs, IP addresses, usernames
// or the text of an error.
package message

import (
	"slices"
	"time"
)

// Event is why something is said.
type Event string

const (
	// Opened: an Alert opened, or rose to critical.
	Opened Event = "opened"
	// Resolved: it closed.
	Resolved Event = "resolved"
	// Reminder: it is still open.
	Reminder Event = "reminder"
	// Test: someone asked for a test; nothing is wrong.
	Test Event = "test"
)

// Level is how serious an Alert is.
type Level string

const (
	Critical Level = "critical"
	Warning  Level = "warning"
)

// Alert is one Alert in a message.
type Alert struct {
	// ID is the same from the opening to the resolution.
	ID string
	// Event is why this one is in the message: Opened, Resolved or Reminder.
	Event Event
	Level Level
	// Type names what is wrong for a program, and never changes; Title is the
	// same for a person.
	Type, Title string
	// Subject is the service, the disk, the domain… concerned.
	Subject string
	// Value is the figure that goes with it ("96 %", "exit code 137"), or "".
	Value string
	// The times are in the time zone to write them in, whose name is that of
	// their Location. ResolvedAt is zero while the Alert is open.
	OpenedAt, ResolvedAt time.Time
}

// Message is what goes out at once to one receiver. Without Alerts, it is a test.
type Message struct {
	// Server is the name of the server.
	Server string
	// Link leads to the Alerts page; "" when the web interface has no public host.
	Link   string
	Alerts []Alert
}

// Event sums the message up: what opened comes before what is only recalled,
// and that before what is over.
func (m Message) Event() Event {
	for _, e := range []Event{Opened, Reminder, Resolved} {
		if slices.ContainsFunc(m.Alerts, func(a Alert) bool { return a.Event == e }) {
			return e
		}
	}
	return Test
}
