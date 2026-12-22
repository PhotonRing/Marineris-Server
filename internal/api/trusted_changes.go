package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/auth"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/validate"
)

// What the Trusted addresses tab asks beyond the list: what trusting an
// address would lift, the Administrator's own address, and changes.

// liftedBan is a Ban of this server that ends if an address is trusted.
type liftedBan struct {
	*ban
	// Wider: it also covers addresses that would not be trusted. CrowdSec
	// lifts it whole.
	Wider bool `json:"wider"`
}

// handleTrustedEffect says which Bans of this server trusting an address
// would lift, and changes nothing. An address that cannot be added is refused
// as handleTrustedAdd does. CrowdSec lifts every Ban that shares an address
// with it, those of the Community list too: they are not in the answer.
func (s *Server) handleTrustedEffect(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	where, err := validate.ParseAddressRange(strings.TrimSpace(r.URL.Query().Get("address")))
	if err == nil {
		err = where.CheckWidth()
	}
	if err != nil {
		return fieldError("address", err.Error())
	}
	trusted, err := s.Store.TrustedAddresses(r.Context())
	if err != nil {
		return err
	}
	for _, a := range trusted {
		if a.Address == where.String() {
			return alreadyTrusted(a.Address)
		}
	}
	bans, err := s.currentBans(r.Context())
	if err != nil {
		return err
	}
	lifts := []liftedBan{}
	for _, b := range bans {
		if b.where.Overlaps(where) {
			lifts = append(lifts, liftedBan{ban: b, Wider: !where.Covers(b.where)})
		}
	}
	return ok(w, map[string]any{"address": where.String(), "lifts": lifts})
}

// sharedAddresses are those a provider gives to its customers behind one
// public address (RFC 6598): Marineris sees them on a local network only.
var sharedAddresses = netip.MustParsePrefix("100.64.0.0/10")

// ownAddress is the address a request comes from, and what to trust for it:
// the address, or its /64 for IPv6, since devices change address within it.
// proposed is empty when the address is not a public one.
func ownAddress(ip string) (address, proposed string) {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip, ""
	}
	a = a.Unmap().WithZone("")
	switch {
	case !a.IsGlobalUnicast() || a.IsPrivate() || sharedAddresses.Contains(a):
		return a.String(), ""
	case a.Is6():
		return a.String(), netip.PrefixFrom(a, 64).Masked().String()
	}
	return a.String(), a.String()
}

// handleTrustedCurrent proposes the Administrator's current address.
func (s *Server) handleTrustedCurrent(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	address, proposed := ownAddress(auth.ClientIP(r))
	return ok(w, map[string]string{"address": address, "proposed": proposed})
}

// handleTrustedChange changes the note, or brings the end forward.
func (s *Server) handleTrustedChange(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	return s.changeTrusted(w, r, rc, "trusted_address.update", false)
}

// handleTrustedExtend also accepts a later end, or none: its route asks for a
// step-up, as adding does.
func (s *Server) handleTrustedExtend(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	return s.changeTrusted(w, r, rc, "trusted_address.extend", true)
}

func (s *Server) changeTrusted(w http.ResponseWriter, r *http.Request, rc *reqCtx, action string, mayExtend bool) error {
	id, err := idParam(r)
	if err != nil {
		return err
	}
	var req struct {
		Note   string     `json:"note"`
		EndsAt *time.Time `json:"ends_at"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	target := fmt.Sprintf("#%d", id)
	var changes []string
	err = s.Store.ChangeTrustedAddress(r.Context(), id, func(a *store.TrustedAddress) error {
		target = a.Address
		note, err := trustedNote(req.Note)
		if err != nil {
			return err
		}
		end, err := trustedEnd(req.EndsAt)
		if err != nil {
			return err
		}
		if !mayExtend && a.EndsAt != nil && (end == nil || end.After(*a.EndsAt)) {
			return &Error{Status: http.StatusConflict, Code: "later_end", Message: "a later end, or none, is a change of its own: it asks to confirm your identity"}
		}
		if note != a.Note {
			changes = append(changes, "note")
		}
		if was := trustedUntil(a.EndsAt); was != trustedUntil(end) {
			changes = append(changes, trustedUntil(end))
		}
		a.Note, a.EndsAt = note, end
		return nil
	})
	if errors.Is(err, store.ErrNotFound) {
		err = errTrustedGone
	}
	if err != nil {
		return s.auditRefusal(r, rc, action, target, "", err)
	}
	s.audit(r, rc, action, target, true, strings.Join(changes, ", "))
	return ok(w, map[string]any{"address": target})
}
