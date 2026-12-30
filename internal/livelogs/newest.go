package livelogs

import "sync"

// newest merges the lines of several containers by time, and keeps the last ones
// only: whatever their number, it holds no more than most. Those of a container stay
// in the order Docker gave them, so that what is sent of it is always its beginning,
// which a position can tell.
type newest struct {
	mu   sync.Mutex
	most int
	// of are the lines kept, by number of the container, and places where each one is
	// before them: past those that were not kept.
	of     [][]Line
	places []place
	// kept and gone count both.
	kept, gone int
}

func newNewest(most int, places []place) *newest {
	return &newest{most: most, of: make([][]Line, len(places)), places: places}
}

// add takes the next line of a container; the oldest of all leaves when there are
// too many. The containers are read side by side.
func (n *newest) add(container int, line Line) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.of[container] = append(n.of[container], line)
	if n.kept++; n.kept > n.most {
		i, oldest := n.next()
		n.places[i] = n.places[i].after(oldest.At)
		n.gone++
	}
}

// next takes the oldest line away, once every container is read. There must be one.
func (n *newest) next() (container int, line Line) {
	container = -1
	for i, lines := range n.of {
		if len(lines) > 0 && (container < 0 || lines[0].At.Before(n.of[container][0].At)) {
			container = i
		}
	}
	line = n.of[container][0]
	n.of[container][0] = Line{} // its text is no longer held
	n.of[container] = n.of[container][1:]
	n.kept--
	return container, line
}
