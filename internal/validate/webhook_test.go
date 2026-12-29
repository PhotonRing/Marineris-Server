package validate

import (
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

func TestWebhookAddress(t *testing.T) {
	for _, a := range []string{
		"https://hooks.example.com",
		"https://hooks.example.com/",
		"https://Hooks.Example.com/AbC/d-e_f~g?key=a%20b&x=1",
		"https://hooks.example.com:8443/in",
		"https://hooks.example.com/@home;v=1",
		"https://1.1.1.1/in",
		"https://[2606:4700::1111]:444/in",
	} {
		if err := WebhookAddress(a); err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
	for a, want := range map[string]string{
		"":                                                       "is required",
		"hooks.example.com/in":                                   "must start with https://",
		"http://hooks.example.com/in":                            "must start with https://",
		"ftp://hooks.example.com/in":                             "must start with https://",
		"https:hooks.example.com":                                "must be an address like",
		"https:///in":                                            "must be an address like",
		"https://hooks.example.com:/in":                          "must be an address like",
		"https://hooks.example.com:0/in":                         "must be an address like",
		"https://hooks.example.com:x/in":                         "must be an address like",
		"https://hooks.example.com:70000/":                       "must be an address like",
		"https://hooks.example.com/a b":                          "must be an address like",
		"https://hooks.example.com/a\nb":                         "must be an address like",
		"https://hooks.example.com/é":                            "must be an address like",
		"https://hooks.example.com/%zz":                          "must be an address like",
		"https://hooks.example.com\\@a.b/":                       "must be an address like",
		"https://nas/in":                                         "must be an address like",
		"https://hooks..example.com/in":                          "must be an address like",
		"https://hooks.example.com/in#a":                         "must not contain a # part",
		"https://hooks.example.com/in#":                          "must not contain a # part",
		"https://me:pw@hooks.example.com/":                       "must not contain a username or a password",
		"https://127.0.0.1/in":                                   "must be on the internet",
		"https://10.0.0.5/in":                                    "must be on the internet",
		"https://169.254.169.254/latest":                         "must be on the internet",
		"https://100.64.1.1/in":                                  "must be on the internet",
		"https://[::1]/in":                                       "must be on the internet",
		"https://[::ffff:10.0.0.5]/in":                           "must be on the internet",
		"https://[64:ff9b::a00:5]/in":                            "must be on the internet",
		"https://[fe80::1%25eth0]/in":                            "must be on the internet",
		"https://localhost/in":                                   "must be on the internet",
		"https://a.localhost/in":                                 "must be on the internet",
		"https://hooks.example.com/" + strings.Repeat("a", 2048): "is longer than 2048 characters",
	} {
		if err := WebhookAddress(a); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.60q: %v, want %q", a, err, want)
		}
	}
}

// What is refused may hold a secret already: the reason never repeats it.
func TestWebhookRefusalsDoNotRepeatTheValue(t *testing.T) {
	for _, a := range []string{"https://S3cret/in", "https://a.S3cret_x.com/", "https://h.example.com/S3cret%zz", "S3cret", "https://u:S3cret@h.example.com/", "https://h.example.com:S3cret/"} {
		if err := WebhookAddress(a); err == nil || strings.Contains(strings.ToLower(err.Error()), "s3cret") {
			t.Errorf("%s: %v", a, err)
		}
	}
	if err := WebhookToken("S3cret with a space"); err == nil || strings.Contains(err.Error(), "S3cret") {
		t.Errorf("token: %v", err)
	}
}

func TestWebhookToken(t *testing.T) {
	for _, s := range []string{"tk_AgQdq7mVBoFD37zQVN29RhuMzNIz2", "eyJh.eyJz-_.c2ln", "YWJj+/==", "p@ss!word", strings.Repeat("a", 1024)} {
		if err := WebhookToken(s); err != nil {
			t.Errorf("%.40s: %v", s, err)
		}
	}
	for _, s := range []string{"", " ", "a b", "a\r\nX-Other: b", "a\x00", "é", strings.Repeat("a", 1025)} {
		if WebhookToken(s) == nil {
			t.Errorf("%.40q accepted", s)
		}
	}
}

func FuzzWebhookAddress(f *testing.F) {
	for _, s := range []string{"https://hooks.example.com/in?key=1", "https://1.1.1.1:444/", "https://u:p@a.b/", "https://[::1]/", "https://a.b\\@c.d", "https://a.b/#x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if WebhookAddress(s) != nil {
			return
		}
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
			t.Fatalf("accepted %q, read as %+v (%v)", s, u, err)
		}
		if strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' }) || strings.ContainsAny(s, "\"<>\\^`{|}#") {
			t.Fatalf("accepted a character no address has: %q", s)
		}
		// The host is one that a certificate can name.
		if r, err := ParseAddressRange(u.Hostname()); err == nil {
			if r.Special() != "" {
				t.Fatalf("accepted %q, which is not on the internet", s)
			}
		} else {
			assertInert(t, u.Hostname())
		}
	})
}

