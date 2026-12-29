package outbound

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

func prefixes(s ...string) (out []netip.Prefix) {
	for _, p := range s {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}

func TestTheLocalNetworkIsNeitherDockerNorTheServer(t *testing.T) {
	refused := unmapped(prefixes("172.17.0.0/16", "192.168.96.0/20", "fd42:4110:6713::/64", "::ffff:10.9.0.0/112"))
	for _, ip := range []string{"192.168.1.10", "10.0.0.5", "172.16.0.1", "172.31.255.254", "100.64.0.1", "100.127.255.254", "fd00::1", "::ffff:192.168.1.10"} {
		if !mayReach(netip.MustParseAddr(ip), refused, false) {
			t.Errorf("%s is refused", ip)
		}
	}
	for _, ip := range []string{
		"172.17.0.1", "172.17.255.2", "::ffff:172.17.0.2", "192.168.100.2", "fd42:4110:6713::2", "10.9.0.4", // Docker's
		"127.0.0.1", "::1", "::ffff:127.0.0.1", "0.0.0.0", "::", "::127.0.0.1",
		"169.254.169.254", "::ffff:169.254.169.254", "fe80::1", "fe80::1%eth0", "fd00::1%eth0",
		"1.1.1.1", "100.128.0.1", "2606:4700::1111", "172.32.0.1", "192.0.0.8", "198.18.0.1",
		"224.0.0.1", "ff02::1", "255.255.255.255", "64:ff9b::192.168.1.10", "64:ff9b:1::192.168.1.10", "2002:c0a8:10a::1",
	} {
		if mayReach(netip.MustParseAddr(ip), refused, false) {
			t.Errorf("%s is reached", ip)
		}
	}
	// What a test allows does not make up for a refused network.
	if mayReach(netip.MustParseAddr("172.17.0.2"), refused, true) {
		t.Error("an allowed address of Docker's networks is reached")
	}
	var none netip.Addr
	if mayReach(none, nil, false) {
		t.Error("no address at all is reached")
	}
}

func TestTheLastKnownNetworksAreRefusedWhileDockerDoesNotAnswer(t *testing.T) {
	var answer []netip.Prefix
	var failure error
	asked := 0
	n := &networks{
		ask: func(context.Context) ([]netip.Prefix, error) { asked++; return answer, failure },
		own: func() ([]netip.Prefix, error) { return prefixes("10.200.0.0/24"), nil },
	}
	c := &Client{networks: n}
	expect := func(what, want string) {
		t.Helper()
		got, err := n.refused(t.Context())
		var all []string
		for _, p := range got {
			all = append(all, p.String())
		}
		if s := strings.Join(all, " "); s != want || (err != nil) != (want == "") || err != nil && !errors.Is(err, errNetworksUnknown) {
			t.Errorf("%s: %q %v, want %q", what, s, err, want)
		}
	}
	failure = errors.New("no Docker")
	expect("no list yet", "")
	answer, failure = nil, nil
	expect("an answer without a network", "")
	at := time.Now()
	answer = prefixes("172.17.0.0/16")
	c.Learn(t.Context(), at)
	failure = errors.New("no Docker")
	expect("Docker stopped answering", "10.200.0.0/24 172.17.0.0/16")
	answer, failure = prefixes("172.17.0.0/16", "172.18.0.0/16"), nil
	expect("a network was added", "10.200.0.0/24 172.17.0.0/16 172.18.0.0/16")

	asked = 0
	c.Learn(t.Context(), at.Add(30*time.Second))
	if asked != 0 {
		t.Error("Docker is asked at each round")
	}
	c.Learn(t.Context(), at.Add(time.Minute))
	c.Learn(t.Context(), at.Add(-time.Hour)) // the clock was set back
	if asked != 2 {
		t.Errorf("asked %d times", asked)
	}
	n.own = func() ([]netip.Prefix, error) { return nil, errors.New("unreadable") }
	expect("its own networks cannot be read", "")
}

var served = Hosts{
	Reserved: map[string]bool{"marineris.example.com": true, "auth.example.com": true},
	Routes: []*store.Route{
		{Host: "ntfy.example.com", Auth: store.AuthNone, Enabled: true},
		{Host: "signed.example.com", Auth: store.AuthAuthelia, Enabled: true},
		{Host: "family.example.com", Auth: store.AuthRestricted, Enabled: true},
		{Host: "off.example.com", Auth: store.AuthNone},
		{Host: "parts.example.com", PathPrefix: "/open", Auth: store.AuthNone, Enabled: true},
		{Host: "parts.example.com", PathPrefix: "/open/not", Auth: store.AuthAuthelia, Enabled: true},
		{Host: "parts.example.com", PathPrefix: "/off", Auth: store.AuthNone},
	},
}

func TestThePlaceOfAnAddressWhenItIsTyped(t *testing.T) {
	for _, tc := range []struct {
		address string
		local   bool
		want    Place
		refusal string
	}{
		{"https://ntfy.sh/a", false, Internet, ""},
		{"https://ntfy.example.com/a", false, OwnRoute, ""},
		{"https://NTFY.example.com:443/a", false, OwnRoute, ""},
		{"https://ntfy.example.com:8443/a", false, Internet, ""},
		{"https://family.example.com/a", false, OwnRoute, ""}, // the test says why it fails
		{"https://off.example.com/a", false, Internet, ""},
		{"https://marineris.example.com/a", false, "", "web interface"},
		{"https://Marineris.example.com:8443/a", false, "", "web interface"},
		{"https://auth.example.com/", false, "", "web interface"},
		{"http://auth.example.com/", true, "", "web interface"},
		{"http://nas/", true, LocalNetwork, ""},
		{"http://192.168.1.10/", true, LocalNetwork, ""},
		{"https://ntfy.example.com/a", true, "", "is on a route of this server"},
	} {
		got, err := served.Place(tc.address, tc.local)
		if got != tc.want || (err != nil) != (tc.refusal != "") || err != nil && !strings.Contains(err.Error(), tc.refusal) {
			t.Errorf("%s, local %v: %q %v", tc.address, tc.local, got, err)
		}
	}
	for _, address := range []string{"https://ntfy.example.com/a", "https://off.example.com:8443/a", "http://off.example.com/"} {
		for _, local := range []bool{false, true} {
			if got, err := served.RefusingRoutes().Place(address, local); err == nil {
				t.Errorf("%s, local %v: %s although routes are refused", address, local, got)
			}
		}
	}
	if got, err := served.RefusingRoutes().Place("https://hc-ping.com/a", false); got != Internet || err != nil {
		t.Errorf("the internet, without routes: %s %v", got, err)
	}
}

func TestThePlaceOfASavedAddressIsJudgedAgain(t *testing.T) {
	for _, tc := range []struct {
		address string
		saved   Place
		want    Place
		why     Reason
	}{
		{"https://ntfy.sh/a", Internet, Internet, ""},
		{"https://ntfy.sh/a", "", Internet, ""},
		{"https://ntfy.example.com/a", OwnRoute, OwnRoute, ""},
		{"https://ntfy.example.com/a", Internet, OwnRoute, ""}, // the route came later
		{"https://signed.example.com/a", OwnRoute, OwnRoute, RouteNotPublic},
		{"https://family.example.com/a", OwnRoute, OwnRoute, RouteNotPublic},
		{"https://family.example.com/a", Internet, OwnRoute, RouteNotPublic},
		{"https://off.example.com/a", OwnRoute, OwnRoute, RouteOff},
		{"https://gone.example.com/a", OwnRoute, OwnRoute, RouteGone},
		{"https://parts.example.com/open", OwnRoute, OwnRoute, ""},
		{"https://parts.example.com/Open/a", OwnRoute, OwnRoute, ""},
		{"https://parts.example.com/open/not/a", OwnRoute, OwnRoute, RouteNotPublic},
		{"https://parts.example.com/open/x/../not/a", OwnRoute, OwnRoute, RouteNotPublic},
		{"https://parts.example.com/opened", OwnRoute, OwnRoute, NoRouteForPath},
		{"https://parts.example.com", OwnRoute, OwnRoute, NoRouteForPath},
		{"https://parts.example.com/off/a", OwnRoute, OwnRoute, RouteOff},
		{"https://marineris.example.com/a", Internet, Internet, ReservedHost},
		{"https://auth.example.com/a", OwnRoute, OwnRoute, ReservedHost},
		{"http://auth.example.com/a", LocalNetwork, LocalNetwork, ReservedHost},
		{"http://nas/a", LocalNetwork, LocalNetwork, ""},
	} {
		u, _ := url.Parse(tc.address)
		if got, why := served.now(u, tc.saved); got != tc.want || why != tc.why {
			t.Errorf("%s, saved as %q: %q %q", tc.address, tc.saved, got, why)
		}
		if got := served.Now(tc.address, tc.saved); got != tc.want {
			t.Errorf("%s, saved as %q: shown as %q", tc.address, tc.saved, got)
		}
	}
	for _, saved := range []Place{Internet, OwnRoute, LocalNetwork} {
		u, _ := url.Parse("https://ntfy.example.com/a")
		if _, why := served.RefusingRoutes().now(u, saved); why != RouteRefused {
			t.Errorf("a route, although they are refused, saved as %s: %q", saved, why)
		}
	}
	for r := range reasons {
		if r.Text() == "" {
			t.Errorf("%s says nothing", r)
		}
	}
}

// issued is a certificate for a host, by an authority of that name.
func issued(t *testing.T, authority, host string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{Organization: []string{authority}}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: []string{host}, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := x509.ParseCertificate(caDER)
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	return tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: key}, roots
}

