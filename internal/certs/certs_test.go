package certs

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
	"net"
	"testing"
	"time"
)

type pki struct {
	root    *x509.Certificate
	rootKey *ecdsa.PrivateKey
	pool    *x509.CertPool
}

func newPKI(t *testing.T, cn string) *pki {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn, Organization: []string{"Test"}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	root, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(root)
	return &pki{root: root, rootKey: key, pool: pool}
}

func (p *pki) leaf(t *testing.T, names []string, notAfter time.Time) tls.Certificate {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: names[0]},
		DNSNames: names, NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, p.root, &key.PublicKey, p.rootKey)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func serve(t *testing.T, cert tls.Certificate) string {
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) { _ = c.(*tls.Conn).Handshake(); c.Close() }(c)
		}
	}()
	return ln.Addr().String()
}

func TestTrustedWildcard(t *testing.T) {
	p := newPKI(t, "Root")
	addr := serve(t, p.leaf(t, []string{"*.example.com", "example.com"}, time.Now().Add(60*24*time.Hour)))
	c := NewChecker(addr)
	c.Roots = p.pool
	st := c.Check(context.Background(), "app.example.com")
	if !st.OK || !st.Trusted || !st.Wildcard || st.Staging || st.DaysLeft < 58 {
		t.Fatalf("%+v", st)
	}
}

func TestStagingIsReportedButAccepted(t *testing.T) {
	p := newPKI(t, "(STAGING) Pretend Pear X1")
	addr := serve(t, p.leaf(t, []string{"app.example.com"}, time.Now().Add(24*time.Hour)))
	st := NewChecker(addr).Check(context.Background(), "app.example.com") // system roots: untrusted
	if !st.OK || st.Trusted || !st.Staging {
		t.Fatalf("%+v", st)
	}
}

func TestWrongHostAndUntrusted(t *testing.T) {
	p := newPKI(t, "Root")
	addr := serve(t, p.leaf(t, []string{"other.example.com"}, time.Now().Add(24*time.Hour)))
	st := NewChecker(addr).Check(context.Background(), "app.example.com")
	if st.OK || st.Error == "" {
		t.Fatalf("%+v", st)
	}
}

func TestUnreachable(t *testing.T) {
	st := NewChecker("127.0.0.1:1").Check(context.Background(), "app.example.com")
	if st.OK || st.Error == "" {
		t.Fatalf("%+v", st)
	}
}

func TestCheckAllDedupesAndSorts(t *testing.T) {
	p := newPKI(t, "Root")
	addr := serve(t, p.leaf(t, []string{"*.example.com"}, time.Now().Add(24*time.Hour)))
	c := NewChecker(addr)
	c.Roots = p.pool
	out := c.CheckAll(context.Background(), []string{"b.example.com", "a.example.com", "b.example.com"})
	if len(out) != 2 || out[0].Host != "a.example.com" {
		t.Fatalf("%+v", out)
	}
}

func TestLateUnderASixthOfTheLifetime(t *testing.T) {
	issued := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	const day = 24 * time.Hour
	for _, c := range []struct{ lifetime, limit time.Duration }{
		{90 * day, 15 * day},
		{64 * day, 10*day + 16*time.Hour},
		{45 * day, 7*day + 12*time.Hour},
		{6 * day, day},
	} {
		st := Status{NotBefore: issued, NotAfter: issued.Add(c.lifetime)}
		for left, want := range map[time.Duration]bool{c.limit + time.Second: false, c.limit: false, c.limit - time.Second: true, 0: true, -day: true} {
			if got := st.LateAt(st.NotAfter.Add(-left)); got != want {
				t.Errorf("a certificate of %v with %v left: late %v, want %v", c.lifetime, left, got, want)
			}
		}
	}
	if (Status{}).LateAt(issued) {
		t.Error("a host without a certificate has none that is late")
	}
}

func TestAHostWithoutACertificateIsNotCaddyDown(t *testing.T) {
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return nil, errors.New("none") }})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _ = c.(*tls.Conn).Handshake(); c.Close() }()
		}
	}()
	if st := NewChecker(ln.Addr().String()).Check(t.Context(), "app.example.com"); st.Error == "" || st.NoAnswer {
		t.Errorf("no certificate: %+v", st)
	}
	if st := NewChecker("127.0.0.1:1").Check(t.Context(), "app.example.com"); st.Error == "" || !st.NoAnswer {
		t.Errorf("nothing listens: %+v", st)
	}
}
