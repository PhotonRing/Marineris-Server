package livelogs

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// place is where a view is in the log of a container: the time of the last line it
// has, and how many lines of that very time it has. Docker gives these again.
type place struct {
	at    time.Time
	lines int
}

// position is the place of each container, by the start of its ID. One time for all
// would lose lines: those of two containers do not arrive in order.
//
// As text: "<12 characters of the ID>:<nanoseconds since 1970>:<lines>", separated
// by commas.
type position map[string]place

// maxPlaces bounds what is read of a position.
const maxPlaces = 200

func shortID(id string) string { return id[:min(12, len(id))] }

// passes moves the place of a container to a line it gave. The two outputs of a
// container can cross: the place never goes back.
func (p position) passes(id string, at time.Time) {
	switch was := p[id]; {
	case at.After(was.at):
		p[id] = place{at, 1}
	case at.Equal(was.at):
		p[id] = place{at, was.lines + 1}
	}
}

func (p position) String() string {
	var out []string
	for _, id := range slices.SortedFunc(maps.Keys(p), cmp.Compare[string]) {
		out = append(out, fmt.Sprintf("%s:%d:%d", id, p[id].at.UnixNano(), p[id].lines))
	}
	return strings.Join(out, ",")
}

// readPosition reads what a browser sends back: it is empty unless every place can
// be read.
func readPosition(s string) position {
	out := position{}
	if s == "" {
		return out
	}
	places := strings.SplitN(s, ",", maxPlaces+1)
	if len(places) > maxPlaces {
		return out
	}
	for _, one := range places {
		id, rest, _ := strings.Cut(one, ":")
		at, lines, _ := strings.Cut(rest, ":")
		nanos, err1 := strconv.ParseInt(at, 10, 64)
		n, err2 := strconv.Atoi(lines)
		if id == "" || err1 != nil || err2 != nil || nanos <= 0 || n < 0 {
			return position{}
		}
		out[id] = place{time.Unix(0, nanos).UTC(), n}
	}
	return out
}
