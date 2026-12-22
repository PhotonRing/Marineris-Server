package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/crowdsec"
	"github.com/photonring/marineris-server/internal/secrets"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/validate"
)

// Trusted addresses: the database holds them, a file gives those in force to
// CrowdSec's container, and the container makes CrowdSec's allowlist the same
// (compose.yml, ADR 0006).

const (
	// maxTrusted bounds the list: the container handles it on command lines.
	maxTrusted     = 1000
	maxTrustedNote = 200
	// trustedEvery is how often ends are looked for: an address leaves the
	// file within a minute of its end.
	trustedEvery = 30 * time.Second
)

// KeepTrustedAddresses writes the file at start-up, then whenever an address
// has ended or the file is not what it should be, until ctx ends.
func (s *Server) KeepTrustedAddresses(ctx context.Context) {
	t := time.NewTicker(trustedEvery)
	defer t.Stop()
	for {
		s.syncTrusted(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// syncTrusted is writeTrusted for a change that is already saved: a failure
// goes to the log, and KeepTrustedAddresses tries again.
func (s *Server) syncTrusted(ctx context.Context) {
	if err := s.writeTrusted(context.WithoutCancel(ctx)); err != nil {
		s.Log.Error("the Trusted addresses could not be given to CrowdSec, trying again soon", "err", err)
	}
}

// writeTrusted forgets the addresses whose end has come and gives the others
// to CrowdSec's container: canonical addresses, one per line, and nothing else
// that a person typed.
func (s *Server) writeTrusted(ctx context.Context) error {
	s.trustedMu.Lock()
	defer s.trustedMu.Unlock()
	ended, err := s.Store.EndTrustedAddresses(ctx)
	if err != nil {
		return err
	}
	for _, a := range ended {
		if err := s.Store.Audit(ctx, store.AuditEntry{Actor: "system", Action: "trusted_address.end", Target: a.Address, Success: true}); err != nil {
			s.Log.Error("audit write failed", "err", err)
		}
	}
	list, err := s.Store.TrustedAddresses(ctx)
	if err != nil {
		return err
	}
	var file bytes.Buffer
	for _, a := range list {
		where, err := validate.ParseAddressRange(a.Address)
		if err != nil {
			return fmt.Errorf("trusted address %d: %w", a.ID, err)
		}
		fmt.Fprintln(&file, where)
	}
	path := s.Config.TrustedAddressesPath()
	if now, err := os.ReadFile(path); err == nil && bytes.Equal(now, file.Bytes()) { //nolint:gosec // path from the process configuration
		return nil
	}
	return secrets.WriteFileAtomic(path, file.Bytes(), 0o640, false)
}

// trustedView is a Trusted address with what CrowdSec knows of it.
type trustedView struct {
	*store.TrustedAddress
	IsRange bool `json:"is_range"`
	// Applied: CrowdSec has it. Otherwise it waits.
	Applied bool `json:"applied"`
}

func viewTrusted(a *store.TrustedAddress, applied map[validate.AddressRange]bool) trustedView {
	where, err := validate.ParseAddressRange(a.Address)
	return trustedView{TrustedAddress: a, IsRange: where.IsRange(), Applied: err == nil && applied[where]}
}

// outsideAddress is an address or a range that CrowdSec never bans because of
// an allowlist made with cscli: Marineris only shows it.
type outsideAddress struct {
	Address string     `json:"address"`
	IsRange bool       `json:"is_range"`
	List    string     `json:"list"`
	EndsAt  *time.Time `json:"ends_at"`
}

// allowedItem is an address or a range that one of CrowdSec's allowlists holds
// now.
type allowedItem struct {
	where  validate.AddressRange
	list   string
	endsAt *time.Time // nil for no end
}

// allowlisted reads what CrowdSec's allowlists hold, Marineris's own
// (TrustedAllowlist) and those made with cscli.
func (s *Server) allowlisted(ctx context.Context) ([]allowedItem, error) {
	lists, err := s.CrowdSec.Allowlists(ctx)
	if err != nil {
		return nil, err
	}
	var out []allowedItem
	for _, l := range lists {
		for _, item := range l.Items {
			// CrowdSec takes addresses and ranges only, in any form.
			where, err := validate.ParseAddressRange(item.Value)
			if err != nil || !item.Holds() {
				continue
			}
			a := allowedItem{where: where, list: l.Name}
			if !item.Expiration.IsZero() {
				a.endsAt = &item.Expiration
			}
			out = append(out, a)
		}
	}
	return out, nil
}

// neverBanned asks CrowdSec which Trusted addresses it has, and what the
// allowlists made with cscli hold.
func (s *Server) neverBanned(ctx context.Context) (applied map[validate.AddressRange]bool, outside []outsideAddress, err error) {
	applied, outside = map[validate.AddressRange]bool{}, []outsideAddress{}
	items, err := s.allowlisted(ctx)
	if err != nil {
		return applied, outside, s.failedCrowdSec(err)
	}
	for _, item := range items {
		if item.list == crowdsec.TrustedAllowlist {
			applied[item.where] = true
			continue
		}
		outside = append(outside, outsideAddress{Address: item.where.String(), IsRange: item.where.IsRange(), List: item.list, EndsAt: item.endsAt})
	}
	return applied, outside, nil
}

// handleTrustedList lists the Trusted addresses, and those trusted outside
// Marineris. "problem" is the code of why CrowdSec could not be asked: the
// first all show as waiting then, and the others are unknown.
func (s *Server) handleTrustedList(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	list, err := s.Store.TrustedAddresses(r.Context())
	if err != nil {
		return err
	}
	problem := ""
	applied, outside, err := s.neverBanned(r.Context())
	var failed *Error
	if errors.As(err, &failed) {
		problem = failed.Code
	}
	out := make([]trustedView, 0, len(list))
	for _, a := range list {
		out = append(out, viewTrusted(a, applied))
	}
	return ok(w, map[string]any{"addresses": out, "outside": outside, "problem": problem})
}

// handleTrustedAdd saves a Trusted address, whether CrowdSec answers or not:
// its container applies it as soon as it can. With an old compose.yml it never
// would.
func (s *Server) handleTrustedAdd(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	const action = "trusted_address.add"
	var req struct {
		Address string     `json:"address"`
		Note    string     `json:"note"`
		EndsAt  *time.Time `json:"ends_at"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	typed := strings.TrimSpace(req.Address)
	where, err := validate.ParseAddressRange(typed)
	if err != nil {
		return s.auditRefusal(r, rc, action, auditedAddress(typed), "", fieldError("address", err.Error()))
	}
	a := &store.TrustedAddress{Address: where.String(), CreatedBy: rc.actor()}
	refuse := func(err error) error { return s.auditRefusal(r, rc, action, a.Address, "", err) }
	if err := where.CheckWidth(); err != nil {
		return refuse(fieldError("address", err.Error()))
	}
	if s.oldCompose(r.Context()) {
		return refuse(oldComposeError())
	}
	if a.Note, err = shortText("note", req.Note, maxTrustedNote); err != nil {
		return refuse(err)
	}
	if a.EndsAt, err = trustedEnd(req.EndsAt); err != nil {
		return refuse(err)
	}
	s.syncTrusted(r.Context()) // one that has just ended is not in the way
	list, err := s.Store.TrustedAddresses(r.Context())
	if err != nil {
		return err
	}
	if len(list) >= maxTrusted {
		return refuse(&Error{Status: http.StatusConflict, Code: "too_many", Message: fmt.Sprintf("there are already %d Trusted addresses, the most there can be", maxTrusted)})
	}
	err = s.Store.AddTrustedAddress(r.Context(), a)
	if errors.Is(err, store.ErrConflict) {
		return refuse(alreadyTrusted(a.Address))
	}
	if err != nil {
		return err
	}
	s.audit(r, rc, action, a.Address, true, trustedUntil(a.EndsAt))
	s.syncTrusted(r.Context())
	return ok(w, viewTrusted(a, nil))
}

func alreadyTrusted(address string) *Error {
	return &Error{Status: http.StatusConflict, Code: "already_trusted", Message: address + " is already a Trusted address"}
}

// trustedUntil is an end date in the audit log.
func trustedUntil(end *time.Time) string {
	if end == nil {
		return "no end"
	}
	return "until " + end.Format(time.RFC3339)
}

// trustedEnd is an end date as it is stored; nil for none.
func trustedEnd(asked *time.Time) (*time.Time, error) {
	if asked == nil {
		return nil, nil //nolint:nilnil // no end is a valid answer
	}
	end, now := asked.UTC().Truncate(time.Second), time.Now()
	switch {
	case !end.After(now):
		return nil, fieldError("ends_at", "must be in the future")
	case end.After(now.AddDate(100, 0, 0)):
		return nil, fieldError("ends_at", "is too far away: leave it empty for no end")
	}
	return &end, nil
}

var errTrustedGone = &Error{Status: http.StatusNotFound, Code: "not_found", Message: "this Trusted address is no longer there"}

// handleTrustedRemove ends the trust in an address: CrowdSec may ban it again
// once its container has taken it out.
func (s *Server) handleTrustedRemove(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	const action = "trusted_address.remove"
	id, err := idParam(r)
	if err != nil {
		return err
	}
	gone, err := s.Store.RemoveTrustedAddress(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		return s.auditRefusal(r, rc, action, fmt.Sprintf("#%d", id), "", errTrustedGone)
	}
	if err != nil {
		return err
	}
	s.audit(r, rc, action, gone.Address, true, "")
	s.syncTrusted(r.Context())
	return ok(w, map[string]any{"address": gone.Address})
}
