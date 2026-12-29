// Package webhooks sends messages to the addresses that Administrators chose,
// in the format of the app that receives them.
//
// The address of a webhook is often all it takes to write to it: like its
// token, it is stored sealed, and nothing here puts either of them, nor the
// error of a request (which holds the address), in a result.
package webhooks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/message"
	"github.com/photonring/marineris-server/internal/publichttp"
	"github.com/photonring/marineris-server/internal/secrets"
)

const (
	timeout = 15 * time.Second
	// maxAnswer is how much of an answer is read, to use the connection again.
	maxAnswer = 4 << 10
	userAgent = "Marineris"
)

// Target is where a webhook leads, and the token that goes there. The two are
// sealed together: a token only ever goes with the address it was typed for.
type Target struct {
	Address string `json:"address"`
	Token   string `json:"token,omitempty"`
}

func sealContext(id int64) string { return fmt.Sprintf("webhook:%d", id) }

// Seal encrypts the target of the webhook in row id.
func Seal(box *secrets.Box, id int64, t Target) (string, error) {
	b, err := json.Marshal(t)
	if err != nil {
		return "", err
	}
	return box.Seal(b, sealContext(id))
}

// Open decrypts it.
func Open(box *secrets.Box, id int64, sealed string) (Target, error) {
	var t Target
	b, err := box.Open(sealed, sealContext(id))
	if err != nil {
		return t, err
	}
	return t, json.Unmarshal(b, &t)
}

// Shown is what may be shown of the address: its scheme, and its host with the
// port, if it has one.
func (t Target) Shown() (scheme, host string) {
	u, err := url.Parse(t.Address)
	if err != nil {
		return "", ""
	}
	return u.Scheme, strings.ToLower(u.Host)
}

// Result is how a message was received.
type Result struct {
	// OK: any 2xx.
	OK bool `json:"ok"`
	// Status is that of the answer; 0 when there was none.
	Status int `json:"status"`
}

func (r Result) String() string {
	if r.Status == 0 {
		return "no answer"
	}
	return fmt.Sprintf("HTTP %d", r.Status)
}

// Client sends the messages.
type Client struct{ http *http.Client }

// New returns a Client that reaches public addresses only.
func New() *Client { return NewWithHTTP(publichttp.NewClient(timeout)) }

// NewWithHTTP is New for tests, which give it a publichttp.NewTestClient that
// reaches their own server.
func NewWithHTTP(c *http.Client) *Client {
	own := *c
	// A redirect would take the message, and its token, where nobody chose.
	own.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{http: &own}
}

// Send sends a message once. Whatever goes wrong before an answer is a Result
// without a status.
func (c *Client) Send(ctx context.Context, f Format, t Target, m message.Message) Result {
	out, err := f.write(t, m)
	if err != nil {
		return Result{}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, out.address, bytes.NewReader(out.body))
	if err != nil || req.URL.Scheme != "https" {
		return Result{}
	}
	req.Header = out.header
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return Result{}
	}
	defer resp.Body.Close()
	_, _ = io.CopyN(io.Discard, resp.Body, maxAnswer)
	return Result{OK: resp.StatusCode >= 200 && resp.StatusCode <= 299, Status: resp.StatusCode}
}
