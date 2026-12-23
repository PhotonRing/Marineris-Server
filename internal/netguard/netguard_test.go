package netguard

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

const side = "marineris-crowdsec-side"

// fakeNet is a container's networks, as Docker gives them.
type fakeNet struct {
	ifaces  []iface
	names   map[string]string
	gateway map[string]string
	lookups int
	now     time.Time
}

func (f *fakeNet) guard(name string) (*Guard, *bytes.Buffer) {
	out := &bytes.Buffer{}
	g := New(name, slog.New(slog.NewTextHandler(out, nil)))
	g.interfaces = func() ([]iface, error) { return append([]iface(nil), f.ifaces...), nil }
	g.lookup = func(_ context.Context, name string) ([]netip.Addr, error) {
		f.lookups++
		if a, ok := f.names[name]; ok {
			return []netip.Addr{netip.MustParseAddr(a)}, nil
		}
		return nil, errors.New("no such host")
	}
	g.gateway = func(ifname string) netip.Addr {
		a, _ := netip.ParseAddr(f.gateway[ifname])
		return a
	}
	g.now = func() time.Time { return f.now }
	return g, out
}

// newFakeNet: eth0 is the ui network, eth1 the CrowdSec one, which holds the
// default gateway.
func newFakeNet() *fakeNet {
	return &fakeNet{
		ifaces: []iface{
			{"eth0", netip.MustParsePrefix("172.20.0.3/16")},
			{"eth1", netip.MustParsePrefix("172.21.0.4/16")},
			{"eth1", netip.MustParsePrefix("fd00:21::4/64")},
			{"eth1", netip.MustParsePrefix("fe80::4/64")},
		},
		names:   map[string]string{side: "172.21.0.4"},
		gateway: map[string]string{"eth1": "172.21.0.1"},
		now:     time.Unix(1_800_000_000, 0),
	}
}

func TestOnlyTheOtherNetworksReachTheListeners(t *testing.T) {
	g, _ := newFakeNet().guard(side)
	for _, tc := range []struct {
		what, local, remote string
		edge, localListener bool
	}{
		{"Caddy, on the ui network", "172.20.0.3", "172.20.0.2", true, true},
		{"the health check", "127.0.0.1", "127.0.0.1", true, true},
		{"a container of the refused network", "172.21.0.4", "172.21.0.9", false, false},
		{"the same, over IPv6", "fd00:21::4", "fd00:21::9", false, false},
		{"the same, over a link-local address", "fe80::4", "fe80::9", false, false},
		{"the same, asking for the address on another network", "172.20.0.3", "172.21.0.9", false, false},
		{"another network, asking for the address on the refused one", "172.21.0.4", "172.20.0.2", false, false},
		{"the host, through the published port", "172.21.0.4", "172.21.0.1", false, true},
		{"the refused network's gateway, asking for another address", "172.20.0.3", "172.21.0.1", false, false},
		{"no address", "", "", false, false},
	} {
		local, _ := netip.ParseAddr(tc.local)
		remote, _ := netip.ParseAddr(tc.remote)
		if got := g.allows(local, remote, false); got != tc.edge {
			t.Errorf("%s: edge listener allows = %v", tc.what, got)
		}
		if got := g.allows(local, remote, true); got != tc.localListener {
			t.Errorf("%s: local listener allows = %v", tc.what, got)
		}
	}
}

// Docker gives new addresses: the refusal follows, and the old network's
// range is not refused for ever.
func TestTheRefusalFollowsNewAddresses(t *testing.T) {
	f := newFakeNet()
	g, _ := f.guard(side)
	crowdsec := netip.MustParseAddr("172.21.0.9")
	if g.allows(netip.MustParseAddr("172.21.0.4"), crowdsec, false) {
		t.Fatal("allowed")
	}
	g.allows(netip.MustParseAddr("172.21.0.4"), crowdsec, false)
	if f.lookups != 1 {
		t.Errorf("%d lookups for unchanged addresses", f.lookups)
	}
	f.ifaces = []iface{{"eth0", netip.MustParsePrefix("172.21.0.3/16")}, {"eth1", netip.MustParsePrefix("172.30.0.4/24")}}
	f.names[side] = "172.30.0.4"
	if g.allows(netip.MustParseAddr("172.30.0.4"), netip.MustParseAddr("172.30.0.9"), false) {
		t.Error("the refused network has new addresses and gets in")
	}
	if !g.allows(netip.MustParseAddr("172.21.0.3"), netip.MustParseAddr("172.21.0.2"), false) {
		t.Error("another network took the old range and is refused")
	}
}

