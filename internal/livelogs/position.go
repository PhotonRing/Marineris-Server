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

// place is where a view is in the log of a container: at is the newest time it has,
// and lines how many lines it has from the first one of that time on. It is zero
// for a log that was empty.
//
// The two outputs of a container cross by microseconds, so an older line can follow
// a newer one. Docker always gives the lines in the order it got them, and "since"
// gives the first line of that time or later, then every one after it, whatever its
// time (checked on Docker 29.10, json-file and local). So the lines it gives since
// "at" begin with the ones the view has, and the next one is new.
type place struct {
	at    time.Time
	lines int
}

// position is the place of each container, by the start of its ID. One time for all
// would lose lines: those of two containers do not arrive in order.
//
// As text: "<12 characters of the ID>:<nanoseconds since 1970>:<lines>", separated
// by commas. A log that was empty has "0:0".
type position map[string]place

// maxPlaces bounds what is read of a position.
const maxPlaces = 200

func shortID(id string) string { return id[:min(12, len(id))] }

// passes moves the place of a container past a line it gave: every line, in the
// order Docker gives them.
func (p position) passes(id string, at time.Time) {
	was := p[id]
	// After a clock was set back, the newest time ends up out of what Docker is
	// asked for: the place moves back with the clock.
	if at.After(was.at) || was.lines >= MostLines {
		p[id] = place{at, 1}
		return
	}
	p[id] = place{was.at, was.lines + 1}
}

func (p position) String() string {
	var out []string
	for _, id := range slices.SortedFunc(maps.Keys(p), cmp.Compare[string]) {
		at := int64(0)
		if !p[id].at.IsZero() {
			at = p[id].at.UnixNano()
		}
		out = append(out, fmt.Sprintf("%s:%d:%d", id, at, p[id].lines))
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
		if id != "" && at == "0" && lines == "0" {
			out[id] = place{}
			continue
		}
		if id == "" || err1 != nil || err2 != nil || nanos <= 0 || n < 1 || n > MostLines {
			return position{}
		}
		out[id] = place{time.Unix(0, nanos).UTC(), n}
	}
	return out
}
