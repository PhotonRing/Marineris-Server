package crowdsec

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// NewBan is a Ban decided by an Administrator.
type NewBan struct {
	// Address is an address, or a range when IsRange, in canonical form.
	Address  string
	IsRange  bool
	Reason   string
	Duration time.Duration
}

// Ban refuses an address or a range from now on. Its origin is the command
// line's: CrowdSec keeps to itself the decisions made by hand, which it tells by
// this origin alone, and shares every other one with its reason. The account
// that posts it says that it comes from Marineris (Alert.ByMarineris).
// CrowdSec applies none of its allowlists to it: the caller checks them.
// After ErrNotAnswering, the Ban may have been made.
func (c *Client) Ban(ctx context.Context, b NewBan) error {
	scope, where := "Ip", "ip"
	if b.IsRange {
		scope, where = "Range", "range"
	}
	// The duration counts from start_at. CrowdSec refuses an alert without
	// any one of these fields, the empty ones included.
	now := time.Now().UTC().Format(time.RFC3339)
	body, err := json.Marshal([]map[string]any{{
		"scenario": b.Reason, "scenario_hash": "", "scenario_version": "", "message": b.Reason,
		"start_at": now, "stop_at": now, "events": []any{}, "events_count": 1,
		"capacity": 0, "leakspeed": "0", "simulated": false,
		"source": map[string]any{"scope": scope, "value": b.Address, where: b.Address},
		"decisions": []map[string]any{{
			"origin": OriginCommandLine, "type": "ban", "scope": scope, "value": b.Address,
			"scenario": b.Reason, "duration": b.Duration.String(),
		}},
	}})
	if err != nil {
		return err
	}
	return c.callWith(ctx, http.MethodPost, "/v1/alerts", nil, body, nil)
}
