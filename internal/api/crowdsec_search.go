package api

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/crowdsec"
	"github.com/photonring/marineris-server/internal/validate"
)

func (noCrowdSec) DecisionsOn(context.Context, string) ([]crowdsec.Decision, error) {
	return nil, crowdsec.ErrNotAnswering
}
func (noCrowdSec) CommunityCount(context.Context) (int, error) { return 0, crowdsec.ErrNotAnswering }

// communityCount is the size of the Community list for the status; nil when it
// cannot be read.
func (s *Server) communityCount(ctx context.Context, answering bool) *int {
	if !answering {
		return nil
	}
	n, err := s.CrowdSec.CommunityCount(ctx)
	if err != nil {
		s.Log.Warn("the Community list cannot be counted", "err", err)
		return nil
	}
	return &n
}

// Who decided a Ban found by the search. Only this server's can be lifted.
const (
	bannedByServer    = "server"
	bannedByCommunity = "community"
	bannedByList      = "list"
)

// foundBan is a Ban that covers the address searched for.
type foundBan struct {
	By      string      `json:"by"`
	Address string      `json:"address"`
	IsRange bool        `json:"is_range"`
	Until   time.Time   `json:"until"`
	Reasons []banReason `json:"reasons"`
}

// bansOn gathers the Bans that cover an address: this server's first, and the
// address's own before those of ranges.
func bansOn(where validate.AddressRange, alerts []crowdsec.Alert, now time.Time) []foundBan {
	out := []foundBan{}
	for _, by := range []struct {
		name string
		keep func(crowdsec.Decision) bool
	}{
		{bannedByServer, func(d crowdsec.Decision) bool { return !d.Downloaded() }},
		{bannedByCommunity, func(d crowdsec.Decision) bool { return d.Origin == crowdsec.OriginCommunity }},
		{bannedByList, func(d crowdsec.Decision) bool { return d.Origin == crowdsec.OriginLists }},
	} {
		first := len(out)
		for _, b := range gatherBans(alerts, now, by.keep) {
			if b.where.Covers(where) {
				out = append(out, foundBan{by.name, b.Address, b.IsRange, b.Until, b.Reasons})
			}
		}
		slices.SortStableFunc(out[first:], func(a, b foundBan) int {
			switch {
			case a.IsRange == b.IsRange:
				return cmp.Compare(a.Address, b.Address)
			case b.IsRange:
				return -1
			}
			return 1
		})
	}
	return out
}

// handleBanSearch tells whether an address is banned, by what and until when.
// It says no only when both of CrowdSec's answers do: what holds for this
// address, downloaded lists included, and the Bans of this server, as listed
// and lifted.
func (s *Server) handleBanSearch(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	where, err := validate.ParseAddressRange(strings.TrimSpace(r.URL.Query().Get("address")))
	if err != nil {
		return fieldError("address", "must be an IP address, such as 192.0.2.7 or 2001:db8::7")
	}
	if where.IsRange() {
		return fieldError("address", "must be one IP address, not a range")
	}
	decisions, err := s.CrowdSec.DecisionsOn(r.Context(), where.String())
	if err != nil {
		return s.failedCrowdSec(err)
	}
	alerts, err := s.CrowdSec.Alerts(r.Context(), crowdsec.AlertFilter{Active: true})
	if err != nil {
		return s.failedCrowdSec(err)
	}
	// What the list holds is known better there: its alert says who took it.
	listed := map[int64]bool{}
	for _, a := range alerts {
		for _, d := range a.Decisions {
			listed[d.ID] = true
		}
	}
	others := slices.DeleteFunc(decisions, func(d crowdsec.Decision) bool { return listed[d.ID] })
	bans := bansOn(where, append(alerts, crowdsec.Alert{Decisions: others}), time.Now())
	return ok(w, map[string]any{"address": where.String(), "banned": len(bans) > 0, "bans": bans})
}
