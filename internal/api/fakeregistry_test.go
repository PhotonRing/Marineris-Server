package api

import (
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/publichttp"
	"github.com/photonring/marineris-server/internal/registry"
)

// fakeRegistry is the registry the server's real client asks, over HTTPS. It
// serves the images the engine publishes under its own host (image).
type fakeRegistry struct {
	*httptest.Server
	engine *fakeEngine

	mu sync.Mutex
	// refuses is the HTTP status it answers for an image, by name.
	refuses map[string]int
	// asked are the names it was asked for, in order.
	asked []string
	// onAsk, when set, is called at the start of every request.
	onAsk func()
}

func newFakeRegistry(t *testing.T, engine *fakeEngine) *fakeRegistry {
	t.Helper()
	f := &fakeRegistry{engine: engine, refuses: map[string]int{}}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(f.answer))
	t.Cleanup(f.Close)
	return f
}

// image is the full name of an image of this registry: "app:1" is
// "127.0.0.1:1234/app:1".
func (f *fakeRegistry) image(name string) string { return f.Listener.Addr().String() + "/" + name }

// client is the real client, which may reach this registry too.
func (f *fakeRegistry) client() *registry.Client {
	roots := x509.NewCertPool()
	roots.AddCert(f.Certificate())
	return registry.NewWithHTTP(publichttp.NewTestClient(5*time.Second, roots, netip.MustParseAddrPort(f.Listener.Addr().String())))
}

// refuse makes the registry answer this HTTP status for an image; 0 ends it.
func (f *fakeRegistry) refuse(image string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refuses[image] = status
}

// requests returns the names asked for since the last time.
func (f *fakeRegistry) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	asked := f.asked
	f.asked = nil
	return asked
}

func (f *fakeRegistry) answer(w http.ResponseWriter, r *http.Request) {
	repository, tag, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v2/"), "/manifests/")
	if !ok || r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	image := f.image(repository + ":" + tag)
	f.mu.Lock()
	f.asked = append(f.asked, image)
	status, hook := f.refuses[image], f.onAsk
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	f.engine.mu.Lock()
	p, ok := f.engine.registry[image]
	digest := f.engine.digestOf(p.id)
	f.engine.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Docker-Content-Digest", digest)
}
