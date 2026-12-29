package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/certs"
)

const day = 24 * time.Hour

// caddyTLS stands for Caddy's TLS side. As the real one, it answers with an
// alert for a host without a certificate.
type caddyTLS struct {
	t    *testing.T
	addr string
	ln   net.Listener

	mu    sync.Mutex
	certs map[string]*tls.Certificate // by host
	held  chan struct{}               // no handshake ends before it is closed
	asked int
}

// certified is a server with the domain example.com, whose certificates the test gives.
type certified struct {
	*measured
	tls *caddyTLS
}

func newCertified(t *testing.T, hosts ...string) *certified {
	t.Helper()
	m := &certified{measured: newMeasured(t), tls: &caddyTLS{t: t, certs: map[string]*tls.Certificate{}}}
	mustDo(t, m.admin, "POST", "/api/domains", map[string]any{"name": "example.com"})
	for _, host := range hosts {
		m.serves(host)
	}
	m.tls.start("127.0.0.1:0")
	m.srv.Certs = certs.NewChecker(m.tls.addr)
	m.srv.Certs.Now = func() time.Time { return m.at }
	return m
}

// serves adds a route, and gives its id.
func (m *certified) serves(host string) any {
	m.t.Helper()
	return mustDo(m.t, m.admin, "POST", "/api/routes", map[string]any{"name": strings.Split(host, ".")[0], "host": host, "kind": "external",
		"target": map[string]any{"url": "http://192.0.2.10:8080"}, "enabled": true, "auth": "none"}).Body["id"]
}

func (c *caddyTLS) start(addr string) {
	c.t.Helper()
	ln, err := tls.Listen("tcp", addr, &tls.Config{GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		c.mu.Lock()
		c.asked++
		cert, held := c.certs[hello.ServerName], c.held
		c.mu.Unlock()
		if held != nil {
			<-held
		}
		if cert == nil {
			return nil, errors.New("no certificate")
		}
		return cert, nil
	}})
	if err != nil {
		c.t.Fatal(err)
	}
	c.ln, c.addr = ln, ln.Addr().String()
	c.t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _ = conn.(*tls.Conn).Handshake(); conn.Close() }()
		}
	}()
}

// has gives hosts one certificate with these names; none without a lifetime.
func (c *caddyTLS) has(names string, lifetime time.Duration, ends time.Time, hosts ...string) {
	c.t.Helper()
	var cert *tls.Certificate
	if lifetime > 0 {
		key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: strings.Fields(names), NotBefore: ends.Add(-lifetime), NotAfter: ends}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		if err != nil {
			c.t.Fatal(err)
		}
		cert = &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, host := range hosts {
		c.certs[host] = cert
	}
}

func (c *caddyTLS) handshakes() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.asked
}

// check makes a round this long after the last one, and the next, which tells
// what the check begun by the first found.
func (m *certified) check(after time.Duration) {
	m.t.Helper()
	m.round(after)
	m.srv.Wait()
	m.round(10 * time.Second)
}

func says(level, names, rest string) string {
	return fmt.Sprintf("%s The certificate of %s %s.", level, names, rest)
}

const shouldBe = "should have been renewed: it ends on "

func TestALateCertificateIsAnAlertUntilItIsRenewed(t *testing.T) {
	t.Parallel()
	const app = "app.example.com"
	m := newCertified(t, app)
	ends := m.at.Add(16 * day) // 2027-01-09 10:00
	m.tls.has(app, 90*day, ends, app)
	for _, step := range []struct {
		left          time.Duration
		want, changes string
	}{
		{15*day + time.Hour, "", ""},
		{15*day - time.Hour, says("warning", app, shouldBe+"9 January 2027"), "opened"},
		{7*day + time.Hour, says("warning", app, shouldBe+"9 January 2027"), ""},
		{7*day - time.Hour, says("critical", app, shouldBe+"9 January 2027"), "rose"},
		{-time.Hour, says("critical", app, "was not renewed: it expired on 9 January 2027"), ""},
	} {
		m.check(ends.Add(-step.left).Sub(m.at))
		var want []string
		if step.want != "" {
			want = []string{step.want}
		}
		m.wantAlerts(fmt.Sprintf("%v left", step.left), want...)
		if got := m.changes(); got != step.changes {
			t.Errorf("%v left: told %q, want %q", step.left, got, step.changes)
		}
	}
	if link := m.openAlerts()[0]["link"]; link != "/domains" {
		t.Errorf("leads to %v", link)
	}
	m.tls.has(app, 90*day, m.at.Add(90*day), app)
	m.check(time.Hour)
	m.wantAlerts("renewed")
}

