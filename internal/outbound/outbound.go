// Package outbound makes the requests to the addresses that Administrators
// chose, and decides which connections they may open (ADR 0009). There are three
// kinds of addresses, each reached in its own way: the internet, a route of this
// server, and the local network.
//
// Where a name leads is judged at each connection, and the hosts of this server
// at each request.
package outbound

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"syscall"
	"time"

	"github.com/photonring/marineris-server/internal/certs"
	"github.com/photonring/marineris-server/internal/publichttp"
	"github.com/photonring/marineris-server/internal/validate"
)

const (
	connectTimeout = 5 * time.Second
	// maxAnswer is how much of an answer is read, to use the connection again.
	maxAnswer = 4 << 10
)

// Place is the kind of an address.
type Place string

const (
	// Internet: HTTPS, to public addresses only, except those of Docker's networks.
	// It is also what a Place that is not known counts as.
	Internet Place = "internet"
	// OwnRoute: a route of this server, asked straight to Caddy, over HTTPS. It has
	// to be on and Public.
	OwnRoute Place = "route"
	// LocalNetwork: private addresses and those of VPNs, except Docker's networks,
	// over HTTP too. Only the Owner chooses it.
	LocalNetwork Place = "local"
)

// Reason is why a request was not made, or why its certificate was refused.
type Reason string

const (
	ReservedHost    Reason = "reserved_host"
	RouteGone       Reason = "route_gone"
	RouteOff        Reason = "route_off"
	RouteNotPublic  Reason = "route_not_public"
	NoRouteForPath  Reason = "no_route_for_path"
	RouteRefused    Reason = "route_refused"
	StagingCert     Reason = "staging_certificate"
	UntrustedCert   Reason = "untrusted_certificate"
	NotLocal        Reason = "not_local"
	NetworksUnknown Reason = "networks_unknown"
)

var reasons = map[Reason]string{
	ReservedHost:    "this host is the one of the web interface or of a sign-in portal",
	RouteGone:       "no route of this server has this host any more",
	RouteOff:        "its route is turned off",
	RouteNotPublic:  "its route is not Public",
	NoRouteForPath:  "no route of this host serves this path",
	RouteRefused:    "this host is the one of a route of this server, which stops with it",
	StagingCert:     "the certificate of this host comes from the staging servers of Let's Encrypt, which nothing trusts: turn staging off in the settings",
	UntrustedCert:   "the certificate of this host is not valid, or not trusted",
	NotLocal:        "this host does not lead to the local network, or leads to a network of Docker",
	NetworksUnknown: "Docker does not answer, and its networks have to be known to refuse them",
}

// Text says it to an Administrator, without the address; "" for no Reason.
func (r Reason) Text() string { return reasons[r] }

// Answer is what a request got.
type Answer struct {
	// Status is that of the answer; 0 when there was none.
	Status int
	// Why there was none, when it is known. An address of the internet that is
	// refused or does not answer gives no Reason: which of the two is not told.
	Why Reason
}

// OK: any 2xx.
func (a Answer) OK() bool { return a.Status >= 200 && a.Status <= 299 }

var (
	errNotLocal        = errors.New("refusing to connect to an address that is not of the local network")
	errNetworksUnknown = errors.New("the networks of Docker are not known")
)

// Options are what a Client needs.
type Options struct {
	Timeout time.Duration
	// CaddyAddr is Caddy's HTTPS listener, as host:port.
	CaddyAddr string
	// DockerNetworks lists the ranges of every network of Docker.
	DockerNetworks func(context.Context) ([]netip.Prefix, error)
	// Test is for tests only.
	Test *TestOptions
}

// TestOptions let the servers of a test, on the loopback, be reached. Nothing
// else changes.
type TestOptions struct {
	Roots *x509.CertPool
	// Allowed are reached as if they were of the right kind, port included.
	Allowed []netip.AddrPort
	// Lead tells where a "host:port" leads; whether it may be reached is still
	// decided by the Client.
	Lead func(to string) (string, error)
}

// Client makes the requests. It follows no redirect: that would take what is
// sent where nobody chose.
type Client struct {
	internet, caddy, local *http.Client
	networks               *networks
}

