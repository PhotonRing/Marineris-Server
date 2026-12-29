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
	"net/http"
	"net/url"
	"strings"

	"github.com/photonring/marineris-server/internal/message"
	"github.com/photonring/marineris-server/internal/outbound"
	"github.com/photonring/marineris-server/internal/secrets"
)

const userAgent = "Marineris"

// Target is where a webhook leads, and the token that goes there. The two are
// sealed together: a token only ever goes with the address it was typed for.
type Target struct {
	Address string `json:"address"`
	Token   string `json:"token,omitempty"`
	// Place is the kind of the address when it was typed (package outbound).
	Place outbound.Place `json:"place"`
}

func sealContext(id int64) string { return fmt.Sprintf("webhook:%d", id) }

// Seal encrypts the target of the webhook in row id.
func Seal(box *secrets.Box, id int64, t Target) (string, error) {
	return seal(box, sealContext(id), t)
}

// Open decrypts it.
func Open(box *secrets.Box, id int64, sealed string) (Target, error) {
	return open(box, sealContext(id), sealed)
}

func seal(box *secrets.Box, context string, t Target) (string, error) {
	b, err := json.Marshal(t)
	if err != nil {
		return "", err
	}
	return box.Seal(b, context)
}

func open(box *secrets.Box, context, sealed string) (Target, error) {
	var t Target
	b, err := box.Open(sealed, context)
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
	// Why there was none, when it is known.
	Why outbound.Reason `json:"-"`
}

func (r Result) String() string {
	if r.Why != "" {
		return "not sent, " + r.Why.Text()
	}
	if r.Status == 0 {
		return "no answer"
	}
	return fmt.Sprintf("HTTP %d", r.Status)
}

// Client sends the messages.
type Client struct{ out *outbound.Client }

// New returns a Client that sends through out.
func New(out *outbound.Client) *Client { return &Client{out: out} }

// Send sends a message once. hosts are those of this server at this moment.
// Whatever goes wrong before an answer is a Result without a status.
func (c *Client) Send(ctx context.Context, hosts outbound.Hosts, f Format, t Target, m message.Message) Result {
	out, err := f.write(t, m)
	if err != nil {
		return Result{}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, out.address, bytes.NewReader(out.body))
	if err != nil {
		return Result{}
	}
	req.Header = out.header
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	a := c.out.Do(req, t.Place, hosts)
	return Result{OK: a.OK(), Status: a.Status, Why: a.Why}
}
