package registry

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/publichttp"
)

// site is an HTTPS server on the loopback that keeps the requests it gets.
type site struct {
	*httptest.Server
	mu       sync.Mutex
	requests []*http.Request
}

func newSite(t *testing.T, h http.HandlerFunc) *site {
	t.Helper()
	s := &site{}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, r.Clone(context.Background()))
		s.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *site) host() string { return s.Listener.Addr().String() }

func (s *site) got() []*http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}

// clientFor reaches these sites only.
func clientFor(sites ...*site) *Client {
	roots := x509.NewCertPool()
	var allowed []netip.AddrPort
	for _, s := range sites {
		roots.AddCert(s.Certificate())
		allowed = append(allowed, netip.MustParseAddrPort(s.host()))
	}
	return NewWithHTTP(publichttp.NewTestClient(5*time.Second, roots, allowed...))
}

func answerDigest(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Docker-Content-Digest", someDigest)
}

// asksToken is a registry that wants the token "anonymous" of realm.
func asksToken(realm string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer anonymous" {
			answerDigest(w, r)
			return
		}
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm=%q,service="the registry",scope="repository:app:pull"`, realm))
		w.WriteHeader(http.StatusUnauthorized)
	}
}

func wantReason(t *testing.T, what string, err error, want Reason) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Reason != want {
		t.Errorf("%s: got %v, want %s", what, err, want)
	}
}

func TestDigestWithoutAToken(t *testing.T) {
	reg := newSite(t, answerDigest)
	c := clientFor(reg)
	for name, path := range map[string]string{
		"/media/app":                 "/v2/media/app/manifests/latest",
		"/app:v2":                    "/v2/app/manifests/v2",
		"/app:v2@" + someDigest:      "/v2/app/manifests/" + someDigest,
		"/deep/er/name:1.0_x-y.z.10": "/v2/deep/er/name/manifests/1.0_x-y.z.10",
	} {
		if d, err := c.Digest(t.Context(), reg.host()+name); err != nil || d != someDigest {
			t.Errorf("%s: %q, %v", name, d, err)
		}
		got := reg.got()
		if last := got[len(got)-1]; last.Method != http.MethodHead || last.URL.Path != path {
			t.Errorf("%s: %s %s", name, last.Method, last.URL)
		}
	}
	for _, r := range reg.got() {
		accept := r.Header.Get("Accept")
		for _, want := range []string{"oci.image.index.v1", "manifest.list.v2", "oci.image.manifest.v1", "distribution.manifest.v2"} {
			if !strings.Contains(accept, want) {
				t.Errorf("Accept without %s: %s", want, accept)
			}
		}
		for h := range r.Header {
			if h != "Accept" && h != "User-Agent" {
				t.Errorf("the request also sends %s", h)
			}
		}
		if ua := strings.ToLower(r.UserAgent()); ua != userAgent || strings.Contains(ua, "marineris") {
			t.Errorf("client name %q", ua)
		}
	}
}

func TestDigestWithAnAnonymousToken(t *testing.T) {
	for _, field := range []string{"token", "access_token"} {
		tokens := newSite(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintf(w, `{%q:"anonymous"}`, field) })
		reg := newSite(t, asksToken(tokens.URL+"/token?kept=1"))
		if d, err := clientFor(reg, tokens).Digest(t.Context(), reg.host()+"/app"); err != nil || d != someDigest {
			t.Fatalf("%s: %q, %v", field, d, err)
		}
		asked := tokens.got()
		if len(asked) != 1 {
			t.Fatalf("%d token requests", len(asked))
		}
		q := asked[0].URL.Query()
		if q.Get("scope") != "repository:app:pull" || q.Get("service") != "the registry" || q.Get("kept") != "1" || len(q) != 3 {
			t.Errorf("token asked with %v", q)
		}
		if asked[0].Header.Get("Authorization") != "" || asked[0].UserAgent() != userAgent {
			t.Errorf("token asked with the headers %v", asked[0].Header)
		}
		for _, r := range reg.got() {
			if r.Method != http.MethodHead {
				t.Errorf("%s of a manifest", r.Method)
			}
		}
	}
}

func TestRedirectsAreFollowed(t *testing.T) {
	tokens := newSite(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"token":"anonymous"}`) })
	behind := newSite(t, asksToken(tokens.URL))
	front := newSite(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, behind.URL+r.URL.Path, http.StatusTemporaryRedirect)
	})
	if d, err := clientFor(front, behind, tokens).Digest(t.Context(), front.host()+"/app"); err != nil || d != someDigest {
		t.Errorf("%q, %v", d, err)
	}
	for _, r := range front.got() {
		if r.Header.Get("Authorization") != "" {
			t.Error("a host got the token meant for another")
		}
	}
}

