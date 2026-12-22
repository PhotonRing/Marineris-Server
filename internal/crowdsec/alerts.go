package crowdsec

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Origins of a decision, as CrowdSec writes them.
const (
	OriginDetection   = "crowdsec"
	OriginCommandLine = "cscli"
	OriginImport      = "cscli-import"
	OriginCommunity   = "CAPI"
	OriginLists       = "lists"
	// OriginMarineris marks the decisions posted by Marineris.
	OriginMarineris = "marineris"
)

// Alert is what CrowdSec noticed, or a manual decision, with the decisions
// taken: those that ended or were deleted are still there, with no time left.
type Alert struct {
	ID        int64      `json:"id"`
	CreatedAt time.Time  `json:"created_at"`
	Scenario  string     `json:"scenario"`
	Decisions []Decision `json:"decisions"`
}

// Decision is a measure against an address, a range or something else (a
// country), its Scope.
type Decision struct {
	ID       int64  `json:"id"`
	Origin   string `json:"origin"`
	Type     string `json:"type"`
	Scope    string `json:"scope"`
	Value    string `json:"value"`
	Scenario string `json:"scenario"`
	// Duration is the time left, negative once ended.
	Duration  string `json:"duration"`
	Simulated bool   `json:"simulated"`
}

// TimeLeft is how long the decision still holds; zero when it has ended.
func (d Decision) TimeLeft() time.Duration {
	left, err := time.ParseDuration(d.Duration)
	if err != nil || left < 0 {
		return 0
	}
	return left
}

// IsBan tells whether the decision refuses an address or a range now. Its
// Value may be written in any form: compare it with
// validate.ParseAddressRange.
func (d Decision) IsBan() bool {
	return d.Type == "ban" && !d.Simulated && d.TimeLeft() > 0 &&
		(strings.EqualFold(d.Scope, "ip") || strings.EqualFold(d.Scope, "range"))
}

// Downloaded tells whether the decision comes from the Community list or
// another list CrowdSec downloads, not from this server.
func (d Decision) Downloaded() bool { return d.Origin == OriginCommunity || d.Origin == OriginLists }

// AlertFilter narrows Alerts. Those of the downloaded lists are never
// returned: a single one holds the whole list.
type AlertFilter struct {
	// Active keeps the alerts with a decision that still holds.
	Active bool
}

// Alerts lists the alerts of this server, newest first, all of them: CrowdSec
// has no pages.
func (c *Client) Alerts(ctx context.Context, f AlertFilter) ([]Alert, error) {
	// Without a limit of 0, CrowdSec stops at 100.
	q := url.Values{"include_capi": {"false"}, "limit": {"0"}}
	if f.Active {
		q.Set("has_active_decision", "true")
	}
	var out []Alert
	if err := c.call(ctx, http.MethodGet, "/v1/alerts", q, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteDecision ends one decision; its alert stays. ErrNotFound when there
// is none with this ID. CrowdSec can also delete by address, but then takes
// the ranges that cover it too: that call is not offered.
func (c *Client) DeleteDecision(ctx context.Context, id int64) error {
	return c.call(ctx, http.MethodDelete, "/v1/decisions/"+strconv.FormatInt(id, 10), nil, nil)
}

// Allowlist is a named list of addresses and ranges that CrowdSec never bans.
type Allowlist struct {
	Name  string          `json:"name"`
	Items []AllowlistItem `json:"items"`
}

// AllowlistItem is an address or a range, written as it was typed: compare it
// with validate.ParseAddressRange.
type AllowlistItem struct {
	Value string `json:"value"`
	// Expiration is the zero time for an item that never ends.
	Expiration time.Time `json:"expiration"`
}

// Holds tells whether the item has not ended.
func (i AllowlistItem) Holds() bool {
	return i.Expiration.IsZero() || i.Expiration.After(time.Now())
}

// Allowlists returns every allowlist with its items: Marineris's own
// (TrustedAllowlist) and those made with cscli. The API only reads them.
func (c *Client) Allowlists(ctx context.Context) ([]Allowlist, error) {
	var out []Allowlist
	if err := c.call(ctx, http.MethodGet, "/v1/allowlists", url.Values{"with_content": {"true"}}, &out); err != nil {
		return nil, err
	}
	return out, nil
}
