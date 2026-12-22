// Package crowdsec is the client of CrowdSec's local API, with a machine
// account of Marineris's own (compose.yml registers it).
//
// Calls answer quickly or fail: with ErrNotAnswering when CrowdSec cannot be
// reached in time (ErrTooSlow when it was reached), with ErrRefused when it does
// not accept the account.
//
// What a machine account may do: read and create alerts, delete decisions,
// read allowlists. It may not read decisions: they come with their alert, or
// are read with the bouncer key (search.go).
package crowdsec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"time"
)

// Account is the name of Marineris's machine account (compose.yml).
const Account = "marineris"

// TrustedAllowlist is the allowlist that CrowdSec's container keeps equal to
// Marineris's Trusted addresses (compose.yml).
const TrustedAllowlist = "marineris"

// Timeout bounds a call, signing in included.
const Timeout = 5 * time.Second

const (
	// maxAnswer is Client.MaxAnswer, unless changed.
	maxAnswer = 64 << 20
	// renewBefore is how early a token is replaced.
	renewBefore = time.Minute
)

var (
	// ErrNotAnswering: CrowdSec is stopped, starting, unreachable or too slow.
	ErrNotAnswering = errors.New("CrowdSec does not answer") //nolint:staticcheck // CrowdSec is a name
	// ErrTooSlow is the ErrNotAnswering of a CrowdSec that was reached, and gave
	// no answer in time.
	ErrTooSlow = fmt.Errorf("%w in time", ErrNotAnswering)
	// ErrRefused: CrowdSec answers, but does not accept Marineris's account.
	ErrRefused = errors.New("CrowdSec refuses Marineris's account") //nolint:staticcheck // CrowdSec is a name
	// ErrFailed: CrowdSec answers that it could not do it.
	ErrFailed = errors.New("CrowdSec failed") //nolint:staticcheck // CrowdSec is a name
	// ErrNotFound: what the call is about does not exist.
	ErrNotFound = errors.New("CrowdSec does not know it") //nolint:staticcheck // CrowdSec is a name
)

// Client calls the local API. It is safe for concurrent use.
type Client struct {
	// Timeout bounds each call.
	Timeout time.Duration
	// BouncerKey returns the key that reads decisions; it is read again at each
	// call.
	BouncerKey func() (string, error)
	// CountFor is how long CommunityCount keeps its answer.
	CountFor time.Duration
	// Batch is how many alerts are asked for at once, fewer when they are long.
	Batch int
	// MaxAnswer bounds what is read of an answer, in bytes.
	MaxAnswer int64

	base     string
	password func() (string, error)
	http     *http.Client

	// signing holds the token; taking it is the right to read or replace it.
	signing chan token
	// counting holds the last count; taking it is the right to renew it.
	counting chan communityCount
}

type token struct {
	value   string
	expires time.Time
}

// New returns a client of the API at base. The password is read again at each
// sign-in, so a new one is taken without a restart.
func New(base string, password func() (string, error)) *Client {
	c := &Client{Timeout: Timeout, CountFor: CountFor, Batch: batchSize, MaxAnswer: maxAnswer, base: strings.TrimSuffix(base, "/"), password: password,
		signing: make(chan token, 1), counting: make(chan communityCount, 1),
		http: &http.Client{
			Transport:     &http.Transport{Proxy: nil, MaxIdleConns: 4, IdleConnTimeout: time.Minute},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}}
	c.signing <- token{}
	c.counting <- communityCount{}
	return c
}

// Check tells whether CrowdSec answers and accepts the account (nil).
func (c *Client) Check(ctx context.Context) error {
	return c.call(ctx, http.MethodGet, "/v1/heartbeat", nil, nil)
}

// call makes a signed-in request, and decodes its answer into out unless nil.
func (c *Client) call(ctx context.Context, method, path string, query url.Values, out any) error {
	return c.callWith(ctx, method, path, query, nil, out)
}

