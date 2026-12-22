package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/photonring/marineris-server/internal/caddy"
	"github.com/photonring/marineris-server/internal/configmgr"
	"github.com/photonring/marineris-server/internal/store"
)

// handleCrowdSecSwitch turns the enforcement of Bans on or off, everywhere at
// once: Caddy's configuration has CrowdSec in it, or not. CrowdSec itself runs
// on, so its Bans and Detections stay visible. Two routes rather than a value
// in the request: only turning off needs a step-up.
func (s *Server) handleCrowdSecSwitch(on bool) func(http.ResponseWriter, *http.Request, *reqCtx) error {
	action, reason, still := "crowdsec.off", "CrowdSec turned off", "CrowdSec stays on"
	if on {
		action, reason, still = "crowdsec.on", "CrowdSec turned on", "CrowdSec stays off"
	}
	return func(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
		ctx := r.Context()
		if rc.settings.CrowdSecEnabled == on {
			return ok(w, map[string]bool{"enabled": on})
		}
		if err := s.precheck(ctx, func(in *caddy.Input) { in.Settings.CrowdSecEnabled = on }); err != nil {
			s.audit(r, rc, action, "", false, "not applied: "+still)
			return err
		}
		if err := s.setCrowdSecEnabled(ctx, on); err != nil {
			return err
		}
		err := s.commit(ctx, rc, reason, affectsCaddy, func(ctx context.Context) error {
			return s.setCrowdSecEnabled(ctx, !on)
		})
		if err != nil {
			s.audit(r, rc, action, "", false, "not applied: "+still)
			var ae *configmgr.ApplyError
			if errors.As(err, &ae) {
				return &Error{Status: http.StatusBadGateway, Code: "apply_failed", Message: still + ": " + ae.Error()}
			}
			return err
		}
		s.audit(r, rc, action, "", true, "")
		return ok(w, map[string]bool{"enabled": on})
	}
}

func (s *Server) setCrowdSecEnabled(ctx context.Context, on bool) error {
	_, err := s.Store.UpdateSettings(ctx, func(st *store.Settings) error {
		st.CrowdSecEnabled = on
		return nil
	})
	return err
}