// New returns a Client.
func New(o Options) *Client {
	c := &Client{networks: &networks{ask: o.DockerNetworks, own: ownNetworks}}
	test := TestOptions{}
	if o.Test != nil {
		test = *o.Test
	}
	tlsConfig := func() *tls.Config { return &tls.Config{RootCAs: test.Roots, MinVersion: tls.VersionTLS12} }

	c.internet = publichttp.NewClientRefusing(o.Timeout, c.networks.known)
	if o.Test != nil {
		c.internet = publichttp.NewTestClientRefusing(o.Timeout, c.networks.known, test.Roots, test.Allowed...)
	}
	toInternet := c.internet.Transport.(*http.Transport)
	toInternet.DialContext = test.led(toInternet.DialContext)

	// Whatever the name resolves to, a route is asked to Caddy. The certificate is
	// checked against the host of the request.
	toCaddy := publichttp.NewTransport(func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: connectTimeout}).DialContext(ctx, network, o.CaddyAddr)
	}, tlsConfig())
	toLocal := publichttp.NewTransport(test.led(func(ctx context.Context, network, address string) (net.Conn, error) {
		return c.networks.dial(ctx, network, address, test.Allowed)
	}), tlsConfig())
	for _, t := range []*http.Transport{toInternet, toCaddy, toLocal} {
		// Each request opens its own: what was checked is what is used.
		t.DisableKeepAlives = true
	}
	c.caddy = &http.Client{Timeout: o.Timeout, Transport: toCaddy}
	c.local = &http.Client{Timeout: o.Timeout, Transport: toLocal}
	for _, h := range []*http.Client{c.internet, c.caddy, c.local} {
		h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	return c
}

type dialer = func(ctx context.Context, network, address string) (net.Conn, error)

func (o TestOptions) led(dial dialer) dialer {
	if o.Lead == nil {
		return dial
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		to, err := o.Lead(address)
		if err != nil {
			return nil, err
		}
		return dial(ctx, network, to)
	}
}

// Do makes a request once, to an address that was saved as being of a Place.
// hosts are those of this server at this moment. The body of the answer is
// dropped, and an error, which holds the address, is never told.
func (c *Client) Do(req *http.Request, saved Place, hosts Hosts) Answer {
	place, why := hosts.now(req.URL, saved)
	if why != "" {
		return Answer{Why: why}
	}
	by := c.internet
	switch place {
	case OwnRoute:
		by = c.caddy
	case LocalNetwork:
		by = c.local
	}
	if req.URL.Scheme != "https" && (place != LocalNetwork || req.URL.Scheme != "http") {
		return Answer{}
	}
	resp, err := by.Do(req)
	if err != nil {
		if place == OwnRoute || place == LocalNetwork {
			return Answer{Why: reasonOf(err)}
		}
		return Answer{}
	}
	defer resp.Body.Close()
	_, _ = io.CopyN(io.Discard, resp.Body, maxAnswer)
	return Answer{Status: resp.StatusCode}
}

func reasonOf(err error) Reason {
	var refused *tls.CertificateVerificationError
	switch {
	case errors.Is(err, errNotLocal):
		return NotLocal
	case errors.Is(err, errNetworksUnknown):
		return NetworksUnknown
	case errors.As(err, &refused):
		if len(refused.UnverifiedCertificates) > 0 && certs.Staging(refused.UnverifiedCertificates[0]) {
			return StagingCert
		}
		return UntrustedCert
	}
	return ""
}

// dial connects to an address of the local network. Control is called with the
// address the name resolved to, for each connection: a name that changes its
// address (DNS rebinding) does not help.
func (n *networks) dial(ctx context.Context, network, address string, allowed []netip.AddrPort) (net.Conn, error) {
	refused, err := n.refused(ctx)
	if err != nil {
		return nil, err
	}
	d := &net.Dialer{
		Timeout: connectTimeout,
		Control: func(_, address string, _ syscall.RawConn) error {
			to, err := netip.ParseAddrPort(address)
			if err != nil || !mayReach(to.Addr(), refused, slices.Contains(allowed, to)) {
				return fmt.Errorf("%w: %s", errNotLocal, address)
			}
			return nil
		},
	}
	return d.DialContext(ctx, network, address)
}

// mayReach tells whether an address is of the local network and of none of the
// refused ones. asLocal is for the servers of the tests.
func mayReach(ip netip.Addr, refused []netip.Prefix, asLocal bool) bool {
	ip = ip.Unmap()
	return (asLocal || validate.IsLocalNetwork(ip)) && !slices.ContainsFunc(refused, func(p netip.Prefix) bool { return p.Contains(ip) })
}