func TestEverythingIsRefusedWhileTheNetworkIsUnknown(t *testing.T) {
	for what, address := range map[string]string{"no answer": "", "an address that is not ours": "198.51.100.7"} {
		f := newFakeNet()
		delete(f.names, side)
		if address != "" {
			f.names[side] = address
		}
		g, out := f.guard(side)
		ui, caddy := netip.MustParseAddr("172.20.0.3"), netip.MustParseAddr("172.20.0.2")
		if g.allows(ui, caddy, false) || g.allows(ui, caddy, true) {
			t.Errorf("%s: allowed", what)
		}
		if !g.allows(netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("127.0.0.1"), false) {
			t.Errorf("%s: the health check is refused", what)
		}
		if f.lookups != 1 || strings.Count(out.String(), "compose.yml") != 1 {
			t.Errorf("%s: %d lookups, log: %s", what, f.lookups, out)
		}
		f.names[side] = "172.21.0.4"
		f.now = f.now.Add(retryAfter)
		if !g.allows(ui, caddy, false) {
			t.Errorf("%s: still refused once the name answers", what)
		}
	}
}

func TestWithoutANameNothingIsRefused(t *testing.T) {
	f := newFakeNet()
	g, _ := f.guard("")
	g.Start()
	if !g.allows(netip.MustParseAddr("172.21.0.4"), netip.MustParseAddr("172.21.0.9"), false) || f.lookups != 0 {
		t.Error("a compose.yml without the network changes what gets in")
	}
}

// scriptedListener hands out prepared connections.
type scriptedListener struct{ conns []net.Conn }

func (l *scriptedListener) Accept() (net.Conn, error) {
	if len(l.conns) == 0 {
		return nil, io.EOF
	}
	c := l.conns[0]
	l.conns = l.conns[1:]
	return c, nil
}
func (*scriptedListener) Close() error   { return nil }
func (*scriptedListener) Addr() net.Addr { return &net.TCPAddr{Port: 8080} }

type fakeConn struct {
	net.Conn
	local, remote string
	closed        bool
}

func (c *fakeConn) LocalAddr() net.Addr  { return &net.TCPAddr{IP: net.ParseIP(c.local), Port: 8080} }
func (c *fakeConn) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.ParseIP(c.remote), Port: 4000} }
func (c *fakeConn) Close() error         { c.closed = true; return nil }

func TestRefusedConnectionsAreClosedUnread(t *testing.T) {
	g, out := newFakeNet().guard(side)
	bad := &fakeConn{local: "172.21.0.4", remote: "172.21.0.9"}
	again := &fakeConn{local: "172.21.0.4", remote: "172.21.0.9"}
	host := &fakeConn{local: "172.21.0.4", remote: "172.21.0.1"}
	good := &fakeConn{local: "172.20.0.3", remote: "172.20.0.2"}
	l := g.Edge(&scriptedListener{conns: []net.Conn{bad, again, host, good}})
	if c, err := l.Accept(); err != nil || c != net.Conn(good) {
		t.Fatalf("got %v, %v", c, err)
	}
	if !bad.closed || !again.closed || !host.closed || good.closed {
		t.Error("the refused connections are the ones to close")
	}
	if n := strings.Count(out.String(), "connection refused"); n != 1 {
		t.Errorf("%d log lines for refusals within a minute", n)
	}
	if _, err := l.Accept(); !errors.Is(err, io.EOF) {
		t.Errorf("the listener's own error is lost: %v", err)
	}
	host.closed = false
	if c, err := g.Local(&scriptedListener{conns: []net.Conn{bad, host}}).Accept(); err != nil || c != net.Conn(host) || host.closed {
		t.Errorf("the host does not reach the local listener: %v, %v", c, err)
	}
}

func TestDefaultGateway(t *testing.T) {
	const table = `Iface	Destination	Gateway 	Flags	RefCnt	Use	Metric	Mask		MTU	Window	IRTT
eth0	00000000	010016AC	0003	0	0	0	00000000	0	0	0
eth1	000013AC	00000000	0001	0	0	0	0000FFFF	0	0	0
eth2	00000000	xyz	0003	0	0	0	00000000	0	0	0
`
	read := func(name string) netip.Addr { return gatewayIn(bufio.NewScanner(strings.NewReader(table)), name) }
	if got := read("eth0"); got != netip.MustParseAddr("172.22.0.1") {
		t.Errorf("gateway of eth0: %v", got)
	}
	for _, name := range []string{"eth1", "eth2", "eth9"} {
		if got := read(name); got.IsValid() {
			t.Errorf("%s has a gateway: %v", name, got)
		}
	}
}

func TestTheContainersOwnAddressesAreRead(t *testing.T) {
	all, err := interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range all {
		if i.prefix.Addr().IsLoopback() || !i.prefix.IsValid() {
			t.Errorf("listed: %+v", i)
		}
	}
}
