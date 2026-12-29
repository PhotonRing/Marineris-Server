package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/crowdsec"
	"github.com/photonring/marineris-server/internal/validate"
)

// CrowdSecAPI is the subset of the CrowdSec client used by the API.
type CrowdSecAPI interface {
	// Check tells whether CrowdSec answers and accepts Marineris's account.
	Check(ctx context.Context) error
	Alerts(ctx context.Context, f crowdsec.AlertFilter, each func(batch []crowdsec.Alert, end bool) (more bool)) error
	Alert(ctx context.Context, id int64) (*crowdsec.Alert, error)
	DeleteDecision(ctx context.Context, id int64) error
	Allowlists(ctx context.Context) ([]crowdsec.Allowlist, error)
	Ban(ctx context.Context, b crowdsec.NewBan) error
	// DecisionsOn and CommunityCount: see crowdsec_search.go.
	DecisionsOn(ctx context.Context, address string) ([]crowdsec.Decision, error)
	CommunityCount(ctx context.Context) (int, error)
}

// noCrowdSec stands for CrowdSec when Marineris is not on its network.
type noCrowdSec struct{}

func (noCrowdSec) Check(context.Context) error { return crowdsec.ErrNotAnswering }
func (noCrowdSec) Alerts(context.Context, crowdsec.AlertFilter, func([]crowdsec.Alert, bool) bool) error {
	return crowdsec.ErrNotAnswering
}
func (noCrowdSec) Alert(context.Context, int64) (*crowdsec.Alert, error) {
	return nil, crowdsec.ErrNotAnswering
}
func (noCrowdSec) DeleteDecision(context.Context, int64) error { return crowdsec.ErrNotAnswering }
func (noCrowdSec) Allowlists(context.Context) ([]crowdsec.Allowlist, error) {
	return nil, crowdsec.ErrNotAnswering
}
func (noCrowdSec) Ban(context.Context, crowdsec.NewBan) error { return crowdsec.ErrNotAnswering }

// Why CrowdSec cannot be used.
const (
	codeCrowdSecSilent  = "crowdsec_not_answering"
	codeCrowdSecSlow    = "crowdsec_slow"
	codeCrowdSecRefused = "crowdsec_refused"
	codeCrowdSecFailed  = "crowdsec_failed"
)

// crowdsecSays puts these codes into words, for the pages and the Alerts.
var crowdsecSays = map[string]string{
	codeCrowdSecSilent:  "CrowdSec does not answer",
	codeCrowdSecSlow:    "CrowdSec takes too long to answer",
	codeCrowdSecRefused: "CrowdSec refuses Marineris's account: restart CrowdSec's container, which registers it again",
	codeCrowdSecFailed:  "CrowdSec answered with an error; see the log of Marineris",
}

// crowdsecError is the API's answer to a failed call to CrowdSec.
func crowdsecError(err error) *Error {
	status, code := http.StatusBadGateway, codeCrowdSecFailed
	switch {
	case errors.Is(err, crowdsec.ErrTooSlow):
		status, code = http.StatusServiceUnavailable, codeCrowdSecSlow
	case errors.Is(err, crowdsec.ErrNotAnswering):
		status, code = http.StatusServiceUnavailable, codeCrowdSecSilent
	case errors.Is(err, crowdsec.ErrRefused):
		code = codeCrowdSecRefused
	}
	return &Error{Status: status, Code: code, Message: crowdsecSays[code]}
}

// failedCrowdSec logs why a call failed and returns the API's answer: an old
// compose.yml when it explains the failure.
func (s *Server) failedCrowdSec(err error) *Error {
	s.Log.Warn("CrowdSec call failed", "err", err)
	if errors.Is(err, crowdsec.ErrNotAnswering) || errors.Is(err, crowdsec.ErrRefused) {
		// Not the request's context: its time may be what ran out.
		if s.oldCompose(context.Background()) {
			return oldComposeError()
		}
	}
	return crowdsecError(err)
}

