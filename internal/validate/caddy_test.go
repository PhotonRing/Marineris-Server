package validate

import (
	"net/netip"
	"regexp"
	"strings"
	"testing"
	"unicode"
)

func checkAll(t *testing.T, name string, check func(string) error, good, bad []string) {
	t.Helper()
	for _, s := range good {
		if err := check(s); err != nil {
			t.Errorf("%s: %q refused: %v", name, s, err)
		}
	}
	for _, s := range bad {
		if check(s) == nil {
			t.Errorf("%s: %q accepted", name, s)
		}
	}
}

func TestOverrideValues(t *testing.T) {
	long := strings.Repeat("a", 65)
	checkAll(t, "HTTPMethod", HTTPMethod, []string{"GET", "PROPFIND"}, []string{"", "get", "GET ", "G{T"})
	checkAll(t, "IPRange", IPRange, []string{"10.0.0.0/8", "192.168.1.4", "fd00::/8", "::1"},
		[]string{"", "10.0.0.0/33", "10.0.0", "private_ranges", "fe80::1%eth0", "10.0.0.1-10.0.0.9", "{http.vars.x}"})
	checkAll(t, "MatcherName", MatcherName, []string{"old", "a_1-b"}, []string{"", "a.b", "a b", long})
	checkAll(t, "MatchedHost", MatchedHost, []string{"a.example.com", "*.example.com"}, []string{"", "*", "*.*.example.com", "a.*.com", "a.example.com:80"})
	checkAll(t, "ServerName", ServerName, []string{"nas", "nas.lan", "10.0.0.1", "fd00::1"}, []string{"", "NAS", "nas.lan:443", "fe80::1%eth0"})
	checkAll(t, "CommonName", CommonName, []string{"ISRG Root X1", "(STAGING) Pretend Pear X1", "Théo's home", "A"}, []string{"", " a", "a ", "{pki.ca.name}", "a\nb", long})
}

func FuzzHeaderName(f *testing.F) {
	f.Add("X-Robots-Tag")
	f.Add("Remote*")
	f.Fuzz(func(t *testing.T, s string) {
		if HeaderName(s) == nil {
			assertInert(t, s)
		}
	})
}

func FuzzOverrideZone(f *testing.F) {
	f.Add("override_api")
	f.Add("marineris_login")
	f.Fuzz(func(t *testing.T, s string) {
		if OverrideZone(s) == nil {
			assertInert(t, s)
			if !strings.HasPrefix(s, "override_") {
				t.Fatalf("a shared rate limit accepted: %q", s)
			}
		}
	})
}

func FuzzBcryptHash(f *testing.F) {
	f.Add("$2a$14$Zkx19XLiW6VYouLHR5NmfOFU0z2GTNmpkT/5qqR7hx4IjWJPDhjvG")
	f.Add("hunter2")
	f.Fuzz(func(t *testing.T, s string) {
		if BcryptHash(s) == nil {
			assertInert(t, strings.ReplaceAll(s, "$", ""))
			if len(s) != 60 || strings.Count(s, "$") != 3 {
				t.Fatalf("not a bcrypt hash: %q", s)
			}
		}
	})
}

func FuzzCAName(f *testing.F) {
	f.Add("home")
	f.Add("../local")
	f.Fuzz(func(t *testing.T, s string) {
		if CAName(s) == nil {
			assertInert(t, s)
			if strings.ContainsAny(s, "/.") {
				t.Fatalf("unsafe folder accepted: %q", s)
			}
		}
	})
}

func FuzzRegexp(f *testing.F) {
	f.Add("^/a{2,3}")
	f.Add("(")
	f.Fuzz(func(t *testing.T, s string) {
		if Regexp(s) == nil {
			regexp.MustCompile(s)
		}
	})
}

func FuzzAutheliaKey(f *testing.F) {
	f.Add("selection_criteria")
	f.Add("session.name")
	f.Add("ſession")
	f.Fuzz(func(t *testing.T, s string) {
		if AutheliaKey(s) == nil {
			assertInert(t, s)
			if s != strings.ToLower(s) || strings.Contains(s, ".") || strings.IndexFunc(s, func(r rune) bool { return r > unicode.MaxASCII }) >= 0 {
				t.Fatalf("a key Authelia reads as another: %q", s)
			}
		}
	})
}

func FuzzHTTPMethod(f *testing.F) {
	f.Add("GET")
	f.Add("GET\r\nX: 1")
	f.Fuzz(func(t *testing.T, s string) {
		if HTTPMethod(s) == nil {
			assertInert(t, s)
		}
	})
}

func FuzzIPRange(f *testing.F) {
	f.Add("10.0.0.0/8")
	f.Add("fe80::1%eth0")
	f.Fuzz(func(t *testing.T, s string) {
		if IPRange(s) != nil {
			return
		}
		assertInert(t, strings.ReplaceAll(s, ":", ""))
		// The way Caddy reads it.
		var err error
		if strings.Contains(s, "/") {
			_, err = netip.ParsePrefix(s)
		} else {
			_, err = netip.ParseAddr(s)
		}
		if err != nil {
			t.Fatalf("Caddy refuses %q: %v", s, err)
		}
	})
}

func FuzzMatcherName(f *testing.F) {
	f.Add("old")
	f.Add("a.b")
	f.Fuzz(func(t *testing.T, s string) {
		if MatcherName(s) == nil {
			assertInert(t, s)
		}
	})
}

func FuzzMatchedHost(f *testing.F) {
	f.Add("*.example.com")
	f.Add("*")
	f.Fuzz(func(t *testing.T, s string) {
		if MatchedHost(s) == nil {
			assertInert(t, strings.TrimPrefix(s, "*."))
		}
	})
}

func FuzzServerName(f *testing.F) {
	f.Add("nas")
	f.Add("fd00::1")
	f.Fuzz(func(t *testing.T, s string) {
		if ServerName(s) == nil {
			assertInert(t, strings.ReplaceAll(s, ":", ""))
		}
	})
}

func assertName(t *testing.T, s, allowed string) {
	t.Helper()
	if s != strings.TrimSpace(s) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		t.Fatalf("unsafe name accepted: %q", s)
	}
	drop := func(r rune) rune {
		if strings.ContainsRune(allowed, r) {
			return -1
		}
		return r
	}
	assertInert(t, strings.Map(drop, s))
}

func FuzzCommonName(f *testing.F) {
	f.Add("ISRG Root X1")
	f.Add("{pki.ca.name}")
	f.Fuzz(func(t *testing.T, s string) {
		if CommonName(s) == nil {
			assertName(t, s, " ',&")
		}
	})
}
