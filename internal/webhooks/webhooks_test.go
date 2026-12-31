package webhooks

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/photonring/marineris-server/internal/golden"
	"github.com/photonring/marineris-server/internal/message"
	"github.com/photonring/marineris-server/internal/outbound"
)

// arrival is what a receiver gets of a message.
type arrival struct {
	uri    string
	header http.Header
	body   string
}

// reaching is a Client that may reach a server of the test.
func reaching(roots *x509.CertPool, srv *httptest.Server) *Client {
	return New(outbound.New(outbound.Options{Timeout: 5 * time.Second, Test: &outbound.TestOptions{
		Roots: roots, Allowed: []netip.AddrPort{netip.MustParseAddrPort(srv.Listener.Addr().String())}}}))
}

// sent sends a message to a path of a receiver, with a token.
func sent(t *testing.T, format, path string, m message.Message) arrival {
	t.Helper()
	var got arrival
	srv := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = arrival{r.RequestURI, r.Header, string(body)}
	}))
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	c := reaching(roots, srv)
	f, known := FormatOf(format)
	if !known {
		t.Fatalf("no format %q", format)
	}
	if r := c.Send(context.Background(), outbound.Hosts{}, f, Target{Address: srv.URL + path, Token: "t0ken"}, m); !r.OK || r.Status != 200 {
		t.Fatalf("not received: %v", r)
	}
	return got
}

// paths are those of an address of each format.
var paths = map[string]string{
	"ntfy": "/my-topic", "gotify": "/push/", "discord": "/api/webhooks/123/s3cret_-Key?thread_id=4", "generic": "/in?key=1",
}

