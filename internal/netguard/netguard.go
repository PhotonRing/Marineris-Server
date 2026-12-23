// Package netguard refuses the connections that arrive through one of the
// container's networks: the one shared with CrowdSec. The edge listener
// believes the identity headers Caddy sends, so only the networks meant for
// Marineris's visitors may reach it.
//
// The network decides, never a header or a fixed address: compose.yml gives
// Marineris a name of its own on that network only, Docker's DNS turns it into
// the address Marineris has there now, and the interface that carries this
// address is the one refused.
package netguard

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	lookupTimeout = 2 * time.Second
	// retryAfter spaces the lookups while the name has no answer.
	retryAfter = time.Second
	// logEvery spaces the log lines about refused connections.
	logEvery = time.Minute
)

// Guard knows the refused network. While it cannot tell which one it is, it
// refuses every connection from outside the container.
type Guard struct {
	name string
	log  *slog.Logger

	// Replaced by the tests.
	interfaces func() ([]iface, error)
	lookup     func(ctx context.Context, name string) ([]netip.Addr, error)
	gateway    func(ifname string) netip.Addr
	now        func() time.Time

	mu         sync.Mutex
	seen       []iface // the interfaces the answer below was found with
	refused    *network
	failedAt   time.Time
	lastLogged time.Time
}

// iface is an address of the container and the interface that carries it.
type iface struct {
	name   string
	prefix netip.Prefix
}

// network is what is refused: the addresses of one interface.
type network struct {
	prefixes []netip.Prefix
	// host is the server itself, seen through this network: its gateway, when
	// Docker routes the container's published port through it.
	host netip.Addr
}

func (n *network) contains(a netip.Addr) bool {
	return slices.ContainsFunc(n.prefixes, func(p netip.Prefix) bool { return p.Contains(a) })
}

// New returns the guard of the network where Marineris answers to name. An
// empty name is a compose.yml that does not put Marineris on that network:
// nothing is refused.
func New(name string, log *slog.Logger) *Guard {
	return &Guard{name: name, log: log, interfaces: interfaces, gateway: defaultGateway, now: time.Now,
		lookup: func(ctx context.Context, name string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", name)
		}}
}

// Start looks the network up at once, so that the log says from the start what
// is refused.
func (g *Guard) Start() {
	if g.name != "" {
		g.current()
	}
}

// Edge wraps the listener behind Caddy.
func (g *Guard) Edge(l net.Listener) net.Listener { return &listener{Listener: l, guard: g} }

// Local wraps the listener published on the host's loopback. Docker routes a
// published port through the network of the default gateway, which can be the
// refused one: the host itself, and nothing else there, still gets in.
func (g *Guard) Local(l net.Listener) net.Listener {
	return &listener{Listener: l, guard: g, hostAllowed: true}
}

type listener struct {
	net.Listener
	guard       *Guard
	hostAllowed bool
}

// Accept closes refused connections before a byte of them is read.
func (l *listener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		local, remote := addrOf(c.LocalAddr()), addrOf(c.RemoteAddr())
		if l.guard.allows(local, remote, l.hostAllowed) {
			return c, nil
		}
		_ = c.Close()
		l.guard.logRefusal(l.Addr(), remote)
	}
}

func addrOf(a net.Addr) netip.Addr {
	if t, ok := a.(*net.TCPAddr); ok {
		return t.AddrPort().Addr().Unmap()
	}
	return netip.Addr{}
}

func (g *Guard) allows(local, remote netip.Addr, hostAllowed bool) bool {
	if g.name == "" || local.IsLoopback() && remote.IsLoopback() {
		return true
	}
	// Link-local addresses are the same on every network, and nothing uses them.
	if !local.IsValid() || !remote.IsValid() || local.IsLinkLocalUnicast() || remote.IsLinkLocalUnicast() {
		return false
	}
	n := g.current()
	switch {
	case n == nil:
		return false
	case n.contains(local) || n.contains(remote):
		return hostAllowed && n.contains(local) && remote == n.host
	}
	return true
}

// current is the refused network, looked up again when the container's
// addresses have changed; nil when it cannot be told.
func (g *Guard) current() *network {
	g.mu.Lock()
	defer g.mu.Unlock()
	addrs, err := g.interfaces()
	if err != nil {
		g.log.Error("connections refused: the container's addresses cannot be read", "err", err)
		return nil
	}
	if g.refused != nil && slices.Equal(addrs, g.seen) {
		return g.refused
	}
	if !g.failedAt.IsZero() && g.now().Sub(g.failedAt) < retryAfter {
		return nil
	}
	n, err := g.find(addrs)
	if err != nil {
		if g.failedAt.IsZero() {
			g.log.Error("every connection is refused until the CrowdSec network is known: check that compose.yml is the one of this version", "name", g.name, "err", err)
		}
		g.refused, g.failedAt = nil, g.now()
		return nil
	}
	g.seen, g.refused, g.failedAt = addrs, n, time.Time{}
	g.log.Info("connections from the CrowdSec network are refused", "network", fmt.Sprint(n.prefixes))
	return n
}

func (g *Guard) find(addrs []iface) (*network, error) {
	ctx, cancel := context.WithTimeout(context.Background(), lookupTimeout)
	defer cancel()
	found, err := g.lookup(ctx, g.name)
	if err != nil {
		return nil, err
	}
	for _, a := range found {
		i := slices.IndexFunc(addrs, func(i iface) bool { return i.prefix.Addr() == a.Unmap() })
		if i < 0 {
			continue
		}
		n := &network{host: g.gateway(addrs[i].name)}
		for _, other := range addrs {
			if other.name == addrs[i].name {
				n.prefixes = append(n.prefixes, other.prefix.Masked())
			}
		}
		return n, nil
	}
	return nil, errors.New("the name does not lead to an address of this container")
}

func (g *Guard) logRefusal(listener net.Addr, remote netip.Addr) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if now := g.now(); now.Sub(g.lastLogged) >= logEvery {
		g.lastLogged = now
		g.log.Warn("connection refused: it does not come from a network allowed to reach this listener", "listener", listener.String(), "remote", remote.String())
	}
}

// interfaces lists the container's addresses, loopback aside.
func interfaces() ([]iface, error) {
	all, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []iface
	for _, i := range all {
		if i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			return nil, err
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				ip, _ := netip.AddrFromSlice(n.IP)
				ones, _ := n.Mask.Size()
				out = append(out, iface{i.Name, netip.PrefixFrom(ip.Unmap(), ones)})
			}
		}
	}
	return out, nil
}

// defaultGateway is the IPv4 default gateway, if it is behind ifname.
func defaultGateway(ifname string) netip.Addr {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return netip.Addr{}
	}
	defer f.Close()
	return gatewayIn(bufio.NewScanner(f), ifname)
}

// gatewayIn reads /proc/net/route: interface, destination, gateway, flags, …
// with addresses in the host's byte order.
func gatewayIn(lines *bufio.Scanner, ifname string) netip.Addr {
	for lines.Scan() {
		f := strings.Fields(lines.Text())
		if len(f) < 8 || f[0] != ifname || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		raw, err := hex.DecodeString(f[2])
		if err != nil || len(raw) != 4 {
			continue
		}
		var a [4]byte
		binary.NativeEndian.PutUint32(a[:], binary.BigEndian.Uint32(raw))
		if a != [4]byte{} {
			return netip.AddrFrom4(a)
		}
	}
	return netip.Addr{}
}