// handleCrowdSecStatus says whether Bans are enforced and CrowdSec answers.
// "problem" is the code of what is wrong, empty when it answers; with an old
// compose.yml it is that, whatever CrowdSec would answer. "sharing" is
// the choice about detected attacks, "sharing_applied" whether CrowdSec runs
// with it.
func (s *Server) handleCrowdSecStatus(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	problem := ""
	if failed := s.crowdsecProblem(r.Context(), crowdsec.Timeout); failed != nil {
		problem = failed.Code
	}
	return ok(w, map[string]any{"enabled": rc.settings.CrowdSecEnabled, "answering": problem == "", "problem": problem,
		"community_count": s.communityCount(r.Context(), problem == ""),
		"sharing":         rc.settings.SharesDetections(), "sharing_applied": s.sharingApplied(r.Context(), rc.settings)})
}

// Where a Ban comes from.
const (
	banFromDetection   = "detection"
	banFromMarineris   = "marineris"
	banFromCommandLine = "command_line"
	banFromCommunity   = "community"
	banFromList        = "list"
	banFromElsewhere   = "other"
)

func banSource(a crowdsec.Alert, d crowdsec.Decision) string {
	if a.ByMarineris(d) {
		return banFromMarineris
	}
	switch d.Origin {
	case crowdsec.OriginDetection:
		return banFromDetection
	case crowdsec.OriginCommandLine, crowdsec.OriginImport:
		return banFromCommandLine
	case crowdsec.OriginCommunity:
		return banFromCommunity
	case crowdsec.OriginLists:
		return banFromList
	}
	return banFromElsewhere
}

// ban is an address or range refused now, whatever the number of decisions
// CrowdSec took against it.
type ban struct {
	Address string `json:"address"`
	IsRange bool   `json:"is_range"`
	// Since is the first decision, Until the end of the last one.
	Since   time.Time   `json:"since"`
	Until   time.Time   `json:"until"`
	Reasons []banReason `json:"reasons"`

	where     validate.AddressRange
	decisions []int64
}

type banReason struct {
	Reason string    `json:"reason"`
	Source string    `json:"source"`
	Until  time.Time `json:"until"`
}

// bansIn gathers the Bans of this server among alerts, one per address or
// range, the latest first.
func bansIn(alerts []crowdsec.Alert, now time.Time) []*ban {
	return gatherBans(alerts, now, func(d crowdsec.Decision) bool { return d.IsBan() && !d.Downloaded() })
}

// gatherBans does it for the decisions to keep, among those that refuse
// visitors.
func gatherBans(alerts []crowdsec.Alert, now time.Time, keep func(crowdsec.Decision) bool) []*ban {
	byAddress := map[validate.AddressRange]*ban{}
	out := []*ban{}
	for _, a := range alerts {
		for _, d := range a.Decisions {
			if !d.Refuses() || !keep(d) {
				continue
			}
			where, err := validate.ParseAddressRange(d.Value)
			if err != nil {
				continue // CrowdSec enforces no such value either
			}
			until := now.Add(d.TimeLeft()).UTC().Truncate(time.Second)
			b := byAddress[where]
			if b == nil {
				b = &ban{Address: where.String(), IsRange: where.IsRange(), Since: a.CreatedAt, Until: until, where: where}
				byAddress[where] = b
				out = append(out, b)
			}
			b.decisions = append(b.decisions, d.ID)
			if a.CreatedAt.Before(b.Since) {
				b.Since = a.CreatedAt
			}
			if until.After(b.Until) {
				b.Until = until
			}
			b.addReason(banReason{Reason: reasonOf(d), Source: banSource(a, d), Until: until})
		}
	}
	slices.SortStableFunc(out, func(a, b *ban) int {
		return cmp.Or(b.Since.Compare(a.Since), strings.Compare(a.Address, b.Address))
	})
	return out
}

// addReason adds a reason, once, with its latest end.
func (b *ban) addReason(r banReason) {
	for i, known := range b.Reasons {
		if known.Reason == r.Reason && known.Source == r.Source {
			if r.Until.After(known.Until) {
				b.Reasons[i].Until = r.Until
			}
			return
		}
	}
	b.Reasons = append(b.Reasons, r)
}

