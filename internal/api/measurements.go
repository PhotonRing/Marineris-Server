package api

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/photonring/marineris-server/internal/measurements"
	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
)

func (s *Server) handleServerMeasurements(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	period, err := measurements.ParsePeriod(r.URL.Query().Get("period"))
	if err != nil {
		return fieldError("period", err.Error())
	}
	out, err := s.Measurements.Server(r.Context(), period)
	return answerMeasurements(w, out, err)
}

// handleServiceMeasurements answers with empty series for a service that was
// never measured.
func (s *Server) handleServiceMeasurements(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	st, svc, err := s.lookupService(r.Context(), r, s.storedStack)
	if err != nil {
		return err
	}
	period, err := measurements.ParsePeriod(r.URL.Query().Get("period"))
	if err != nil {
		return fieldError("period", err.Error())
	}
	out, err := s.Measurements.Service(r.Context(), st.Name, svc, period)
	if err == nil {
		err = s.keepLinkable(r.Context(), out.Network.Elsewhere)
	}
	return answerMeasurements(w, out, err)
}

// keepLinkable leaves the stack and the service of a network only when they have
// a page: a stack of Marineris, whose file has this service. Otherwise the
// container alone is named.
func (s *Server) keepLinkable(ctx context.Context, e *measurements.Elsewhere) error {
	if e == nil || e.Stack == "" {
		return nil
	}
	st, err := s.Store.GetStack(ctx, e.Stack)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if err == nil {
		// A file that cannot be read has no service to show.
		if defs, err := stacks.Services([]byte(st.Compose)); err == nil && slices.ContainsFunc(defs, func(d stacks.Service) bool { return d.Name == e.Service }) {
			return nil
		}
	}
	e.Stack, e.Service = "", ""
	return nil
}

func answerMeasurements(w http.ResponseWriter, out any, err error) error {
	if errors.Is(err, measurements.ErrUnavailable) {
		return &Error{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: "the measurements are not available: Marineris's log says why"}
	}
	if err != nil {
		return err
	}
	return ok(w, out)
}
