package api

import (
	"net/http"

	"github.com/photonring/marineris-server/internal/measurements"
)

func (s *Server) handleServerMeasurements(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	period, err := measurements.ParsePeriod(r.URL.Query().Get("period"))
	if err != nil {
		return fieldError("period", err.Error())
	}
	if s.Measurements == nil {
		return &Error{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: "the measurements are not available: Marineris's log says why"}
	}
	out, err := s.Measurements.Server(r.Context(), period)
	if err != nil {
		return err
	}
	return ok(w, out)
}
