package registry

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

const someDigest = "sha256:7cc4b5aefd1d0cadf8d97d4350462ba51c694ebca145b08d7d41b41acc8db5aa"

func TestParseName(t *testing.T) {
	for name, want := range map[string]Image{
		"nginx":                                  {"docker.io", "library/nginx", "latest", ""},
		"nginx:1.29":                             {"docker.io", "library/nginx", "1.29", ""},
		"jellyfin/jellyfin":                      {"docker.io", "jellyfin/jellyfin", "latest", ""},
		"docker.io/nginx":                        {"docker.io", "library/nginx", "latest", ""},
		"index.docker.io/library/nginx":          {"docker.io", "library/nginx", "latest", ""},
		"lscr.io/linuxserver/sonarr:4.0":         {"lscr.io", "linuxserver/sonarr", "4.0", ""},
		"registry.example.com:5000/a/b/c":        {"registry.example.com:5000", "a/b/c", "latest", ""},
		"localhost/app":                          {"localhost", "app", "latest", ""},
		"192.0.2.7:443/app:v1":                   {"192.0.2.7:443", "app", "v1", ""},
		"[2001:db8::1]:5000/app":                 {"[2001:db8::1]:5000", "app", "latest", ""},
		"nginx@" + someDigest:                    {"docker.io", "library/nginx", "", someDigest},
		"ghcr.io/immich/server:v2@" + someDigest: {"ghcr.io", "immich/server", "", someDigest},
	} {
		if got, err := ParseName(name); err != nil || got != want {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	for _, name := range []string{"", " nginx", "Nginx", "nginx:", "nginx:a b", "a//b", "../x", "https://ghcr.io/a/b", "user@host/app",
		"nginx@sha256:abc", "[0]:0/app", someDigest, strings.TrimPrefix(someDigest, "sha256:")} {
		_, err := ParseName(name)
		var e *Error
		if !errors.As(err, &e) || e.Reason != NotFromRegistry {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func FuzzParseName(f *testing.F) {
	for _, s := range []string{"nginx", "a/b:c", "localhost:5000/a", "[::1]:5000/a", "a.b/c@" + someDigest, "a?b", "a/b#c", "u@h/a", "a%2e/b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		img, err := ParseName(name)
		if err != nil {
			return
		}
		if (img.Tag == "") == (img.Digest == "") {
			t.Fatalf("%q: a tag or a digest, one of them: %+v", name, img)
		}
		if again, err := ParseName(img.String()); err != nil || again != img {
			t.Fatalf("%q reads as %+v, then as %+v (%v)", name, img, again, err)
		}
		// The address asked is the registry's, and nothing of the name leaves
		// the path.
		u, err := url.Parse(img.manifestURL())
		if err != nil {
			t.Fatalf("%q: %v", name, err)
		}
		want := "/v2/" + img.Repository + "/manifests/" + img.Tag + img.Digest
		if u.Scheme != "https" || u.Host != img.host() || u.User != nil || u.Path != want || u.RawQuery != "" || u.Fragment != "" ||
			strings.Contains(u.Path, "..") && !strings.Contains(img.Tag, "..") {
			t.Fatalf("%q leads to %s", name, u)
		}
	})
}
