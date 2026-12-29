package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/photonring/marineris-server/internal/store"
)

// handleAlerts lists the open Alerts, the critical first.
func (s *Server) handleAlerts(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	list, err := s.openAlerts(r.Context(), rc)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"alerts": list})
}

// openAlerts are the open Alerts as every page shows them to the signed-in User.
func (s *Server) openAlerts(ctx context.Context, rc *reqCtx) ([]notice, error) {
	list, err := s.alerts.Open(ctx)
	if err != nil {
		return nil, err
	}
	stored, err := s.Store.ListStacks(ctx)
	if err != nil {
		return nil, err
	}
	stacks := map[string]bool{}
	for _, st := range stored {
		stacks[st.Name] = true
	}
	failures, err := s.Store.AutomaticFailures(ctx)
	if err != nil {
		return nil, err
	}
	out := []notice{}
	for _, a := range list {
		n := notice{ID: a.ID, OpenedAt: &a.OpenedAt, MutedAt: a.MutedAt, MutedBy: a.MutedBy, Level: a.Level, Stack: a.Figures.Stack}
		n.Message, n.Link = sayAlert(a)
		switch a.Kind {
		case kindConfigChange, kindAppsNetwork:
			why, err := s.whyNotApplied(ctx, rc, a)
			if err != nil {
				return nil, err
			}
			switch {
			case why == "":
			case a.Kind == kindAppsNetwork:
				n.Message = why + ". Marineris tries again every minute."
			default:
				n.Message = strings.TrimSuffix(n.Message, ".") + ": " + why
			}
		case kindService:
			// The project of a container made outside Marineris has no page.
			if stacks[a.Figures.Stack] {
				n.Link = "/stacks/" + a.Figures.Stack
			}
		case kindAutomaticUpdate:
			for _, u := range failures {
				if u.Stack == a.Subject {
					n.Code, n.Update = codeAutomaticUpdateFailed, viewUpdate(u)
				}
			}
		}
		out = append(out, n)
	}
	return out, nil
}

// whyNotApplied is the error of a configuration Alert, which is never kept with
// it: as it is now, and only what the signed-in User may read of an Override. It
// is "" when the problem has just ended.
func (s *Server) whyNotApplied(ctx context.Context, rc *reqCtx, a store.Alert) (string, error) {
	if a.Kind == kindAppsNetwork {
		if s.Configs == nil {
			return "", nil
		}
		return s.Configs.PortalAliases().Problem, nil
	}
	v, err := s.failedChange(ctx, a.Subject)
	if err != nil || v == nil {
		return "", err
	}
	_, err = s.hideOverrides(ctx, rc, v)
	return v.Error, err
}

// stackMark is the mark of a stack that open Alerts are about.
type stackMark struct {
	// Level is that of the most serious one.
	Level string `json:"level"`
	Count int    `json:"count"`
}

// stackMarks are the marks of the stacks that have one, by name.
func (s *Server) stackMarks(ctx context.Context) (map[string]*stackMark, error) {
	list, err := s.alerts.Open(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]*stackMark{}
	for _, a := range list { // the critical first
		stack := a.Figures.Stack
		if stack == "" {
			continue
		}
		if out[stack] == nil {
			out[stack] = &stackMark{Level: a.Level}
		}
		out[stack].Count++
	}
	return out, nil
}