func FuzzWebhookToken(f *testing.F) {
	for _, s := range []string{"tk_abc", "a b", "a\r\nb: c"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if WebhookToken(s) == nil && strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' }) {
			t.Fatalf("accepted %q, which does not fit in a header", s)
		}
	})
}

func TestLocalWebhookAddress(t *testing.T) {
	for _, a := range []string{
		"http://192.168.1.10/api/webhook/x",
		"https://nas:8443/in",
		"http://nas.lan/in",
		"http://homeassistant.local:8123/api/webhook/a?b=c",
		"https://ntfy.example.com/topic",
		"http://10.0.0.5",
		"http://100.100.1.2:80/",
		"http://[fd00::5]:8080/in",
		"http://[::ffff:192.168.1.10]/in",
	} {
		if err := LocalWebhookAddress(a); err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
	for a, want := range map[string]string{
		"":                                      "is required",
		"nas/in":                                "must start with http:// or https://",
		"ftp://nas/in":                          "must start with http:// or https://",
		"file:///etc/passwd":                    "must start with http:// or https://",
		"http:nas":                              "must be an address like",
		"http:///in":                            "must be an address like",
		"http://nas:0/":                         "must be an address like",
		"http://nas./in":                        "must be an address like",
		"http://n_as\\@b/":                      "must be an address like",
		"http://nas/in#a":                       "must not contain a # part",
		"http://me:pw@nas/":                     "must not contain a username or a password",
		"http://localhost/in":                   "must be on the local network",
		"http://a.localhost/in":                 "must be on the local network",
		"http://127.0.0.1/in":                   "must be on the local network",
		"http://0.0.0.0/in":                     "must be on the local network",
		"http://169.254.169.254/latest":         "must be on the local network",
		"http://1.1.1.1/in":                     "must be on the local network",
		"http://[::1]/in":                       "must be on the local network",
		"http://[fe80::1]/in":                   "must be on the local network",
		"http://[fd00::1%25eth0]/in":            "must be on the local network",
		"http://[::ffff:127.0.0.1]/in":          "must be on the local network",
		"http://[64:ff9b::192.168.1.1]/":        "must be on the local network",
		"http://a/" + strings.Repeat("a", 2048): "is longer than 2048 characters",
	} {
		if err := LocalWebhookAddress(a); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.60q: %v, want %q", a, err, want)
		}
	}
}

func FuzzLocalWebhookAddress(f *testing.F) {
	for _, s := range []string{"http://nas/in?key=1", "https://192.168.1.10:444/", "http://u:p@nas/", "http://[fd00::1]/", "http://a.b\\@c.d", "http://nas/#x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if LocalWebhookAddress(s) != nil {
			return
		}
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
			t.Fatalf("accepted %q, read as %+v (%v)", s, u, err)
		}
		if strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' }) || strings.ContainsAny(s, "\"<>\\^`{|}#") {
			t.Fatalf("accepted a character no address has: %q", s)
		}
		if ip, err := netip.ParseAddr(u.Hostname()); err == nil && (!IsLocalNetwork(ip) || ip.IsLoopback() || ip.IsLinkLocalUnicast() || !ip.Unmap().IsPrivate() && !ip.Unmap().Is4()) {
			t.Fatalf("accepted %q, which is not on the local network", s)
		}
	})
}
