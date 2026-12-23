package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/updates"
)

// The Automatic updates (docs/adr/0004), which follow the daily check. Nobody
// looks: whatever forbids one is read again when the turn of the stack comes.

// updateAutomatically updates the services chosen, one stack after the other, and
// returns once the last one is over. When Marineris stops, the Update that runs
// is resumed at the next start (updates.Resume), and the stacks whose turn had not
// come wait for the next daily check: nothing is updated at another time of the
// day than the one chosen.
func (s *Server) updateAutomatically(ctx context.Context) {
	done := map[string]bool{}
	for {
		if s.updates.WaitForTurn(ctx) != nil {
			return
		}
		name, err := s.nextAutomatic(ctx, done)
		if err != nil && ctx.Err() == nil {
			s.Log.Error("the automatic updates were interrupted", "err", err)
		}
		if err != nil || name == "" {
			return
		}
		switch err := s.updateStackAutomatically(ctx, name); {
		case errors.Is(err, updates.ErrBusy):
			continue // someone was faster: again after them
		case ctx.Err() != nil, errors.Is(err, context.Canceled):
			return
		case err != nil:
			s.Log.Warn("the automatic updates skipped a stack", "stack", name, "err", err)
		}
		done[name] = true
	}
}

// nextAutomatic is a stack whose turn has not come, "" when there is none, or
// once the daily check is off. The list is read each time: a stack may have been
// renamed since.
func (s *Server) nextAutomatic(ctx context.Context, done map[string]bool) (string, error) {
	st, err := s.Store.GetSettings(ctx)
	if err != nil || !st.UpdateCheckEnabled {
		return "", err
	}
	list, err := s.Store.ListStacks(ctx)
	if err != nil {
		return "", err
	}
	for _, st := range list {
		if !done[st.Name] {
			return st.Name, nil
		}
	}
	return "", nil
}

var errNotFullyChecked = errors.New("the stack could not be fully checked, and may have an unsafe setting")

// updateStackAutomatically starts the Update of the services of a stack that are
// chosen and have one. The error is why the stack is skipped.
func (s *Server) updateStackAutomatically(ctx context.Context, name string) error {
	end, err := s.changingStack(ctx, name)
	if errors.Is(err, errUpdateRunning) && s.updates.Busy() {
		return updates.ErrBusy
	}
	if err != nil {
		return err
	}
	defer end()
	st, err := s.Store.GetStack(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return nil // deleted, or renamed
	}
	if err != nil {
		return err
	}
	safety := s.stackSafety(ctx, st)
	if _, err := s.settleAutomatic(ctx, st, safety); err != nil {
		return err
	}
	chosen, err := s.Store.AutomaticServices(ctx, name, safety)
	if err != nil || len(chosen) == 0 {
		return err
	}
	if safety == store.SafetyUnknown {
		return errNotFullyChecked
	}
	containers, err := s.Docker.List(ctx)
	if err != nil {
		return err
	}
	states, err := s.checks.States(ctx, []*store.Stack{st}, containers)
	if err != nil {
		return err
	}
	var services []string
	for service, state := range states[name] {
		if chosen[service] && state.Installable() {
			services = append(services, service)
		}
	}
	if len(services) == 0 {
		return nil // no service would mean all of them
	}
	slices.Sort(services)
	_, err = s.updates.Start(ctx, updates.Request{Stack: name, Services: services, Actor: store.ActorMarineris, Automatic: true})
	return err
}

// automaticFailure is an Automatic update that failed, for the Dashboard.
type automaticFailure struct {
	Stack  string      `json:"stack"`
	Update *updateView `json:"update"`
}

func (s *Server) automaticFailures(ctx context.Context) ([]automaticFailure, error) {
	failures, err := s.Store.AutomaticFailures(ctx)
	out := []automaticFailure{}
	for _, u := range failures {
		out = append(out, automaticFailure{u.Stack, viewUpdate(u)})
	}
	return out, err
}

// handleAutomaticFailureClose closes, for every Administrator, the notice of an
// Automatic update that failed.
func (s *Server) handleAutomaticFailureClose(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var req struct {
		// StartedAt is that of the one the page showed: another may have failed
		// since, which stays.
		StartedAt time.Time `json:"started_at"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	st, err := s.Store.GetStack(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	closed, err := s.Store.CloseAutomaticFailure(r.Context(), st.Name, req.StartedAt)
	if err != nil {
		return err
	}
	if closed {
		s.audit(r, rc, "stack.automatic_failure.close", st.Name, true, "")
	}
	return ok(w, map[string]bool{"ok": true})
}
