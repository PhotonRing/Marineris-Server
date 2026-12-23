package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/updates"
)

// updateView is an Update, or a return by hand, for the UI: where it is (step) or how it ended
// (outcome), one of the two.
type updateView struct {
	// Return: a service returns to its Previous image because someone asked.
	Return  bool   `json:"return"`
	Step    string `json:"step,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	// Services are those it is about; Updated, once they are known, those that
	// get a newer image: none in a return.
	Services      []string             `json:"services"`
	Updated       []string             `json:"updated"`
	Failure       *store.UpdateFailure `json:"failure,omitempty"`
	ReturnFailure *store.UpdateFailure `json:"return_failure,omitempty"`
	// StillFailing are the services that did not work before either.
	StillFailing []store.UpdateFailure `json:"still_failing,omitempty"`
	Actor        string                `json:"actor"`
	Automatic    bool                  `json:"automatic"`
	StartedAt    time.Time             `json:"started_at"`
	EndedAt      *time.Time            `json:"ended_at,omitempty"`
}

func viewUpdate(u *store.Update) *updateView {
	if u == nil {
		return nil
	}
	v := &updateView{Return: u.Return, Step: u.Step, Outcome: u.Outcome, Services: []string{}, Updated: []string{}, Failure: u.Failure, ReturnFailure: u.ReturnFailure, StillFailing: u.StillFailing,
		Actor: u.Actor, Automatic: u.Automatic, StartedAt: u.StartedAt, EndedAt: u.EndedAt}
	for _, s := range u.Services {
		if !s.Follows {
			v.Services = append(v.Services, s.Name)
		}
		if s.New != "" && !u.Return && u.Outcome != updates.DownloadFailed {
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
	return s.definitionOf(st)
}

func (s *Server) definitionOf(st *store.Stack) (stacks.Definition, error) {
	env, err := s.stackEnv(st)
	if err != nil {
		return stacks.Definition{}, err
	}
	accepted, err := s.acceptances(st)
	return stacks.Definition{Name: st.Name, Compose: []byte(st.Compose), Env: []byte(env), Accepted: accepted}, err
}

// handleImageUpdate starts the Update of a stack, or of the service of the path.
// The audit log keeps "stack.update" for a file that is saved.
func (s *Server) handleImageUpdate(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	return s.startUpdate(w, r, rc, "stack.update.start", func(ctx context.Context, stack, service string) (*store.Update, error) {
		ask := updates.Request{Stack: stack, Actor: rc.actor()}
		if service != "" {
			ask.Services = []string{service}
		}
		return s.updates.Start(ctx, ask)
	})
}

// handleImageReturn starts the return of a service to its Previous image.
func (s *Server) handleImageReturn(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	return s.startUpdate(w, r, rc, "stack.return", func(ctx context.Context, stack, service string) (*store.Update, error) {
		return s.updates.Return(ctx, updates.ReturnRequest{Stack: stack, Service: service, Actor: rc.actor()})
	})
}

// startUpdate starts an operation on the images of a stack, or of the service of
// the path ("" without one). It goes on in the background: the services of the
// stack say where it is.
func (s *Server) startUpdate(w http.ResponseWriter, r *http.Request, rc *reqCtx, action string,
	start func(ctx context.Context, stack, service string) (*store.Update, error)) error {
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
	svc, target := "", st.Name
	if r.PathValue("service") != "" {
		if svc, err = serviceOf(st, r); err != nil {
			return err
		}
		target += "/" + svc
	}
	u, err := start(ctx, st.Name, svc)
	view, details := viewUpdate(u), errString(err)
	if err == nil {
		details = strings.Join(view.Services, ", ")
	}
	s.audit(r, rc, action, target, err == nil, details)
	if err != nil {
		return updateErr(err)
	}
	writeJSON(w, http.StatusAccepted, map[string]*updateView{"update": view})
	return nil
}

var errUpdateRunning = &Error{Status: http.StatusConflict, Code: "update_running",
	Message: "an update of this stack is running: it cannot be changed until the update is over"}

// updateErr is why an Update, or a return, did not start.
func updateErr(err error) error {
	switch {
	case errors.Is(err, store.ErrUpdateRunning):
		return errUpdateRunning
	case errors.Is(err, updates.ErrNotApplied):
		return &Error{Status: http.StatusConflict, Code: "changes_not_applied", Message: "compose.yaml was saved but not applied: apply the changes first, an update never does it"}
	case errors.Is(err, updates.ErrOldCompose):
		return oldComposeError()
	case errors.Is(err, updates.ErrNotDeployed):
		return &Error{Status: http.StatusConflict, Code: "not_deployed", Message: "there is no container: deploy the stack first"}
	case errors.Is(err, updates.ErrNoPreviousImage):
		return &Error{Status: http.StatusConflict, Code: "no_previous_image", Message: "this service has no previous image to return to: it has one after an update"}
	case errors.Is(err, updates.ErrPreviousImageGone):
		return &Error{Status: http.StatusConflict, Code: "previous_image_gone", Message: "the previous image is no longer on the server: an update can still install a newer one"}
	}
	return dockerErr(err)
}

// imagesLeft gives package stacks the names of the images that services of a
// stack left: a deployment does not download these again.
func (s *Server) imagesLeft(ctx context.Context, stack string) (map[string]bool, error) {
	images, err := s.Store.ServiceImages(ctx, stack)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, i := range images {
		if i.Left != nil {
			out[i.Left.Name] = true
		}
	}
	return out, nil
}

// cleanImages deletes the Previous images that no service has any more.
func (s *Server) cleanImages(forgotten []string) {
	if s.updates != nil {
		s.updates.Clean(forgotten)
	}
}

// markApplied records that services of a stack were just deployed, every one
// when none is given: the file is then the one its containers were made from.
// followers were recreated with them, without the services they need. The images
// that a service no longer names are forgotten.
func (s *Server) markApplied(ctx context.Context, st *store.Stack, services, followers []string) error {
	all := len(services) == 0
	images := s.storedImages(ctx, st)
	applied := map[string]string{}
	var add func(service string)
	add = func(service string) {
		n := slices.IndexFunc(images, func(i stacks.ServiceImage) bool { return i.Service == service })
		if _, done := applied[service]; done || n < 0 {
			return
		}
		applied[service] = images[n].Image
		for _, needed := range images[n].Needs { // Compose applied their changes too
			add(needed)
		}
	}
	for _, i := range images {
		if all || slices.Contains(services, i.Service) {
			add(i.Service)
		}
	}
	for _, i := range images {
		if slices.Contains(followers, i.Service) {
			applied[i.Service] = i.Image
		}
	}
	if len(images) > 0 {
		forgotten, err := s.Store.ForgetImages(ctx, st.Name, applied, all)
		if err != nil {
			return err
		}
		s.cleanImages(forgotten)
	}
	if !all {
		return nil
	}
	return s.Store.MarkStackDeployed(ctx, st.Name)
}
