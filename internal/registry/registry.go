// Package registry asks an image's registry which digest its name leads to
// now, without downloading anything: the digest Docker would get.
//
// It signs in nowhere, and only reaches public addresses over HTTPS: the
// registry, the token server it names and every redirect. Docker's own
// settings (mirrors, credentials, registries without HTTPS) are not used.
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/containerd/containerd/v2/core/remotes/docker/auth"
	"github.com/opencontainers/go-digest"

	"github.com/photonring/marineris-server/internal/publichttp"
)

// Reason says why an image has no answer.
type Reason string

const (
	// SignInRequired is also what many registries, Docker Hub first, answer
	// for an image that does not exist: they do not tell the two apart.
	SignInRequired  Reason = "sign_in_required"
	NotFound        Reason = "not_found"
	InternalAddress Reason = "internal_address"
	NotFromRegistry Reason = "not_from_registry"

	NoNetwork       Reason = "no_network"
	Timeout         Reason = "timeout"
	RegistryError   Reason = "registry_error"
	TooManyRequests Reason = "too_many_requests"
)

// Lasting tells the reasons that hold until someone changes something from
// those that may be gone at the next try.
func (r Reason) Lasting() bool {
	switch r {
	case SignInRequired, NotFound, InternalAddress, NotFromRegistry:
		return true
	}
	return false
}

// Error is a reason and its detail, which is for the logs.
type Error struct {
	Reason Reason
	Err    error
}

func (e *Error) Error() string { return fmt.Sprintf("registry: %s: %v", e.Reason, e.Err) }
func (e *Error) Unwrap() error { return e.Err }

const (
	// answerTimeout bounds each request, its redirects and body included.
	answerTimeout = 15 * time.Second
	maxTokenSize  = 256 << 10
	// userAgent says nothing of this server, not even that it runs Marineris.
	userAgent = "registry-client/1"
)

// manifestTypes are the manifests Docker accepts. Without the indexes, a
// registry would answer with the digest of one platform's image.
var manifestTypes = strings.Join([]string{
	"application/vnd.oci.image.index.v1+json",
	"application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.oci.image.manifest.v1+json",
	"application/vnd.docker.distribution.manifest.v2+json",
}, ", ")

// Client asks registries. It may be used by several goroutines.
type Client struct {
	http *http.Client
}

// New returns the client to use.
func New() *Client { return NewWithHTTP(publichttp.NewClient(answerTimeout)) }

// NewWithHTTP is New for tests, which give it a publichttp.NewTestClient that
// reaches their own registry.
func NewWithHTTP(c *http.Client) *Client { return &Client{http: c} }

// Digest returns the digest the name leads to now ("sha256:…"). Its error is an
// *Error, unless ctx was cancelled: the error is then ctx's, and says nothing
// of the image.
func (c *Client) Digest(ctx context.Context, name string) (string, error) {
	img, err := ParseName(name)
	if err != nil {
		return "", err
	}
	d, err := c.digest(ctx, img)
	if err != nil && errors.Is(ctx.Err(), context.Canceled) {
		return "", ctx.Err()
	}
	return d, err
}

func (c *Client) digest(ctx context.Context, img Image) (string, error) {
	ans, err := c.head(ctx, img.manifestURL(), "")
	if err != nil {
		return "", err
	}
	if ans.status == http.StatusUnauthorized {
		token, err := c.token(ctx, img, ans.header)
		if err != nil {
			return "", err
		}
		// Asked where the redirects led: that host wants the token, and Go
		// does not take it from one host to another.
		if ans, err = c.head(ctx, ans.from, token); err != nil {
			return "", err
		}
	}
	if ans.status != http.StatusOK {
		return "", statusError("registry", ans.status)
	}
	d, err := digest.Parse(ans.header.Get("Docker-Content-Digest"))
	if err != nil {
		return "", &Error{RegistryError, fmt.Errorf("digest in the answer: %w", err)}
	}
	if img.Digest != "" && d.String() != img.Digest {
		return "", &Error{RegistryError, errors.New("the answer is about another digest")}
	}
	return d.String(), nil
}

// answer is what a registry says of a manifest.
type answer struct {
	status int
	header http.Header
	from   string // the address that answered, after the redirects
}

// head asks for a manifest's headers, never for the manifest: Docker Hub
// counts that one as a download.
func (c *Client) head(ctx context.Context, address, token string) (*answer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, address, nil)
	if err != nil {
		return nil, &Error{RegistryError, err}
	}
	req.Header.Set("Accept", manifestTypes)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return &answer{resp.StatusCode, resp.Header, resp.Request.URL.String()}, nil
}

// token gets the anonymous token the registry's refusal asks for.
func (c *Client) token(ctx context.Context, img Image, refusal http.Header) (string, error) {
	var params map[string]string
	for _, ch := range auth.ParseAuthHeader(refusal) {
		if ch.Scheme == auth.BearerAuth {
			params = ch.Parameters
			break
		}
	}
	if params == nil {
		return "", &Error{SignInRequired, errors.New("the registry takes no anonymous token")}
	}
	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Scheme != "https" || realm.Host == "" || realm.User != nil {
		return "", &Error{RegistryError, errors.New("the token server has no HTTPS address")}
	}
	q := realm.Query()
	if s := params["service"]; s != "" {
		q.Set("service", s)
	}
	scope := params["scope"]
	if scope == "" {
		scope = "repository:" + img.Repository + ":pull"
	}
	q.Set("scope", scope)
	realm.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return "", &Error{RegistryError, err}
	}
	resp, err := c.do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound: // the token server's address, not the image
		return "", &Error{RegistryError, errors.New("token server: HTTP 404")}
	default:
		return "", statusError("token server", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenSize+1))
	if err != nil {
		return "", requestError(err)
	}
	if len(body) > maxTokenSize {
		return "", &Error{RegistryError, errors.New("token server: answer too large")}
	}
	var given struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &given); err != nil {
		return "", &Error{RegistryError, errors.New("token server: answer is not the JSON expected")}
	}
	if given.Token == "" {
		given.Token = given.AccessToken
	}
	if given.Token == "" {
		return "", &Error{RegistryError, errors.New("token server: no token in the answer")}
	}
	return given.Token, nil
}

func (c *Client) do(req *http.Request) (*http.Response, error) {
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, requestError(err)
	}
	return resp, nil
}

// requestError gives the reason of a request without an answer.
func requestError(err error) *Error {
	var (
		dns *net.DNSError
		op  *net.OpError
		to  net.Error
	)
	switch {
	case errors.Is(err, publichttp.ErrNotPublic):
		return &Error{InternalAddress, err}
	case errors.As(err, &to) && to.Timeout():
		return &Error{Timeout, err}
	case errors.As(err, &dns), errors.As(err, &op) && op.Op == "dial":
		return &Error{NoNetwork, err}
	}
	return &Error{RegistryError, err}
}

// statusError gives the reason of a refusal.
func statusError(who string, status int) *Error {
	err := fmt.Errorf("%s: HTTP %d", who, status)
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return &Error{SignInRequired, err}
	case http.StatusNotFound:
		return &Error{NotFound, err}
	case http.StatusTooManyRequests:
		return &Error{TooManyRequests, err}
	}
	return &Error{RegistryError, err}
}
