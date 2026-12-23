package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/updates"
)

// updateView is an Update for the UI: where it is (step) or how it ended
// (outcome), one of the two.
type updateView struct {
	Step    string `json:"step,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	// Services are those it is about; Updated, once they are known, those that
	// get a newer image.
	Services      []string             `json:"services"`
	Updated       []string             `json:"updated"`
	Failure       *store.UpdateFailure `json:"failure,omitempty"`
	ReturnFailure *store.UpdateFailure `json:"return_failure,omitempty"`
	// StillFailing are the services that did not work before either.
	StillFailing []store.UpdateFailure `json:"still_failing,omitempty"`
	Actor        string                `json:"actor"`
	StartedAt    time.Time             `json:"started_at"`
	EndedAt      *time.Time            `json:"ended_at,omitempty"`
}

func viewUpdate(u *store.Update) *updateView {
	if u == nil {
		return nil
	}
	v := &updateView{Step: u.Step, Outcome: u.Outcome, Services: []string{}, Updated: []string{}, Failure: u.Failure, ReturnFailure: u.ReturnFailure, StillFailing: u.StillFailing,
		Actor: u.Actor, StartedAt: u.StartedAt, EndedAt: u.EndedAt}
	for _, s := range u.Services {
		if !s.Follows {
			v.Services = append(v.Services, s.Name)
		}
		if s.New != "" && u.Outcome != updates.DownloadFailed {
			v.Updated = append(v.Updated, s.Name)
		}
	}
	return v
}

func (s *Server) stackUpdate(ctx context.Context, stack string) (*updateView, error) {
	if s.updates == nil {
		return nil, nil
	}
	u, err := s.updates.State(ctx, stack)
	return viewUpdate(u), err
}

// stackDefinition gives package updates a stack as it is stored.
func (s *Server) stackDefinition(ctx context.Context, name string) (stacks.Definition, error) {
	st, err := s.Store.GetStack(ctx, name)
	if err != nil {
		return stacks.Definition{}, err
	}
	env, err := s.stackEnv(st)
	if err != nil {
		return stacks.Definition{}, err
	}
	accepted, err := s.acceptances(st)
	return stacks.Definition{Name: st.Name, Compose: []byte(st.Compose), Env: []byte(env), Accepted: accepted}, err
}

// handleImageUpdate starts the Update of a stack, or of the service of the path.
// It goes on in the background: the services of the stack say where it is.
func (s *Server) handleImageUpdate(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireStacks(); err != nil {
		return err
	}
	if err := s.requireDocker(); err != nil {
		return err
	}
	ctx := context.WithoutCancel(r.Context())
	end, err := s.changingStack(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	defer end()
	st, err := s.actionableStack(ctx, r)
	if err != nil {
		return err
	}
	ask, target := updates.Request{Stack: st.Name, Actor: rc.actor()}, st.Name
	if r.PathValue("service") != "" {
		svc, err := serviceOf(st, r)
		if err != nil {
			return err
		}
		ask.Services, target = []string{svc}, target+"/"+svc
	}
	u, err := s.updates.Start(ctx, ask)
	view, details := viewUpdate(u), errString(err)
	if err == nil {
		details = strings.Join(view.Services, ", ")
	}
	s.audit(r, rc, "stack.update", target, err == nil, details)
	if err != nil {
		return updateErr(err)
	}
	writeJSON(w, http.StatusAccepted, map[string]*updateView{"update": view})
	return nil
}

var errUpdateRunning = &Error{Status: http.StatusConflict, Code: "update_running",
	Message: "an update of this stack is running: it cannot be changed until the update is over"}

// updateErr is why an Update did not start (updates.Manager.Refusal).
func updateErr(err error) error {
	switch {
	case errors.Is(err, store.ErrUpdateRunning):
		return errUpdateRunning
	case errors.Is(err, updates.ErrNotApplied):
		return &Error{Status: http.StatusConflict, Code: "changes_not_applied", Message: "compose.yaml was saved but not applied: apply the changes first, an update never does it"}
	case errors.Is(err, updates.ErrOldCompose):
		return oldComposeError()
	case errors.Is(err, updates.ErrNotDeployed):
		return &Error{Status: http.StatusConflict, Code: "not_deployed", Message: "there is no container to update: deploy the stack first"}
	}
	return dockerErr(err)
}
