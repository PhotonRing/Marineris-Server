package outbound

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"
)

const (
	askTimeout = 3 * time.Second
	// learnEvery spaces the questions of Learn.
	learnEvery = time.Minute
)

// networks knows the ranges that are neither the local network nor the internet,
// whatever their addresses: those of Docker and of Marineris's own container.
type networks struct {
	ask func(context.Context) ([]netip.Prefix, error)
	own func() ([]netip.Prefix, error)

	mu      sync.Mutex
	last    []netip.Prefix // what Docker answered last
	learned time.Time
}

// refused lists them. While Docker does not answer, its last answer is used;
// without any, nothing may be reached.
func (n *networks) refused(ctx context.Context) ([]netip.Prefix, error) {
	own, err := n.own()
	if err != nil {
		return nil, errNetworksUnknown
	}
	_ = n.learn(ctx)
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.last) == 0 {
		return nil, errNetworksUnknown
	}
	return unmapped(append(own, n.last...)), nil
}

// known lists those known at this moment, without asking Docker: none before its
// first answer, when only the public addresses of the internet are reached.
func (n *networks) known() []netip.Prefix {
	own, _ := n.own() // Docker's list has them too
	n.mu.Lock()
	defer n.mu.Unlock()
	return unmapped(append(own, n.last...))
}

func (n *networks) learn(ctx context.Context) error {
	if n.ask == nil {
		return errNetworksUnknown
	}
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	found, err := n.ask(ctx)
	if err != nil {
		return err
	}
	// Docker always has some: it did not say.
	if len(found) == 0 {
		return errors.New("no range of addresses in Docker's answer")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.last = found
	return nil
}

// Learn keeps the last known list recent, so that there is one when Docker stops
// answering. It asks once a minute at most: call it at each round of the watch.
func (c *Client) Learn(ctx context.Context, at time.Time) {
	n := c.networks
	n.mu.Lock()
	since := at.Sub(n.learned)
	due := n.learned.IsZero() || since < 0 || since >= learnEvery
	n.mu.Unlock()
	if !due || n.learn(ctx) != nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.learned = at
}

// unmapped writes the ranges of IPv4 addresses as IPv4.
func unmapped(ranges []netip.Prefix) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(ranges))
	for _, p := range ranges {
		if p.Addr().Is4In6() && p.Bits() >= 96 {
			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
		}
		out = append(out, p)
	}
	return out
}

// ownNetworks are those of the container's interfaces. The loopback is never of
// the local network.
func ownNetworks() ([]netip.Prefix, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var out []netip.Prefix
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() {
			ip, _ := netip.AddrFromSlice(n.IP)
			ones, _ := n.Mask.Size()
			out = append(out, netip.PrefixFrom(ip.Unmap(), ones))
		}
	}
	return out, nil
}
