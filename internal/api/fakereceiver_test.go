package api

import (
	"context"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/publichttp"
	"github.com/photonring/marineris-server/internal/webhooks"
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

// client is the real client, which may reach this server too, by its name.
// What a name leads to is given here; whether it may be reached is still the
// real client's to decide.
func (f *fakeReceiver) client() *webhooks.Client {
	roots := x509.NewCertPool()
	roots.AddCert(f.Certificate())
	addr := f.Listener.Addr().String()
	c := publichttp.NewTestClient(5*time.Second, roots, netip.MustParseAddrPort(addr))
	tr := c.Transport.(*http.Transport)
	dial := tr.DialContext
	tr.DialContext = func(ctx context.Context, network, to string) (net.Conn, error) {
		f.mu.Lock()
		real, known := f.names[to]
		f.mu.Unlock()
		switch {
		case known:
			to = real
		case to == receiverHost+":443":
			to = addr
		default:
			return nil, &net.DNSError{Err: "no such host", Name: to, IsNotFound: true}
		}
		return dial(ctx, network, to)
	}
	return webhooks.NewWithHTTP(c)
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
