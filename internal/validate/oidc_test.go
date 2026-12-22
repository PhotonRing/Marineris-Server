package validate

import (
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
)

// The addresses accepted and refused, with the message shown.
// web/src/demo/oidc.test.js checks the demo against them too.
func TestCallbackAddress(t *testing.T) {
	b, err := os.ReadFile("testdata/callback_addresses.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases titleCases
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	cases.check(t, CallbackAddress)
	if err := CallbackAddress("https://" + strings.Repeat("a", 1024)); err == nil || err.Error() != "is longer than 1024 characters" {
		t.Errorf("a long address: %v", err)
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

const clientSecretHash = "$pbkdf2-sha512$310000$" + "c8p78n7pUMln0jzvd4aK4Q$" + "JNRBzwAo0ek5qKn50cFzzvE9RXV88h1wJn5KGiHrD0YKtZaR.nCb2CJPOsKaPK0hjf.9yHxzQGZziziccp6Yng"

func TestClientSecretHash(t *testing.T) {
	if err := ClientSecretHash(clientSecretHash); err != nil {
		t.Errorf("refused: %v", err)
	}
	for _, bad := range []string{"", "secret", "$plaintext$secret", "$pbkdf2-sha512$", clientSecretHash + "a", clientSecretHash + "\n", clientSecretHash[1:], clientSecretHash[:len(clientSecretHash)-1],
		strings.Replace(clientSecretHash, "310000", "1", 1), strings.Replace(clientSecretHash, "sha512", "sha1", 1), strings.Replace(clientSecretHash, ".", "+", 1)} {
		if ClientSecretHash(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func FuzzClientSecretHash(f *testing.F) {
	f.Add(clientSecretHash)
	f.Add("$plaintext$secret")
	f.Fuzz(func(t *testing.T, s string) {
		if ClientSecretHash(s) == nil {
			assertInert(t, strings.ReplaceAll(s, "$", ""))
			if !strings.HasPrefix(s, "$pbkdf2-sha512$") || strings.Count(s, "$") != 4 {
				t.Fatalf("not the hash of a Client secret: %q", s)
			}
		}
	})
}