// A route is asked to Caddy with the name of its host, and its certificate is
// verified for that host.
func TestARouteIsAskedToCaddyWithAVerifiedCertificate(t *testing.T) {
	for _, tc := range []struct {
		name, authority, certified string
		trusted                    bool
		want                       Answer
	}{
		{"trusted", "Let's Encrypt", "ntfy.example.com", true, Answer{Status: 200}},
		{"of another host", "Let's Encrypt", "other.example.com", true, Answer{Why: UntrustedCert}},
		{"of an unknown authority", "Somebody", "ntfy.example.com", false, Answer{Why: UntrustedCert}},
		{"staging", "(STAGING) Let's Encrypt", "ntfy.example.com", false, Answer{Why: StagingCert}},
	} {
		got := 0
		caddy := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			got++
			if r.Host != "ntfy.example.com" || r.TLS.ServerName != "ntfy.example.com" {
				t.Errorf("asked for %s, %s", r.Host, r.TLS.ServerName)
			}
		}))
		cert, roots := issued(t, tc.authority, tc.certified)
		caddy.TLS = &tls.Config{Certificates: []tls.Certificate{cert}} //nolint:gosec // a test server
		caddy.Config.ErrorLog = nil
		caddy.StartTLS()
		if !tc.trusted {
			roots = x509.NewCertPool()
		}
		c := New(Options{Timeout: 5 * time.Second, CaddyAddr: caddy.Listener.Addr().String(), Test: &TestOptions{Roots: roots}})
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://ntfy.example.com/a", nil)
		if a := c.Do(req, OwnRoute, served); a != tc.want || got != a.Status/200 {
			t.Errorf("%s: %+v after %d requests", tc.name, a, got)
		}
		caddy.Close()
	}
}
