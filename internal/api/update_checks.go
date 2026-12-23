package api

import (
	"cmp"
	"context"
	"net/http"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/updatecheck"
)

// checkView is the check for Updates, for the UI.
type checkView struct {
	Running bool `json:"running"`
	// FinishedAt is when the last one ended; null before the first.
	FinishedAt *time.Time `json:"finished_at"`
}

func (s *Server) lastCheck(ctx context.Context) (checkView, error) {
	// Running first: a check that ends in between is then not taken for one that
	// ended without a result.
	v := checkView{Running: s.checks != nil && s.checks.Running()}
	var err error
	v.FinishedAt, err = s.Store.LastImageCheck(ctx)
	return v, err
}

// checkStates are the states of the services of stacks (updatecheck.States).
func (s *Server) checkStates(ctx context.Context, list []*store.Stack, containers []docker.Container) (map[string]map[string]updatecheck.State, error) {
	if s.checks == nil {
		return nil, nil
	}
	return s.checks.States(ctx, list, containers)
}

func anyAvailable(services map[string]updatecheck.State) bool {
	for _, st := range services {
		if st.State == updatecheck.Available {
			return true
		}
	}
	return false
}

// storedImages gives package updatecheck the images of a stack.
func (s *Server) storedImages(ctx context.Context, st *store.Stack) []stacks.ServiceImage {
	env, err := s.stackEnv(st)
	if err != nil {
		return nil
	}
	return s.Stacks.Images(ctx, st.Name, []byte(st.Compose), []byte(env))
}

// downloading goes around what may download the images of a stack
// (updatecheck.Downloads).
func (s *Server) downloading(ctx context.Context, st *store.Stack) (done func(context.Context)) {
	if s.checks == nil {
		return func(context.Context) {}
	}
	var names []string
	for _, i := range s.storedImages(ctx, st) {
		names = append(names, i.Image)
	}
	return s.checks.Downloads(ctx, names)
}

// handleUpdateCheck answers the state of the check for Updates.
func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	v, err := s.lastCheck(r.Context())
	if err != nil {
		return err
	}
	return ok(w, v)
}

// handleUpdateCheckStart checks the images of every deployed stack now, or joins
// the check that runs. It goes on in the background.
func (s *Server) handleUpdateCheckStart(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if err := s.requireStacks(); err != nil {
		return err
	}
	if err := s.requireDocker(); err != nil {
		return err
	}
	v, err := s.lastCheck(r.Context())
	if err != nil {
		return err
	}
	s.checks.Start()
	v.Running = true
	writeJSON(w, http.StatusAccepted, v)
	return nil
}

// KeepImagesChecked makes the daily check for Updates, and what follows it,
// until ctx ends.
func (s *Server) KeepImagesChecked(ctx context.Context) {
	if s.daily != nil {
		s.daily.Run(ctx)
	}
}

// moveDailyCheck makes a new time for the daily check count from now on. The
// first check ever stays due: nothing is known yet.
func (s *Server) moveDailyCheck(ctx context.Context) error {
	last, err := s.Store.DailyCheck(ctx)
	if err != nil || last == nil {
		return err
	}
	return s.Store.EndDailyCheck(ctx)
}

// dailyCheckText is when the daily check runs, for the audit log.
func dailyCheckText(st store.Settings) string {
	if !st.UpdateCheckEnabled {
		return "no daily check"
	}
	return "checked every day at " + st.UpdateCheckTime + " (" + cmp.Or(st.UpdateCheckZone, "UTC") + ")"
}
