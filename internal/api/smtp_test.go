package api

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	smtpHost     = "smtp.example.com"
	smtpUser     = "server@example.com"
	smtpPassword = "s3cret-Smtp-Pa55!"
)

// smtpServer is a small SMTP server for smtpHost, over implicit TLS or
// STARTTLS, with a certificate of its own.
type smtpServer struct {
	addr  string
	roots *x509.CertPool
	cert  tls.Certificate

	// How it behaves, set before the first connection.
	implicit   bool // TLS from the first byte
	noStartTLS bool // does not offer STARTTLS
	silent     bool // accepts connections and never speaks
	mechanisms string

	mu       sync.Mutex
	plain    []string // what clients sent before TLS
	messages []string // "to\nheaders and body"
}

func newSMTPServer(t *testing.T, setUp func(*smtpServer)) *smtpServer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: smtpHost}, DNSNames: []string{smtpHost},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	s := &smtpServer{roots: x509.NewCertPool(), cert: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, mechanisms: "PLAIN LOGIN"}
	s.roots.AddCert(leaf)
	setUp(s)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.addr = ln.Addr().String()
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Go(func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
				s.serve(conn)
			})
		}
	})
	t.Cleanup(func() { ln.Close(); wg.Wait() })
	return s
}

// dial reaches the server whatever the address: smtpHost does not resolve.
func (s *smtpServer) dial(ctx context.Context, network, _ string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, network, s.addr)
}

func (s *smtpServer) serve(conn net.Conn) {
	if s.silent {
		_, _ = bufio.NewReader(conn).ReadString('\n')
		return
	}
	secure := s.implicit
	if secure {
		conn = tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{s.cert}, MinVersion: tls.VersionTLS12})
	}
	r := bufio.NewReader(conn)
	say := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
	read := func() (string, bool) {
		line, err := r.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		if !secure {
			s.mu.Lock()
			s.plain = append(s.plain, line)
			s.mu.Unlock()
		}
		return line, err == nil
	}
	unb64 := func(v string) string { b, _ := base64.StdEncoding.DecodeString(v); return string(b) }
	login := func(user, password string) {
		if user == smtpUser && password == smtpPassword {
			say("235 2.7.0 accepted")
			return
		}
		// Some servers repeat what they received.
		say("535 5.7.8 bad credentials: " + password + " " + base64.StdEncoding.EncodeToString([]byte(password)))
	}
	to := ""
	say("220 " + smtpHost + " ready")
	for {
		line, more := read()
		if !more {
			return
		}
		switch verb := strings.ToUpper(strings.SplitN(line, " ", 2)[0]); verb {
		case "EHLO", "HELO":
			say("250-" + smtpHost)
			if !secure && !s.noStartTLS {
				say("250-STARTTLS")
			}
			say("250 AUTH " + s.mechanisms)
		case "STARTTLS":
			say("220 go ahead")
			conn = tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{s.cert}, MinVersion: tls.VersionTLS12})
			r, secure = bufio.NewReader(conn), true
		case "AUTH":
			f := strings.Fields(line)
			if strings.EqualFold(f[1], "LOGIN") {
				say("334 " + base64.StdEncoding.EncodeToString([]byte("Username:")))
				user, _ := read()
				say("334 " + base64.StdEncoding.EncodeToString([]byte("Password:")))
				password, _ := read()
				login(unb64(user), unb64(password))
				continue
			}
			p := strings.Split(unb64(f[2]), "\x00")
			login(p[1], p[2])
		case "RCPT":
			to = strings.Trim(line[len("RCPT TO:"):], "<> ")
			say("250 ok")
		case "DATA":
			say("354 go on")
			var b strings.Builder
			for {
				l, more := read()
				if !more || l == "." {
					break
				}
				b.WriteString(l + "\n")
			}
			s.mu.Lock()
			s.messages = append(s.messages, to+"\n"+b.String())
			s.mu.Unlock()
			say("250 queued")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (s *smtpServer) received() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.messages...)
}

func (s *smtpServer) beforeTLS() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.plain, "\n")
}