func TestInternalAddressesAreRefused(t *testing.T) {
	inside := newSite(t, answerDigest)
	ask := func(what string, name string, sites ...*site) {
		t.Helper()
		_, err := clientFor(sites...).Digest(t.Context(), name)
		wantReason(t, what, err, InternalAddress)
	}
	ask("registry", inside.host()+"/app")
	ask("registry, by a name", strings.Replace(inside.host(), "127.0.0.1", "localhost", 1)+"/app")
	reg := newSite(t, asksToken(inside.URL))
	ask("token server", reg.host()+"/app", reg)
	reg = newSite(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, inside.URL, http.StatusFound) })
	ask("redirect of the registry", reg.host()+"/app", reg)
	tokens := newSite(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, inside.URL, http.StatusFound) })
	reg = newSite(t, asksToken(tokens.URL))
	ask("redirect of the token server", reg.host()+"/app", reg, tokens)
	if n := len(inside.got()); n != 0 {
		t.Errorf("%d requests reached the internal server", n)
	}

	_, err := New().Digest(t.Context(), inside.host()+"/app")
	wantReason(t, "the client of production", err, InternalAddress)
}

func TestPlainHTTPIsRefused(t *testing.T) {
	reached := false
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		answerDigest(w, r)
	}))
	defer plain.Close()
	allowed := netip.MustParseAddrPort(plain.Listener.Addr().String())

	for what, h := range map[string]http.HandlerFunc{
		"token server": asksToken(plain.URL),
		"redirect":     func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, plain.URL, http.StatusFound) },
	} {
		reg := newSite(t, h)
		roots := x509.NewCertPool()
		roots.AddCert(reg.Certificate())
		c := NewWithHTTP(publichttp.NewTestClient(5*time.Second, roots, allowed, netip.MustParseAddrPort(reg.host())))
		_, err := c.Digest(t.Context(), reg.host()+"/app")
		wantReason(t, what, err, RegistryError)
	}
	c := NewWithHTTP(publichttp.NewTestClient(5*time.Second, nil, allowed))
	_, err := c.Digest(t.Context(), plain.Listener.Addr().String()+"/app")
	wantReason(t, "registry", err, RegistryError)
	if reached {
		t.Error("a request went out over HTTP")
	}
}

