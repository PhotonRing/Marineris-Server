package api

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/photonring/marineris-server/internal/docker"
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

// handleServicesMeasurements sums up what every service of the server used,
// those outside the stacks and Marineris's own included.
func (s *Server) handleServicesMeasurements(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	period, err := measurements.ParsePeriod(r.URL.Query().Get("period"))
	if err != nil {
		return fieldError("period", err.Error())
	}
	list, err := s.Measurements.Services(r.Context(), period)
	if err != nil {
		return answerMeasurements(w, nil, err)
	}
	stored, err := s.Store.ListStacks(r.Context())
	if err != nil {
		return err
	}
	pages := servicesWithPage(stored)
	for i, u := range list {
		list[i].ServicePage = !u.System && pages[stackService{u.Stack, u.Name}]
	}
	return ok(w, map[string]any{"services": list})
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

// handleContainerMeasurements answers for a container known by its name, with the
// history of its service when it has one: that of all its containers.
func (s *Server) handleContainerMeasurements(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	if err := s.requireDocker(); err != nil {
		return err
	}
	name, err := containerRef(r)
	if err != nil {
		return err
	}
	period, err := measurements.ParsePeriod(r.URL.Query().Get("period"))
	if err != nil {
		return fieldError("period", err.Error())
	}
	// As the rounds see it: an inspection also takes IDs, and has less.
	list, err := s.Docker.List(r.Context())
	if err != nil {
		return dockerErr(err)
	}
	n := slices.IndexFunc(list, func(c docker.Container) bool { return c.Name == name })
	if n < 0 {
		return &Error{Status: http.StatusNotFound, Code: "not_found", Message: "there is no container with this name"}
	}
	out, err := s.Measurements.Container(r.Context(), list[n], period)
	if err == nil {
		err = s.keepLinkable(r.Context(), out.Network.Elsewhere)
	}
	return answerMeasurements(w, out, err)
}

type stackService struct{ stack, service string }

// servicesWithPage are the services in the files of these stacks: each has a
// page. Marineris's own containers never have one, whatever a stack is called.
func servicesWithPage(list []*store.Stack) map[stackService]bool {
	out := map[stackService]bool{}
	for _, st := range list {
		// A file that cannot be read has no service to show.
		defs, _ := stacks.Services([]byte(st.Compose))
		for _, d := range defs {
			out[stackService{st.Name, d.Name}] = true
		}
	}
	return out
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
	if err == nil && servicesWithPage([]*store.Stack{st})[stackService{e.Stack, e.Service}] {
		return nil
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
