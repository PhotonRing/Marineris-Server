package crowdsec

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// CountFor is how long the size of the Community list is kept: CrowdSec has no
// call that counts, so the whole list is read (2 MB).
const CountFor = 5 * time.Minute

type communityCount struct {
	addresses int
	read      time.Time
}

// DecisionsOn lists the decisions that hold for one address: its own and those
// of the ranges around it, the downloaded lists included. CrowdSec misses the
// IPv4 ranges typed as IPv6 (::ffff:192.0.2.0/120), which Alerts returns.
func (c *Client) DecisionsOn(ctx context.Context, address string) ([]Decision, error) {
	return c.decisions(ctx, url.Values{"ip": {address}})
}

// CommunityCount is how many addresses and ranges the Community list bans, as
// of CountFor ago at most. A failure is not kept.
func (c *Client) CommunityCount(ctx context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	var last communityCount
	select {
	case last = <-c.counting:
	case <-ctx.Done():
		return 0, fmt.Errorf("%w: %w", ErrNotAnswering, ctx.Err())
	}
	defer func() { c.counting <- last }()
	if time.Since(last.read) < c.CountFor {
		return last.addresses, nil
	}
	list, err := c.decisions(ctx, url.Values{"origins": {OriginCommunity}})
	if err != nil {
		return 0, err
	}
	banned := map[string]bool{}
	for _, d := range list {
		if d.IsBan() && d.Origin == OriginCommunity {
			banned[d.Value] = true
		}
	}
	last = communityCount{len(banned), time.Now()}
	return last.addresses, nil
}

// decisions reads the decisions that hold now, with the bouncer key.
func (c *Client) decisions(ctx context.Context, query url.Values) ([]Decision, error) {
	if c.BouncerKey == nil {
		return nil, fmt.Errorf("%w: no bouncer key", ErrRefused)
	}
	key, err := c.BouncerKey()
	if err != nil {
		return nil, fmt.Errorf("%w: the bouncer key cannot be read: %w", ErrRefused, err)
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/v1/decisions?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Api-Key", key)
	var out []Decision
	if err := c.do(req, &out); err != nil {
		if errors.Is(err, errToken) || errors.Is(err, ErrRefused) {
			return nil, fmt.Errorf("%w: the bouncer key is not accepted", ErrRefused)
		}
		return nil, err
	}
	return out, nil
}
