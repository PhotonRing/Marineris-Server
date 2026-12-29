package docker

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/client"
)

// What happens to a container (Event.Action).
const (
	EventStart = string(events.ActionStart)
	// EventKill is a signal somebody had Docker send, whether or not it ends the
	// container; EventStop, a stop or a restart that was asked for, once done.
	EventKill = string(events.ActionKill)
	EventStop = string(events.ActionStop)
	EventOOM  = string(events.ActionOOM) // the memory was exhausted
	EventDie  = string(events.ActionDie) // it ended, whatever the reason
)

// Event is something that happened to a container.
type Event struct {
	ID     string // of the container
	Action string
	At     time.Time
	// ExitCode is that of an EventDie, Signal the number of an EventKill.
	ExitCode, Signal int
	// Restarting is set for an EventDie that Docker follows with a start by itself,
	// after its restart policy or during a "docker restart".
	Restarting bool
}

// Events gives what happens to the containers to each, in order, until the
// stream breaks or ctx ends: it always returns an error. It begins with what
// Docker remembers after since, or with what happens from now on when since is
// zero. Docker remembers little: the last 250 events or so, of every kind.
func (c *Client) Events(ctx context.Context, since time.Time, each func(Event)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	options := client.EventsListOptions{Filters: make(client.Filters).Add("type", string(events.ContainerEventType)).
		Add("event", EventStart, EventKill, EventStop, EventOOM, EventDie)}
	if !since.IsZero() {
		since = since.Add(1) // Docker gives the one of that time too
		options.Since = fmt.Sprintf("%d.%09d", since.Unix(), since.Nanosecond())
	}
	stream := c.streams.Events(ctx, options)
	for {
		select {
		case m := <-stream.Messages:
			each(EventOf(m))
		case err := <-stream.Err:
			return err
		}
	}
}

// EventOf reads an event as Docker gives it.
func EventOf(m events.Message) Event {
	number := func(attribute string) int {
		n, _ := strconv.Atoi(m.Actor.Attributes[attribute])
		return n
	}
	return Event{ID: m.Actor.ID, Action: string(m.Action), At: time.Unix(0, m.TimeNano).UTC(), ExitCode: number("exitCode"), Signal: number("signal"),
		Restarting: m.Actor.Attributes["restarting"] == "true"}
}
