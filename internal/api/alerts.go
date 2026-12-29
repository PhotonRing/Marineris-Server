package api

import (
	"context"
	"fmt"
	"net/http"

	"github.com/photonring/marineris-server/internal/store"
)

// handleAlerts lists the open Alerts, the critical first.
func (s *Server) handleAlerts(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	list, err := s.openAlerts(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"alerts": list})
}

// openAlerts are the open Alerts as every page shows them.
func (s *Server) openAlerts(ctx context.Context) ([]notice, error) {
	list, err := s.alerts.Open(ctx)
	if err != nil {
		return nil, err
	}
	out := []notice{}
	for _, a := range list {
		n := notice{ID: a.ID, OpenedAt: &a.OpenedAt, Level: a.Level}
		n.Message, n.Link = sayAlert(a)
		out = append(out, n)
	}
	return out, nil
}

// sayAlert is what an Alert says, and the page where one can act.
func sayAlert(a store.Alert) (message, link string) {
	switch a.Kind {
	case kindDataDisk:
		return fmt.Sprintf("The disk of Marineris's data is %d %% full.", a.Figures.Percent), "/storage"
	case kindDisk:
		// Its graph tells since when it fills up.
		return fmt.Sprintf("The disk %q is %d %% full.", a.Subject, a.Figures.Percent), "/dashboard"
	case kindCertificate:
		ends := a.Figures.Ends.Format("2 January 2006")
		if a.Figures.Expired {
			return fmt.Sprintf("The certificate of %s was not renewed: it expired on %s.", a.Subject, ends), "/domains"
		}
		return fmt.Sprintf("The certificate of %s should have been renewed: it ends on %s.", a.Subject, ends), "/domains"
	}
	return a.Type + ": " + a.Subject, ""
}