func TestAShortCertificateIsLateByItsOwnLifetime(t *testing.T) {
	t.Parallel()
	m := newCertified(t, "a.example.com", "b.example.com", "c.example.com")
	// 6 days: a third is 2 days, a sixth 1 day.
	m.tls.has("a.example.com", 6*day, m.at.Add(30*time.Hour), "a.example.com")
	m.tls.has("b.example.com", 6*day, m.at.Add(23*time.Hour), "b.example.com")
	m.tls.has("c.example.com", 64*day, m.at.Add(11*day), "c.example.com")
	m.check(0)
	m.wantAlerts("one of three", says("critical", "b.example.com", shouldBe+"25 December 2026"))

	// The pages say the same.
	var page []certs.Status
	if err := json.Unmarshal(mustDo(t, m.admin, "GET", "/api/certificates", nil).Raw, &page); err != nil {
		t.Fatal(err)
	}
	var late []string
	for _, c := range page {
		if c.Late {
			late = append(late, c.Host)
		}
	}
	if !slices.Equal(late, []string{"b.example.com"}) {
		t.Errorf("late on the pages: %v", late)
	}
}

func TestAWildcardIsOneAlertForItsHosts(t *testing.T) {
	t.Parallel()
	hosts := []string{"a.example.com", "b.example.com", "c.example.com"}
	m := newCertified(t, hosts...)
	m.tls.has("*.example.com", 90*day, m.at.Add(10*day), hosts...)
	m.check(0)
	late := says("warning", "*.example.com", shouldBe+"3 January 2027")
	m.wantAlerts("three hosts", late)

	// One host now has its own; then the others too.
	m.tls.has("a.example.com", 90*day, m.at.Add(80*day), "a.example.com")
	m.check(time.Hour)
	m.wantAlerts("two hosts", late)
	// The portal and the web interface too: without one, they could still be
	// waiting for the wildcard.
	for _, host := range append(hosts[1:], "auth.example.com", uiHost) {
		m.tls.has(host, 90*day, m.at.Add(80*day), host)
	}
	m.check(time.Hour)
	m.wantAlerts("no longer used")
}

func TestTheCertificateOfADeletedRouteClosesItsAlert(t *testing.T) {
	t.Parallel()
	m := newCertified(t, "other.example.com") // never got one
	id := m.serves("app.example.com")
	m.tls.has("app.example.com", 90*day, m.at.Add(10*day), "app.example.com")
	m.check(0)
	m.wantAlerts("late", says("warning", "app.example.com", shouldBe+"3 January 2027"))
	mustDo(t, m.admin, "DELETE", fmt.Sprintf("/api/routes/%v", id), nil)
	m.check(time.Hour)
	m.wantAlerts("no longer used")
}

func TestCertificatesAreNotJudgedWithoutAnAnswer(t *testing.T) {
	t.Parallel()
	const app = "app.example.com"
	m := newCertified(t, app)
	m.tls.has(app, 90*day, m.at.Add(10*day), app)
	late := says("warning", app, shouldBe+"3 January 2027")

	// Caddy starts after Marineris: no need to wait an hour.
	m.tls.ln.Close()
	m.check(0)
	m.wantAlerts("Caddy is down")
	m.tls.start(m.tls.addr)
	m.check(time.Minute)
	m.wantAlerts("Caddy is up", late)

	m.tls.ln.Close()
	m.check(time.Hour)
	m.wantAlerts("Caddy is down again", late)

	// It answers, without the certificate: nothing says that it was renewed.
	m.tls.start(m.tls.addr)
	m.tls.has("", 0, time.Time{}, app)
	m.check(time.Minute)
	m.wantAlerts("not served", late)
	if got := m.changes(); got != "opened" {
		t.Errorf("told %q", got)
	}
}

func TestCertificatesAreCheckedEveryHourAndAtTheStart(t *testing.T) {
	t.Parallel()
	const app = "app.example.com"
	m := newCertified(t, app)
	m.tls.has(app, 90*day, m.at.Add(80*day), app)
	m.check(0)
	first := m.tls.handshakes()
	if first == 0 {
		t.Fatal("not checked at the first round")
	}
	m.check(59 * time.Minute)
	if n := m.tls.handshakes(); n != first {
		t.Errorf("%d handshakes within the hour, want %d", n, first)
	}
	m.check(time.Minute)
	if n := m.tls.handshakes(); n != 2*first {
		t.Errorf("%d handshakes after an hour, want %d", n, 2*first)
	}
	m.restartMarineris()
	m.check(10 * time.Second)
	if n := m.tls.handshakes(); n != 3*first {
		t.Errorf("%d handshakes after a restart, want %d", n, 3*first)
	}
}

func TestTheRoundsDoNotWaitForTheHandshakes(t *testing.T) {
	t.Parallel()
	const app = "app.example.com"
	m := newCertified(t, app)
	m.tls.has(app, 90*day, m.at.Add(10*day), app)
	held := make(chan struct{})
	m.tls.held = held
	m.round(0)
	m.disk("", 91) // its Alert opens while the handshake is held
	m.wantAlerts("held", "warning "+dataDisk+" is 91 % full.")
	close(held)
	m.srv.Wait()
	m.disk("", 50)
	m.wantAlerts("answered", says("warning", app, shouldBe+"3 January 2027"))
}
