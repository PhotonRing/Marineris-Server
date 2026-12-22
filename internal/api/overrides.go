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

// An Override is read and changed by the Owner and Proxy & SSO
// Administrators. Other Administrators see that it exists (overrideStates),
// never its text, the merged configuration or an error that may quote them.

type overrideState struct {
	Set bool `json:"set"`
	*store.Override
}

// overrideStates tells which components have an Override.
func (s *Server) overrideStates(ctx context.Context) (map[string]overrideState, error) {
	out := map[string]overrideState{configmgr.Caddy: {}, configmgr.Authelia: {}}
	list, err := s.Store.ListOverrides(ctx)
	for _, o := range list {
		out[o.Component] = overrideState{true, o}
	}
	return out, err
}

// seesOverrides tells whether the signed-in User may see what Overrides say.
func (s *Server) seesOverrides(ctx context.Context, rc *reqCtx) (bool, error) {
	return s.allowed(ctx, rc.user, ProxyAdmin)
}

// hideOverrides replaces the errors of versions made with an Override when the
// signed-in User may not see it. It returns seesOverrides.
func (s *Server) hideOverrides(ctx context.Context, rc *reqCtx, vs ...*store.ConfigVersion) (bool, error) {
	sees, err := s.seesOverrides(ctx, rc)
	if err != nil {
		return false, err
	}
	for _, v := range vs {
		if !sees && v.Overridden && v.Error != "" {
			v.Error = "refused or not healthy; it includes an Override, so only the Owner and Proxy & SSO Administrators see why"
		}
	}
	return sees, nil
}

func (s *Server) handleOverrideGet(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	c, err := component(r)
	if err != nil {
		return err
	}
	return s.answerOverride(w, r, c)
}

func (s *Server) answerOverride(w http.ResponseWriter, r *http.Request, component string) error {
	o, text, err := s.Configs.Override(r.Context(), component)
	if errors.Is(err, store.ErrNotFound) {
		return ok(w, map[string]any{"set": false, "text": ""})
	}
	if err != nil {
		return err
	}
	return ok(w, struct {
		overrideState
		Text string `json:"text"`
	}{overrideState{true, o}, text})
}

func (s *Server) handleOverridePut(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	c, err := component(r)
	if err != nil {
		return err
	}
	var in struct {
		Text string `json:"text"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := notEmpty(c, in.Text); err != nil {
		return saveError(err)
	}
	err = s.Configs.SaveOverride(context.WithoutCancel(r.Context()), rc.actor(), c, in.Text)
	s.audit(r, rc, "override.save", c, err == nil, "")
	if err != nil {
		return saveError(err)
	}
	return s.answerOverride(w, r, c)
}

func notEmpty(component, text string) error {
	const reason = "the Override is empty: delete it instead"
	switch {
	case strings.TrimSpace(text) != "":
		return nil
	case component == configmgr.Caddy:
		return &caddy.OverrideError{Reason: reason}
	}
	return &authelia.OverrideError{Reason: reason}
}

func (s *Server) handleOverrideDelete(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	c, err := component(r)
	if err != nil {
		return err
	}
	err = s.Configs.DeleteOverride(context.WithoutCancel(r.Context()), rc.actor(), c)
	if errors.Is(err, store.ErrNotFound) {
		return err
	}
	s.audit(r, rc, "override.delete", c, err == nil, "")
	if err != nil {
		return saveError(err)
	}
	return ok(w, map[string]bool{"ok": true})
}

// handleConfigPreview says whether an Override, or Authelia settings, would
// be accepted, and what they would change. Nothing is applied.
func (s *Server) handleConfigPreview(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	c, err := component(r)
	if err != nil {
		return err
	}
	var in struct {
		Override *string                 `json:"override"`
		Settings *store.AutheliaSettings `json:"settings"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if (in.Override == nil) == (in.Settings == nil) {
		return badRequest("give either an override or settings")
	}
	if in.Settings != nil && c != configmgr.Authelia {
		return badRequest("only Authelia has settings to preview")
	}
	if in.Override != nil {
		if err := notEmpty(c, *in.Override); err != nil {
			return ok(w, configmgr.Preview{Errors: []string{err.Error()}})
		}
	}
	p, err := s.Configs.Preview(r.Context(), c, configmgr.Candidate{Override: in.Override, Settings: in.Settings})
	if err != nil {
		return saveError(err)
	}
	return ok(w, p)
}
