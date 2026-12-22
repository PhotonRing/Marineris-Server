package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/photonring/marineris-server/internal/authelia"
	"github.com/photonring/marineris-server/internal/caddy"
	"github.com/photonring/marineris-server/internal/configmgr"
	"github.com/photonring/marineris-server/internal/store"
)

// The Authelia settings (sessions, Login ban, password policy) are read by
// every Administrator and changed by the Owner and Proxy & SSO
// Administrators.

func autheliaSettingsView(st store.AutheliaSettings) map[string]any {
	return map[string]any{"settings": st, "limits": authelia.Limits()}
}

func (s *Server) handleAutheliaSettingsGet(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	return ok(w, autheliaSettingsView(rc.settings.Authelia))
}

func (s *Server) handleAutheliaSettingsPut(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var next store.AutheliaSettings
	if err := decode(r, &next); err != nil {
		return err
	}
	if err := authelia.ValidateSettings(next); err != nil {
		return err
	}
	if next == rc.settings.Authelia {
		return ok(w, autheliaSettingsView(next))
	}
	err := s.Configs.SaveAutheliaSettings(context.WithoutCancel(r.Context()), rc.actor(), "Authelia settings changed", next)
	s.audit(r, rc, "authelia.settings", "", err == nil, autheliaSettingsDiff(rc.settings.Authelia, next))
	if err != nil {
		return saveError(err)
	}
	return ok(w, autheliaSettingsView(next))
}

// autheliaSettingsDiff lists the changed settings with their old and new
// values, for the audit log.
func autheliaSettingsDiff(a, b store.AutheliaSettings) string {
	var out []string
	after := authelia.SettingValues(b)
	for i, old := range authelia.SettingValues(a) {
		if old != after[i] {
			out = append(out, old.Field+": "+old.String()+" → "+after[i].String())
		}
	}
	return strings.Join(out, "; ")
}

// saveError answers a save on the Proxy & SSO page that was not applied. A
// configuration refused by validation is the request's fault (400, with the
// validator's output); any other failure is the server's. Only for the Owner
// and Proxy & SSO Administrators: the details may quote an Override.
func saveError(err error) error {
	var oe *authelia.OverrideError
	if errors.As(err, &oe) {
		return &Error{Status: http.StatusBadRequest, Code: "override_refused", Message: oe.Error(), Details: map[string]string{"key": oe.Key}}
	}
	var co *caddy.OverrideError
	if errors.As(err, &co) {
		return &Error{Status: http.StatusBadRequest, Code: "override_refused", Message: co.Error(),
			Details: map[string]any{"operation": co.Operation, "action": co.Action, "anchor": co.Anchor, "key": co.Path}}
	}
	var ae *configmgr.ApplyError
	var le *caddy.LoadError // Caddy validates a configuration by loading it
	if errors.As(err, &ae) && (ae.Stage == "validate" || errors.As(err, &le) && ae.Stage == "apply") {
		return &Error{Status: http.StatusBadRequest, Code: "invalid_config",
			Message: "the change would produce an invalid configuration", Details: []string{ae.Err.Error()}}
	}
	return detailed(err)
}

// detailed answers the Owner or a Proxy & SSO Administrator with the whole
// reason of a failed apply, which other Administrators are not shown.
func detailed(err error) error {
	var ae *configmgr.ApplyError
	if errors.As(err, &ae) && ae.Overridden {
		return &Error{Status: http.StatusBadGateway, Code: "apply_failed", Message: ae.Detail()}
	}
	return err
}
