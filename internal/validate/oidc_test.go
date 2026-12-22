package validate

import (
	"net/url"
	"strings"
	"testing"
)

func TestCallbackAddress(t *testing.T) {
	for _, ok := range []string{
		"https://cloud.example.com/apps/user_oidc/code",
		"https://cloud.example.com",
		"https://cloud.example.com:8443/cb?provider=marineris&x=a%20b",
		"https://192.168.1.10/cb",
		"https://[2001:db8::1]:8443/cb",
		"https://nas/cb",
		"https://localhost:9000/cb",
		"http://localhost/cb",
		"http://localhost:8123/auth/external/callback",
		"http://127.0.0.1:3000/cb",
		"http://[::1]:3000/cb",
		"app.immich:///oauth-callback",
		"com.example.app:/oauth2redirect",
		"homeassistant://auth-callback",
	} {
		if err := CallbackAddress(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for bad, why := range map[string]string{
		"":                                     "required",
		"https://" + strings.Repeat("a", 1024): "longer",
		"/callback":                            "whole address",
		"cloud.example.com/callback":           "whole address",
		"localhost:3000/callback":              "whole address",
		"myapp:callback":                       "whole address",
		"urn:ietf:wg:oauth:2.0:oob":            "whole address",
		"://x/y":                               "whole address",
		"HTTPS://cloud.example.com/cb":         "lowercase",
		"https:///callback":                    "host",
		"https:/callback":                      "host",
		"https://:8443/cb":                     "host",
		"https://-bad-.example.com/cb":         "host",
		"https://a..b/cb":                      "host",
		"https://[fe80::1%25eth0]/cb":          "host",
		"https://cloud.example.com:/cb":        "port",
		"https://cloud.example.com:0/cb":       "port",
		"https://cloud.example.com:70000/":     "port",
		"http://cloud.example.com/cb":          "localhost",
		"http://localhost.example.com/cb":      "localhost",
		"http://127.0.0.2/cb":                  "localhost",
		"https://*.example.com/cb":             "wildcard",
		"https://cloud.example.com/*":          "wildcard",
		"app.immich://*":                       "wildcard",
		"https://cloud.example.com/cb#x":       "#",
		"https://cloud.example.com/cb#":        "#",
		"app.immich:///cb#x":                   "#",
		"https://user@cloud.example.com/cb":    "username",
		"https://u:p@cloud.example.com/cb":     "username",
		"myapp://user@host/cb":                 "username",
		"javascript:alert(1)":                  "javascript",
		"javascript://x/%0aalert(1)":           "javascript",
		"data:text/html,x":                     "data",
		"data:/text/html,x":                    "data",
		"file:///etc/passwd":                   "file",
		"vbscript:/x":                          "vbscript",
		"blob:https://cloud.example.com/x":     "blob",
		"view-source:/x":                       "view-source",
		"intent://x/#Intent;end":               "intent",
		"https://cloud.example.com/a b":        "character",
		" https://cloud.example.com/":          "character",
		"https://cloud.example.com/\ncb":       "character",
		"https://cloud.example.com\\@evil/":    "character",
		"https://cloud.example.com/é":          "character",
		"https://cloud.example.com/%zz":        "%",
		"https://cloud.example.com/%2":         "%",
	} {
		err := CallbackAddress(bad)
		if err == nil {
			t.Errorf("%q accepted", bad)
		} else if !strings.Contains(err.Error(), why) {
			t.Errorf("%q: %q does not say why (%s)", bad, err, why)
		}
	}
}

func FuzzCallbackAddress(f *testing.F) {
	for _, s := range []string{"https://cloud.example.com/cb?x=1", "app.immich:///cb", "http://[::1]:3000/cb", "javascript:alert(1)",
		"https://*.example.com", "https://u:p@h/", "http://localhost@evil.example/", "java\tscript:/x", "data:/x", "https://h/%2A"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if CallbackAddress(s) != nil {
			return
		}
		if strings.ContainsAny(s, " \"`{}<>|^\x7f") || strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r > '~' }) {
			t.Fatalf("validated address contains a structural character: %q", s)
		}
		u, err := url.Parse(s)
		if err != nil || !u.IsAbs() || u.Opaque != "" || u.User != nil || strings.ContainsAny(s, `*#\`) {
			t.Fatalf("accepted %q", s)
		}
		switch u.Scheme {
		case "https":
			if u.Hostname() == "" {
				t.Fatalf("accepted %q without a host", s)
			}
		case "http":
			if h := u.Hostname(); h != "localhost" && h != "127.0.0.1" && h != "::1" {
				t.Fatalf("accepted %q", s)
			}
		case "javascript", "data", "file", "vbscript", "blob", "about":
			t.Fatalf("accepted %q", s)
		}
	})
}

func TestClientID(t *testing.T) {
	for _, ok := range []string{"nextcloud", "home-assistant", "app_2", "a.b", "a1"} {
		if err := ClientID(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "a", "Nextcloud", "-a", "a-", "a b", "a/b", "a:b", "é1", "a%", "{{x}}", strings.Repeat("a", 65)} {
		if ClientID(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func FuzzClientID(f *testing.F) { fuzzInert(f, ClientID, "home-assistant", "a:b", "A", "{{ x }}") }
