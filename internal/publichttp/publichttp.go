// Package publichttp makes the HTTP client for addresses that someone typed or
// that another server named: it reaches public IP addresses only, whatever the
// name resolves to, and follows a few redirects, over HTTPS only.
package publichttp

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"syscall"
	"time"
)

const (
	maxRedirects   = 3
	maxHeaderBytes = 64 << 10
)

// ErrNotPublic is wrapped by the error of a connection refused because it
// would leave the internet: this server, its networks, the local network.
var ErrNotPublic = errors.New("refusing to connect to non-public address")

// notPublic are the ranges that netip.Addr has no method for.
var notPublic = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b:1::/48"), // NAT64 inside a network
}

// nat64 holds an IPv4 address in its last four bytes: a gateway connects to it.
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

// reached is the address that a connection to ip leads to, without a zone: no
// range contains an address that has one.
func reached(ip netip.Addr) netip.Addr {
	ip = ip.Unmap().WithZone("")
	if nat64.Contains(ip) {
		b := ip.As16()
		ip = netip.AddrFrom4([4]byte(b[12:]))
	}
	return ip
}

func within(ranges []netip.Prefix, ip netip.Addr) bool {
	return slices.ContainsFunc(ranges, func(p netip.Prefix) bool { return p.Contains(ip) })
}

func isPublic(ip netip.Addr) bool {
	ip = reached(ip)
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	return !within(notPublic, ip)
}

// NewClient returns a client whose requests, redirects and body included, take
// at most timeout. The caller checks that the first URL is HTTPS.
func NewClient(timeout time.Duration) *http.Client { return newClient(timeout, nil, nil, nil) }

// NewClientRefusing is NewClient, but it does not reach the ranges that refused
// gives either: it is asked for them at each connection. IPv4 ranges are written as
// IPv4.
func NewClientRefusing(timeout time.Duration, refused func() []netip.Prefix) *http.Client {
	return newClient(timeout, refused, nil, nil)
}

// NewTestClient is NewClient for tests, whose servers listen on the loopback
// with a certificate of their own: it trusts roots, and may also reach the
// allowed addresses, port included. Nothing else changes.
func NewTestClient(timeout time.Duration, roots *x509.CertPool, allowed ...netip.AddrPort) *http.Client {
	return NewTestClientRefusing(timeout, nil, roots, allowed...)
}

// NewTestClientRefusing is NewClientRefusing for tests, as NewTestClient. An allowed
// address of a refused range is not reached.
func NewTestClientRefusing(timeout time.Duration, refused func() []netip.Prefix, roots *x509.CertPool, allowed ...netip.AddrPort) *http.Client {
	return newClient(timeout, refused, &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, allowed)
}

func newClient(timeout time.Duration, refused func() []netip.Prefix, tlsConfig *tls.Config, allowed []netip.AddrPort) *http.Client {
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
		// Called with the address the name resolved to, for each connection: a
		// name that changes its address (DNS rebinding) does not help.
		Control: func(_, address string, _ syscall.RawConn) error {
			to, err := netip.ParseAddrPort(address)
			if err != nil || !isPublic(to.Addr()) && !slices.Contains(allowed, to) {
				return fmt.Errorf("%w %s", ErrNotPublic, address)
			}
			if refused != nil && within(refused(), reached(to.Addr())) {
				return fmt.Errorf("%w %s", ErrNotPublic, address)
			}
			return nil
		},
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: NewTransport(dialer.DialContext, tlsConfig),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "https" {
				return errors.New("redirect to a non-HTTPS URL")
			}
			return nil
		},
	}
}

// NewTransport has the limits of these clients, for connections that dial makes:
// where they may lead is dial's to decide. No proxy of the environment is used.
func NewTransport(dial func(ctx context.Context, network, address string) (net.Conn, error), tlsConfig *tls.Config) *http.Transport {
	return &http.Transport{
		Proxy:                  nil,
		DialContext:            dial,
		TLSClientConfig:        tlsConfig,
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  10 * time.Second,
		MaxResponseHeaderBytes: maxHeaderBytes,
		MaxIdleConns:           2,
		IdleConnTimeout:        90 * time.Second,
	}
}
