package api

import (
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/publichttp"
	"github.com/photonring/marineris-server/internal/release"
)

// fakeGitHub is what the server's real client asks for the latest release, over
// HTTPS.
type fakeGitHub struct {
	*httptest.Server

	mu     sync.Mutex
	status int
	answer string
	// asked are the requests received, whole.
	asked []string
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{status: http.StatusNotFound}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		dump, err := httputil.DumpRequest(r, true)
		if err != nil {
			t.Error(err)
		}
		f.asked = append(f.asked, string(dump))
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(f.answer))
	}))
	t.Cleanup(f.Close)
	return f
}

// client is the real client, which may reach this server too.
func (f *fakeGitHub) client() *release.Client {
	roots := x509.NewCertPool()
	roots.AddCert(f.Certificate())
	return release.NewWithHTTP(publichttp.NewTestClient(5*time.Second, roots, netip.MustParseAddrPort(f.Listener.Addr().String())), f.URL)
}

// answers sets what it answers from now on.
func (f *fakeGitHub) answers(status int, answer string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.answer = status, answer
}

// requests returns the requests received since the last time.
func (f *fakeGitHub) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	asked := f.asked
	f.asked = nil
	return asked
}