// callWith is call with a JSON body.
func (c *Client) callWith(ctx context.Context, method, path string, query url.Values, body []byte, out any) error {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	tok, err := c.token(ctx, "")
	if err != nil {
		return err
	}
	err = c.send(ctx, method, path, tok, body, out)
	if !errors.Is(err, errToken) {
		return err
	}
	// CrowdSec forgets every token when it restarts.
	if tok, err = c.token(ctx, tok); err != nil {
		return err
	}
	if err = c.send(ctx, method, path, tok, body, out); errors.Is(err, errToken) {
		return fmt.Errorf("%w: a new token is not accepted", ErrRefused)
	}
	return err
}

// token returns the current token, signing in when there is none, when it is
// about to expire or when it is the one that was just refused.
func (c *Client) token(ctx context.Context, refused string) (string, error) {
	var cur token
	select {
	case cur = <-c.signing:
	case <-ctx.Done():
		// Another call has been signing in all this time.
		return "", fmt.Errorf("%w: %w", ErrTooSlow, ctx.Err())
	}
	defer func() { c.signing <- cur }()
	if cur.value != "" && cur.value != refused && time.Until(cur.expires) > renewBefore {
		return cur.value, nil
	}
	cur = token{}
	password, err := c.password()
	if err != nil {
		return "", fmt.Errorf("%w: its password cannot be read: %w", ErrRefused, err)
	}
	body, err := json.Marshal(map[string]any{"machine_id": Account, "password": password, "scenarios": []string{}})
	if err != nil {
		return "", err
	}
	var signedIn struct {
		Token  string    `json:"token"`
		Expire time.Time `json:"expire"`
	}
	err = c.send(ctx, http.MethodPost, "/v1/watchers/login", "", body, &signedIn)
	if errors.Is(err, errToken) {
		return "", ErrRefused
	}
	if err != nil {
		return "", err
	}
	if signedIn.Token == "" {
		return "", fmt.Errorf("%w: no token in its answer", ErrFailed)
	}
	cur = token{signedIn.Token, signedIn.Expire}
	return cur.value, nil
}

// errTooLong is an answer longer than MaxAnswer.
var errTooLong = fmt.Errorf("%w: its answer is too long", ErrFailed)

// errToken is a 401: the token, or the password at sign-in, is not accepted.
var errToken = errors.New("not signed in")

func (c *Client) send(ctx context.Context, method, path, tok string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	return c.do(req, out)
}

// do sends a request, and decodes its answer into out unless nil.
func (c *Client) do(req *http.Request, out any) error {
	// CrowdSec signs in nobody whose agent is not "name/version".
	req.Header.Set("User-Agent", "marineris/1")
	reached := false
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { reached = true },
	}))
	noAnswer := func(err error) error {
		if reached && errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%w: %w", ErrTooSlow, err)
		}
		return fmt.Errorf("%w: %w", ErrNotAnswering, err)
	}
	res, err := c.http.Do(req) //nolint:gosec // CrowdSec's address comes from the process configuration
	if err != nil {
		return noAnswer(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, c.MaxAnswer+1))
	if err != nil {
		return noAnswer(err)
	}
	if int64(len(raw)) > c.MaxAnswer {
		return errTooLong
	}
	if res.StatusCode/100 != 2 {
		return refusal(res.StatusCode, raw)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%w: its answer cannot be read: %w", ErrFailed, err)
	}
	return nil
}

// refusal turns an error answer into one of the package's errors.
func refusal(status int, raw []byte) error {
	var answer struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &answer)
	switch {
	case status == http.StatusUnauthorized:
		return errToken
	case status == http.StatusForbidden:
		return fmt.Errorf("%w: %s", ErrRefused, answer.Message)
	// A decision that does not exist is answered with a 500.
	case status == http.StatusNotFound, strings.Contains(answer.Message, "doesn't exist"):
		return fmt.Errorf("%w: %s", ErrNotFound, answer.Message)
	}
	return fmt.Errorf("%w: HTTP %d: %s", ErrFailed, status, answer.Message)
}
