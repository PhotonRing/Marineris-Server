package publichttp

import (
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestIsPublic(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "192.168.1.1", "172.20.0.5", "169.254.169.254", "100.64.1.1", "::1", "fd00::1", "fe80::1", "0.0.0.0", "::ffff:127.0.0.1", "224.0.0.1", "192.0.0.8", "198.18.0.1", "255.255.255.255",
		"64:ff9b::127.0.0.1", "64:ff9b::10.1.2.3", "64:ff9b::a9fe:a9fe", "64:ff9b::100.64.1.1", "64:ff9b:1::1", "64:ff9b:1::1.1.1.1", "64:ff9b:1:ffff::1"} {
		if isPublic(netip.MustParseAddr(s)) {
			t.Errorf("%s considered public", s)
		}
	}
	for _, s := range []string{"1.1.1.1", "151.101.1.1", "2606:4700::1111", "64:ff9b::1.1.1.1"} {
		if !isPublic(netip.MustParseAddr(s)) {
			t.Errorf("%s considered private", s)
		}
	}
}

// server is an HTTPS server on the loopback, the certificate it needs and its
// address.
func server(t *testing.T, h http.HandlerFunc) (string, *x509.CertPool, netip.AddrPort) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	return srv.URL, roots, netip.MustParseAddrPort(srv.Listener.Addr().String())
}

func TestInternalAddressesAreRefused(t *testing.T) {
	reached := false
	url, roots, addr := server(t, func(http.ResponseWriter, *http.Request) { reached = true })
	otherPort := netip.AddrPortFrom(addr.Addr(), 1)
	byName := strings.Replace(url, "127.0.0.1", "localhost", 1)
	for what, c := range map[string]*http.Client{
		"production client":        NewClient(time.Second),
		"test client":              NewTestClient(time.Second, roots),
		"test client, other ports": NewTestClient(time.Second, roots, otherPort),
	} {
		for _, u := range []string{url, byName} {
			if _, err := c.Get(u); !errors.Is(err, ErrNotPublic) {
				t.Errorf("%s, %s: %v", what, u, err)
			}
		}
	}
	if reached {
		t.Error("the server got a request")
	}
	resp, err := NewTestClient(time.Second, roots, addr).Get(url)
	if err != nil || !reached {
		t.Fatalf("the allowed address is not reached: %v", err)
	}
	resp.Body.Close()
}

func TestTheRefusedRangesAreNotReached(t *testing.T) {
	url, roots, addr := server(t, func(http.ResponseWriter, *http.Request) {})
	var ranges []netip.Prefix
	c := NewTestClientRefusing(time.Second, func() []netip.Prefix { return ranges }, roots, addr)
	get := func() error {
		resp, err := c.Get(url)
		if err == nil {
			resp.Body.Close()
			c.CloseIdleConnections()
		}
		return err
	}
	if err := get(); err != nil {
		t.Errorf("without any: %v", err)
	}
	ranges = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
	if err := get(); !errors.Is(err, ErrNotPublic) {
		t.Errorf("of a refused range: %v", err)
	}
	ranges = []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/64"), netip.MustParsePrefix("203.0.113.0/24")}
	for ip, want := range map[string]bool{
		"2001:db8:1::2": true, "2001:db8:1::2%eth0": true, "203.0.113.9": true, "::ffff:203.0.113.9": true, "64:ff9b::203.0.113.9": true,
		"2001:db8:2::2": false, "203.0.114.9": false,
	} {
		if got := within(ranges, reached(netip.MustParseAddr(ip))); got != want {
			t.Errorf("%s: refused %v, want %v", ip, got, want)
		}
	}
}

func TestRedirects(t *testing.T) {
	url, roots, addr := server(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/http":
			http.Redirect(w, r, "http://"+r.Host+"/", http.StatusFound)
		}
	})
	c := NewTestClient(5*time.Second, roots, addr)
	for path, want := range map[string]string{"/loop": "too many redirects", "/http": "non-HTTPS"} {
		if _, err := c.Get(url + path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", path, err)
		}
	}
}