func TestReasonsOfTheRegistry(t *testing.T) {
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
	}
	header := func(k, v string, code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(k, v)
			w.WriteHeader(code)
		}
	}
	for what, tc := range map[string]struct {
		h    http.HandlerFunc
		want Reason
	}{
		"not found":                {status(404), NotFound},
		"forbidden":                {status(403), SignInRequired},
		"no challenge":             {status(401), SignInRequired},
		"password asked":           {header("WWW-Authenticate", `Basic realm="x"`, 401), SignInRequired},
		"too many requests":        {status(429), TooManyRequests},
		"broken":                   {status(502), RegistryError},
		"HEAD refused":             {status(405), RegistryError},
		"no digest":                {status(200), RegistryError},
		"not a digest":             {header("Docker-Content-Digest", "sha256:../../x", 200), RegistryError},
		"headers too large":        {header("X-Large", strings.Repeat("a", 1<<20), 200), RegistryError},
		"token server unreadable":  {header("WWW-Authenticate", `Bearer realm="https://a b"`, 401), RegistryError},
		"token server missing":     {header("WWW-Authenticate", `Bearer service="x"`, 401), RegistryError},
		"token server with a user": {header("WWW-Authenticate", `Bearer realm="https://u:p@127.0.0.1/"`, 401), RegistryError},
	} {
		reg := newSite(t, tc.h)
		_, err := clientFor(reg).Digest(t.Context(), reg.host()+"/app")
		wantReason(t, what, err, tc.want)
	}

	reg := newSite(t, answerDigest)
	_, err := clientFor(reg).Digest(t.Context(), reg.host()+"/app@sha256:"+strings.Repeat("0", 64))
	wantReason(t, "another digest than the one asked", err, RegistryError)
}

func TestReasonsOfTheTokenServer(t *testing.T) {
	for what, tc := range map[string]struct {
		code int
		body string
		want Reason
	}{
		"refuses":              {403, "", SignInRequired},
		"wants a password":     {401, "", SignInRequired},
		"too many requests":    {429, "", TooManyRequests},
		"not there":            {404, "", RegistryError},
		"broken":               {500, "", RegistryError},
		"not JSON":             {200, "<html>", RegistryError},
		"no token":             {200, "{}", RegistryError},
		"token too large":      {200, `{"token":"` + strings.Repeat("a", maxTokenSize) + `"}`, RegistryError},
		"token with a newline": {200, `{"token":"a\nHost: b"}`, RegistryError},
		"token refused":        {200, `{"token":"other"}`, SignInRequired},
	} {
		tokens := newSite(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.code)
			fmt.Fprint(w, tc.body)
		})
		reg := newSite(t, asksToken(tokens.URL))
		_, err := clientFor(reg, tokens).Digest(t.Context(), reg.host()+"/app")
		wantReason(t, what, err, tc.want)
	}
}

func TestReasonsWithoutAnAnswer(t *testing.T) {
	closed := newSite(t, answerDigest)
	c := clientFor(closed)
	closed.Close()
	_, err := c.Digest(t.Context(), closed.host()+"/app")
	wantReason(t, "nobody listens", err, NoNetwork)
	wantReason(t, "unknown host", requestError(&net.DNSError{Err: "no such host", IsNotFound: true}), NoNetwork)
	wantReason(t, "no answer of the DNS", requestError(&net.DNSError{Err: "i/o timeout", IsTimeout: true}), Timeout)
	_, err = c.Digest(t.Context(), "Not A Name")
	wantReason(t, "no name", err, NotFromRegistry)

	release := make(chan struct{})
	wait := func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
			// Ending normally would complete the answer, and the client could
			// read that end just before it closes.
			panic(http.ErrAbortHandler)
		}
	}
	slow := newSite(t, wait)
	slowBody := newSite(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		wait(w, r)
	})
	asking := newSite(t, asksToken(slowBody.URL))
	defer close(release)
	c = clientFor(slow, slowBody, asking)
	c.http.Timeout = 200 * time.Millisecond
	_, err = c.Digest(t.Context(), slow.host()+"/app")
	wantReason(t, "slow registry", err, Timeout)
	_, err = c.Digest(t.Context(), asking.host()+"/app")
	wantReason(t, "slow token", err, Timeout)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = c.Digest(ctx, slow.host()+"/app")
	var e *Error
	if !errors.Is(err, context.Canceled) || errors.As(err, &e) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestLastingReasons(t *testing.T) {
	for r, want := range map[Reason]bool{
		SignInRequired: true, NotFound: true, InternalAddress: true, NotFromRegistry: true,
		NoNetwork: false, Timeout: false, RegistryError: false, TooManyRequests: false,
	} {
		if r.Lasting() != want {
			t.Errorf("%s: lasting = %v", r, !want)
		}
	}
}
