package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/photonring/marineris-server/internal/auth"
	"github.com/photonring/marineris-server/internal/crowdsec"
	"github.com/photonring/marineris-server/internal/validate"
)

const (
	maxBanReason = 200
	// maxNamed bounds how many addresses a refusal names.
	maxNamed = 3
)

// banDurations are how long a Ban made by an Administrator can last; the first
// one when none is asked.
var banDurations = []struct {
	name   string
	length time.Duration
}{
	{"4h", 4 * time.Hour},
	{"1d", 24 * time.Hour},
	{"7d", 7 * 24 * time.Hour},
	{"30d", 30 * 24 * time.Hour},
	{"1y", 365 * 24 * time.Hour},
}

func banDuration(asked string) (time.Duration, error) {
	if asked == "" {
		return banDurations[0].length, nil
	}
	names := make([]string, 0, len(banDurations))
	for _, d := range banDurations {
		if d.name == asked {
			return d.length, nil
		}
		names = append(names, d.name)
	}
	return 0, fieldError("duration", "must be one of "+strings.Join(names, ", "))
}

// plainReason is a reason as CrowdSec keeps it: plain, visible text.
func plainReason(typed string) (string, error) {
	reason := sharedText(typed)
	if utf8.RuneCountInString(reason) > maxBanReason {
		return "", fieldError("reason", fmt.Sprintf("is limited to %d characters", maxBanReason))
	}
	if err := validate.VisibleText(reason); err != nil {
		return "", fieldError("reason", err.Error())
	}
	return reason, nil
}

// handleBanAdd bans an address or a range for a set time.
func (s *Server) handleBanAdd(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	const action = "ban.add"
	var req struct {
		Address  string `json:"address"`
		Duration string `json:"duration"`
		Reason   string `json:"reason"`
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
	refuse := func(err error) error { return s.auditRefusal(r, rc, action, address, "", err) }
	if err := where.CheckWidth(); err != nil {
		return refuse(fieldError("address", err.Error()))
	}
	length, err := banDuration(req.Duration)
	if err != nil {
		return refuse(err)
	}
	reason, err := plainReason(req.Reason)
	if err != nil {
		return refuse(err)
	}
	if err := s.checkBannable(r, where); err != nil {
		return refuse(err)
	}
	until := time.Now().Add(length).UTC().Truncate(time.Second)
	err = s.CrowdSec.Ban(r.Context(), crowdsec.NewBan{Address: address, IsRange: where.IsRange(), Reason: reason, Duration: length})
	if errors.Is(err, crowdsec.ErrNotAnswering) {
		failed := s.failedCrowdSec(err)
		failed.Message = address + " may be banned or not: CrowdSec stopped answering. Look at the list of Bans before trying again"
		return refuse(failed)
	}
	if err != nil {
		return refuse(s.notBanned(address, err))
	}
	s.audit(r, rc, action, address, true, "until "+until.Format(time.RFC3339))
	return ok(w, map[string]any{"address": address, "is_range": where.IsRange(), "until": until})
}

// notBanned is the answer when CrowdSec failed before any Ban was made.
func (s *Server) notBanned(address string, err error) *Error {
	failed := s.failedCrowdSec(err)
	failed.Message = address + " is not banned: " + failed.Message
	return failed
}

// checkBannable refuses to ban what must never be: CrowdSec checks nothing of
// a Ban it is given, not even its own allowlists.
func (s *Server) checkBannable(r *http.Request, where validate.AddressRange) error {
	refusal := func(code, met string) error {
		return &Error{Status: http.StatusConflict, Code: code, Message: fmt.Sprintf("%s cannot be banned: it overlaps %s", where, met),
			Details: map[string]string{"field": "address"}}
	}
	if special := where.Special(); special != "" {
		return refusal("special_address", special)
	}
	// Without the zone of a link-local address, which only the server's own
	// network has.
	ip, _, _ := strings.Cut(auth.ClientIP(r), "%")
	own, err := validate.ParseAddressRange(ip)
	if err != nil {
		return fmt.Errorf("the Administrator's own address %q: %w", ip, err)
	}
	if where.Overlaps(own) {
		return refusal("own_address", "your current address, "+own.String())
	}
	// CrowdSec first: it may take seconds, in which an address can become
	// trusted.
	elsewhere, err := s.trustedElsewhere(r.Context(), where)
	if err != nil {
		return s.notBanned(where.String(), err)
	}
	trusted, err := s.Store.TrustedAddresses(r.Context())
	if err != nil {
		return err
	}
	var met []string
	for _, a := range trusted {
		t, err := validate.ParseAddressRange(a.Address)
		if err != nil {
			return fmt.Errorf("trusted address %d: %w", a.ID, err)
		}
		if t.Overlaps(where) {
			met = append(met, t.String())
		}
	}
	switch {
	case len(met) == 1:
		return refusal("trusted_address", "the Trusted address "+met[0])
	case len(met) > maxNamed:
		return refusal("trusted_address", fmt.Sprintf("the Trusted addresses %s and %d more", strings.Join(met[:maxNamed], ", "), len(met)-maxNamed))
	case len(met) > 1:
		return refusal("trusted_address", "the Trusted addresses "+strings.Join(met, ", "))
	case elsewhere != "":
		return refusal("trusted_elsewhere", elsewhere)
	}
	return nil
}

// trustedElsewhere names the first item that overlaps where in the allowlists
// made with cscli, "" when there is none. Marineris's own list is left out: it
// follows the database, a little late.
func (s *Server) trustedElsewhere(ctx context.Context, where validate.AddressRange) (string, error) {
	lists, err := s.CrowdSec.Allowlists(ctx)
	if err != nil {
		return "", err
	}
	for _, l := range lists {
		if l.Name == crowdsec.TrustedAllowlist {
			continue
		}
		for _, item := range l.Items {
			// CrowdSec takes addresses and ranges only, in any form.
			if t, err := validate.ParseAddressRange(item.Value); err == nil && item.Holds() && t.Overlaps(where) {
				return fmt.Sprintf("%s, never banned either (“%s”, managed outside Marineris)", t, l.Name), nil
			}
		}
	}
	return "", nil
}
