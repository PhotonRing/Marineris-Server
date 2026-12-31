package api

import (
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/outbound"
)

// receiverHost is the name the fake receiver answers to. Its certificate
// holds *.example.com.
const receiverHost = "hooks.example.com"

// received is a message a webhook got.
type received struct {
	Method, URI, Host string
	Header            http.Header
	Body              string
}

// fakeReceiver is an app on the internet that gets the messages of webhooks,
// over HTTPS.
type fakeReceiver struct {
	*httptest.Server

	mu  sync.Mutex
	got []received
	// all are those that messages took too.
	all []received
	// answer replaces the 204 it answers.
	answer http.HandlerFunc
	// names are the other names the server knows, with where they lead.
	names map[string]string
}

func newFakeReceiver(t *testing.T) *fakeReceiver {
	t.Helper()
	f := &fakeReceiver{names: map[string]string{}}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.got = append(f.got, received{Method: r.Method, URI: r.RequestURI, Host: r.Host, Header: r.Header.Clone(), Body: string(body)})
		f.all = append(f.all, f.got[len(f.got)-1])
		answer := f.answer
		f.mu.Unlock()
		if answer != nil {
			answer(w, r)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(f.Close)
	return f
}

// outbound is the real client, which may reach this server too, by its name. It
// also stands for Caddy: a request to a route of the server arrives here, whatever
// its host. What a name leads to is given here; whether it may be reached is still
// the real client's to decide.
func (f *fakeReceiver) outbound(d *fakeDocker) *outbound.Client {
	roots := x509.NewCertPool()
	roots.AddCert(f.Certificate())
	addr := f.Listener.Addr().String()
	return outbound.New(outbound.Options{Timeout: 5 * time.Second, CaddyAddr: addr, DockerNetworks: docker.SubnetsOf(d.Networks), Test: &outbound.TestOptions{
		Roots: roots, Allowed: []netip.AddrPort{netip.MustParseAddrPort(addr)},
		Lead: func(to string) (string, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if real, known := f.names[to]; known {
				return real, nil
			}
			if to == receiverHost+":443" {
				return addr, nil
			}
			return "", &net.DNSError{Err: "no such host", Name: to, IsNotFound: true}
		},
	}})
}

// leads makes a name lead to an address.
func (f *fakeReceiver) leads(name, to string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.names[name] = to
}

// answers sets what it answers from now on.
func (f *fakeReceiver) answers(h http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answer = h
}

// messages returns the messages received since the last time.
func (f *fakeReceiver) messages() []received {
	f.mu.Lock()
	defer f.mu.Unlock()
	got := f.got
	f.got = nil
	return got
}