// activeAlerts reads every alert of this server with a decision that still
// holds, without its events, which nobody needs to know the Bans.
func (s *Server) activeAlerts(ctx context.Context) ([]crowdsec.Alert, error) {
	var all []crowdsec.Alert
	err := s.CrowdSec.Alerts(ctx, crowdsec.AlertFilter{Active: true}, func(batch []crowdsec.Alert, _ bool) bool {
		for _, a := range batch {
			a.Events = nil
			all = append(all, a)
		}
		return true
	})
	if err != nil {
		return nil, s.failedCrowdSec(err)
	}
	return all, nil
}

// currentBans asks CrowdSec for the Bans of this server.
func (s *Server) currentBans(ctx context.Context) ([]*ban, error) {
	alerts, err := s.activeAlerts(ctx)
	if err != nil {
		return nil, err
	}
	return bansIn(alerts, time.Now()), nil
}

func (s *Server) handleBanList(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	bans, err := s.currentBans(r.Context())
	if err != nil {
		return err
	}
	return ok(w, bans)
}

// auditedAddress is an address as typed, for the audit log: short, and
// without anything that could be taken for something else.
func auditedAddress(typed string) string {
	if len(typed) > 64 {
		typed = typed[:64]
	}
	return strings.Trim(strconv.QuoteToASCII(typed), `"`)
}

// handleBanLift ends the Ban of exactly one address or range. The ranges that
// cover it stay banned, and the answer names them. It also says which
// downloaded list still bans the address.
func (s *Server) handleBanLift(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	const action = "ban.lift"
	var req struct {
		Address string `json:"address"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	typed := strings.TrimSpace(req.Address)
	where, err := validate.ParseAddressRange(typed)
	if err != nil {
		return s.auditRefusal(r, rc, action, auditedAddress(typed), "", fieldError("address", err.Error()))
	}
	address := where.String()
	bans, err := s.currentBans(r.Context())
	if err != nil {
		return s.auditRefusal(r, rc, action, address, "", err)
	}
	var target *ban
	covering := []string{}
	for _, b := range bans {
		switch {
		case b.where == where:
			target = b
		case b.where.Covers(where):
			covering = append(covering, b.Address)
		}
	}
	if target == nil {
		msg := address + " is not banned by this server"
		if len(covering) > 0 {
			msg = fmt.Sprintf("%s has no Ban of its own: it is in the banned range %s", address, strings.Join(covering, ", "))
		}
		return s.auditRefusal(r, rc, action, address, "", &Error{Status: http.StatusNotFound, Code: "not_banned", Message: msg,
			Details: map[string]any{"still_covered_by": covering}})
	}
	if err := s.endDecisions(r.Context(), target); err != nil {
		return s.auditRefusal(r, rc, action, address, err.Message+": ", err)
	}
	s.audit(r, rc, action, address, true, "")
	return ok(w, map[string]any{"address": address, "still_covered_by": covering, "still_banned_by": s.stillBannedBy(r.Context(), where)})
}

// endDecisions deletes the decisions of a Ban by their ID. The error says how
// far it went.
func (s *Server) endDecisions(ctx context.Context, b *ban) *Error {
	var failed *Error
	ended := 0
	for _, id := range b.decisions {
		err := s.CrowdSec.DeleteDecision(ctx, id)
		if err == nil || errors.Is(err, crowdsec.ErrNotFound) { // it ended meanwhile
			ended++
			continue
		}
		failed = s.failedCrowdSec(err)
		if !errors.Is(err, crowdsec.ErrFailed) {
			break // the others would fail the same way
		}
	}
	if failed == nil {
		return nil
	}
	why := failed.Message
	failed.Message = fmt.Sprintf("%s is still banned: %s", b.Address, why)
	if ended > 0 {
		failed.Message = fmt.Sprintf("%s is still banned: only %d of its %d Bans were lifted: %s", b.Address, ended, len(b.decisions), why)
	}
	return failed
}
