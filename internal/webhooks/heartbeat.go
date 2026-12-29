package webhooks

import (
	"context"
	"net/http"

	"github.com/photonring/marineris-server/internal/outbound"
	"github.com/photonring/marineris-server/internal/secrets"
)

// The Heartbeat goes to an address like that of a webhook, without a token, and
// says nothing but that it was called. There is one.
const heartbeatContext = "heartbeat"

// SealHeartbeat encrypts the address of the Heartbeat.
func SealHeartbeat(box *secrets.Box, t Target) (string, error) { return seal(box, heartbeatContext, t) }

// OpenHeartbeat decrypts it.
func OpenHeartbeat(box *secrets.Box, sealed string) (Target, error) {
	return open(box, heartbeatContext, sealed)
}

// Beat calls the address once. A route of this server is refused, whatever the
// hosts say: it would stop with the server.
func (c *Client) Beat(ctx context.Context, hosts outbound.Hosts, t Target) Result {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.Address, nil)
	if err != nil {
		return Result{}
	}
	req.Header.Set("User-Agent", userAgent)
	a := c.out.Do(req, t.Place, hosts.RefusingRoutes())
	return Result{OK: a.OK(), Status: a.Status, Why: a.Why}
}
