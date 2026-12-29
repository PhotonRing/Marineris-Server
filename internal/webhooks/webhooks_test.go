package webhooks

import (
	"context"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/golden"
	"github.com/photonring/marineris-server/internal/message"
	"github.com/photonring/marineris-server/internal/publichttp"
)

// sent is what a receiver gets of a message.
func sent(t *testing.T, format string, m message.Message) []byte {
	t.Helper()
	var body []byte
	srv := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { body, _ = io.ReadAll(r.Body) }))
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	c := NewWithHTTP(publichttp.NewTestClient(5*time.Second, roots, netip.MustParseAddrPort(srv.Listener.Addr().String())))
	f, known := FormatOf(format)
	if !known {
		t.Fatalf("no format %q", format)
	}
	if r := c.Send(context.Background(), f, Target{Address: srv.URL}, m); !r.OK || r.Status != 200 {
		t.Fatalf("not received: %v", r)
	}
	return append(body, '\n')
}

// The recorded files are the promise made to the scripts that read the
// generic format: a field may be added, never removed or changed.
func TestTheGenericFormat(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	opened := time.Date(2026, 12, 29, 4, 12, 0, 0, paris)
	stopped := message.Alert{ID: "41", Event: message.Opened, Level: message.Critical, Type: "service_stopped", Title: "Service stopped", Subject: "media / jellyfin", Value: "exit code 137, out of memory", OpenedAt: opened}
	disk := message.Alert{ID: "40", Event: message.Reminder, Level: message.Warning, Type: "disk_full", Title: "Disk nearly full", Subject: "Films & <séries>", Value: "91 %", OpenedAt: opened.Add(-24 * time.Hour)}
	over := message.Alert{ID: "39", Event: message.Resolved, Level: message.Warning, Type: "memory_full", Title: "Memory nearly full", Subject: "Mars", OpenedAt: opened.Add(-time.Hour), ResolvedAt: opened}
	for name, alerts := range map[string][]message.Alert{
		"opened": {stopped}, "reminder": {disk}, "resolved": {over}, "several": {over, disk, stopped},
	} {
		m := message.Message{Server: "Mars", Link: "https://marineris.example.com/alerts", Alerts: alerts}
		golden.Compare(t, filepath.Join("testdata", "generic-"+name+".json"), sent(t, "generic", m))
	}
	golden.Compare(t, filepath.Join("testdata", "generic-no-link.json"), sent(t, "generic", message.Message{Server: "Mars"}))
}

func TestOnlyHTTPSIsSent(t *testing.T) {
	reached := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer srv.Close()
	c := NewWithHTTP(publichttp.NewTestClient(5*time.Second, nil, netip.MustParseAddrPort(srv.Listener.Addr().String())))
	for _, address := range []string{srv.URL, "", "https://", "://"} {
		if r := c.Send(context.Background(), Formats[0], Target{Address: address, Token: "t"}, message.Message{}); r != (Result{}) || reached {
			t.Errorf("%q: %v, reached: %v", address, r, reached)
		}
	}
}