var (
	paris   = must(time.LoadLocation("Europe/Paris"))
	opened  = time.Date(2026, 12, 29, 4, 12, 0, 0, paris)
	stopped = message.Alert{ID: "41", Event: message.Opened, Level: message.Critical, Type: "service_stopped", Title: "Service stopped", Subject: "media / jellyfin", Value: "exit code 137, out of memory", OpenedAt: opened}
	disk    = message.Alert{ID: "40", Event: message.Reminder, Level: message.Warning, Type: "disk_full", Title: "Disk nearly full", Subject: "Films & <séries>", Value: "91 %", OpenedAt: opened.Add(-24 * time.Hour)}
	over    = message.Alert{ID: "39", Event: message.Resolved, Level: message.Warning, Type: "memory_full", Title: "Memory nearly full", Subject: "Mars", OpenedAt: opened.Add(-time.Hour), ResolvedAt: opened}
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

const link = "https://marineris.example.com/alerts"

// The recorded files are what each app gets. Those of the generic format are a
// promise made to the scripts that read it: a field may be added, never
// removed or changed.
func TestTheFormats(t *testing.T) {
	// Names full of the markup of the apps show as they are.
	markup := disk
	markup.Event, markup.Subject, markup.Value = message.Opened, "**b** _i_ ~~s~~ `c` ||x|| [a](https://a.example) @everyone <@1> :fire: \\ \"q\"", "1\n# two"
	for _, f := range Formats {
		for name, alerts := range map[string][]message.Alert{
			"opened": {stopped}, "reminder": {disk}, "resolved": {over}, "several": {over, disk, stopped}, "test": nil, "markup": {markup},
		} {
			m := message.Message{Server: "Mars", Link: link, Alerts: alerts}
			golden.Compare(t, filepath.Join("testdata", f.ID+"-"+name+".json"), []byte(sent(t, f.ID, paths[f.ID], m).body+"\n"))
		}
		golden.Compare(t, filepath.Join("testdata", f.ID+"-no-link.json"), []byte(sent(t, f.ID, paths[f.ID], message.Message{Server: "Mars"}).body+"\n"))
	}
}

func TestWhereAMessageGoesWithItsToken(t *testing.T) {
	for format, want := range map[string]struct{ uri, authorization, key string }{
		"ntfy":    {"/", "Bearer t0ken", ""},
		"gotify":  {"/push/message", "", "t0ken"},
		"discord": {"/api/webhooks/123/s3cret_-Key?thread_id=4", "", ""},
		"generic": {"/in?key=1", "Bearer t0ken", ""},
	} {
		got := sent(t, format, paths[format], message.Message{Server: "Mars"})
		if got.uri != want.uri || got.header.Get("Authorization") != want.authorization || got.header.Get("X-Gotify-Key") != want.key {
			t.Errorf("%s: %s %v", format, got.uri, got.header)
		}
	}
}

func TestThePriorityIsThatOfTheMostSeriousOpenAlert(t *testing.T) {
	overCritical, still := over, stopped
	overCritical.Level, still.Event = message.Critical, message.Reminder
	for name, tc := range map[string]struct {
		alerts       []message.Alert
		ntfy, gotify int
	}{
		"critical":                   {[]message.Alert{disk, stopped}, 5, 8},
		"a reminder of a critical":   {[]message.Alert{still}, 5, 8},
		"a warning, a critical over": {[]message.Alert{overCritical, disk}, 3, 5},
		"all over":                   {[]message.Alert{overCritical, over}, 3, 2},
	} {
		for format, want := range map[string]int{"ntfy": tc.ntfy, "gotify": tc.gotify} {
			var got struct{ Priority int }
			if err := json.Unmarshal([]byte(sent(t, format, paths[format], message.Message{Server: "Mars", Alerts: tc.alerts}).body), &got); err != nil || got.Priority != want {
				t.Errorf("%s, %s: priority %d (%v), want %d", name, format, got.Priority, err, want)
			}
		}
	}
}

// Whatever the names hold, an app gets no more than it takes, and only whole Alerts.
func TestAMessageTooLongIsCutAfterAWholeAlert(t *testing.T) {
	for name, subject := range map[string]string{
		"plain": "media / jellyfin", "accents": strings.Repeat("é", 150), "quotes": strings.Repeat(`"`, 250), "markup": strings.Repeat("*", 250),
		"emoji": strings.Repeat("🚀", 250), "endless": strings.Repeat(`"\`, 500), "not text": strings.Repeat("\xff\x00", 500),
	} {
		const count = 1000 // more than any app takes, even of the shortest
		m := message.Message{Server: strings.Repeat("🚀*", 200), Link: link}
		for range count {
			a := stopped
			a.Subject, a.Value = subject, subject
			m.Alerts = append(m.Alerts, a)
		}
		for format, most := range map[string]int{"ntfy": 4096, "gotify": 65535, "discord": 4096} {
			body := sent(t, format, paths[format], m).body
			var got struct {
				Title, Message string
				Embeds         []struct{ Title, Description string }
			}
			if err := json.Unmarshal([]byte(body), &got); err != nil {
				t.Fatal(err)
			}
			title, text := got.Title, got.Message
			size, titleSize := len(text), len(title)
			mostTitle := 1024
			if format == "discord" {
				title, text = got.Embeds[0].Title, got.Embeds[0].Description
				size, titleSize = len(utf16.Encode([]rune(text))), len(utf16.Encode([]rune(title)))
				mostTitle = 256
			}
			if size > most || titleSize > mostTitle || format == "ntfy" && len(body) > 8192 {
				t.Errorf("%s, %s: %d for the text, %d for the title, %d in all", name, format, size, titleSize, len(body))
			}
			blocks := strings.Split(text, "\n\n")
			whole := blocks[:len(blocks)-1]
			if last := blocks[len(blocks)-1]; len(whole) == 0 || last != fmt.Sprintf("and %d more", count-len(whole)) {
				t.Errorf("%s, %s: ends with %q after %d Alerts", name, format, last, len(whole))
			}
			for _, b := range whole {
				if b != whole[0] || strings.Count(b, "\n") != 2 || !strings.Contains(b, "Europe/Paris") {
					t.Fatalf("%s, %s: not a whole Alert: %q", name, format, b)
				}
			}
		}
	}
}

func TestTheAddressOfEachFormat(t *testing.T) {
	const host = "https://h.example.com"
	for format, tc := range map[string]struct{ good, bad []string }{
		"ntfy": {
			[]string{"/my-topic", ":8443/A_b-1", "/" + strings.Repeat("a", 64)},
			[]string{"", "/", "/s3cret/json", "/s3cret/", "/s3cret?auth=x", "/s3cret?", "/s3cret.x", "/a%2Fs3cret", "/" + strings.Repeat("a", 65)},
		},
		"gotify": {
			[]string{"", "/", "/push", "/push/"},
			[]string{"/message", "/s3cret/message/", "/?token=s3cret", "/message?token=s3cret"},
		},
		"discord": {
			[]string{"/api/webhooks/123/aB_-9", "/api/v10/webhooks/123/aB", "/api/webhooks/123/aB?thread_id=5"},
			[]string{"", "/", "/channels/1/2", "/api/webhooks/123", "/api/webhooks/123/s3cret/slack", "/api/webhooks/s3cret/a"},
		},
		"generic": {[]string{"", "/", "/a/b?c=d"}, nil},
	} {
		f, _ := FormatOf(format)
		for _, path := range tc.good {
			if err := f.CheckAddress(host + path); err != nil {
				t.Errorf("%s: %s: %v", format, path, err)
			}
		}
		for _, path := range tc.bad {
			if err := f.CheckAddress(host + path); err == nil || strings.Contains(err.Error(), "s3cret") {
				t.Errorf("%s: %s: %v", format, path, err)
			}
		}
	}
}

func TestOnlyHTTPSIsSent(t *testing.T) {
	reached := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer srv.Close()
	c := reaching(nil, srv)
	for _, f := range Formats {
		for _, address := range []string{srv.URL + paths[f.ID], "", "https://", "://"} {
			if r := c.Send(context.Background(), outbound.Hosts{}, f, Target{Address: address, Token: "t"}, message.Message{}); r != (Result{}) || reached {
				t.Errorf("%s, %q: %v, reached: %v", f.ID, address, r, reached)
			}
		}
	}
}
