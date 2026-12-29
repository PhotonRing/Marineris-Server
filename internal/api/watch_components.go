package api

import (
	"context"
	"sync"
	"time"

	"github.com/photonring/marineris-server/internal/alerts"
	"github.com/photonring/marineris-server/internal/configmgr"
	"github.com/photonring/marineris-server/internal/measurements"
	"github.com/photonring/marineris-server/internal/store"
)

// The components of Marineris that an Alert may be about.
const (
	componentDocker   = "docker"
	componentCaddy    = configmgr.Caddy
	componentAuthelia = configmgr.Authelia
	componentValkey   = "valkey"
	componentCrowdSec = "crowdsec"
)

const valkeyContainer = "marineris-valkey"

// componentWait is how long a component has to answer: less than the time
// between two rounds.
const componentWait = 5 * time.Second

// componentWatch asks the components whether they answer, apart from the rounds:
// one that hangs holds up neither the measurements nor the other Alerts.
type componentWatch struct {
	wait time.Duration
	// asking is held while they are asked. A round meanwhile asks nothing.
	asking  sync.Mutex
	running sync.WaitGroup
	// failing are those that failed the last time; guarded by asking.
	failing map[string]bool
}

// watchComponents finds which components are down, and returns before they have
// answered. Before the first-run setup, Caddy has nothing to run.
func (s *Server) watchComponents(ctx context.Context, taken measurements.Taken) {
	st, err := s.Store.GetSettings(ctx)
	if err != nil || !st.SetupComplete || !s.components.asking.TryLock() {
		return
	}
	s.components.running.Go(func() {
		defer s.components.asking.Unlock()
		found := s.findComponents(ctx, taken, st.CrowdSecEnabled)
		if ctx.Err() != nil {
			return // Marineris is stopping: no answer means nothing
		}
		s.tell(ctx, s.alerts.Round(ctx, taken.At, alerts.Found{kindComponent: found}))
	})
}

// findComponents asks them all at the same time. CrowdSec turned off is not down,
// whether or not it runs. Docker is asked for its networks at the same time: when
// it stops answering, the last ones known are still refused to the webhooks.
func (s *Server) findComponents(ctx context.Context, taken measurements.Taken, crowdsecOn bool) []alerts.Finding {
	limited, cancel := context.WithTimeout(ctx, s.components.wait)
	defer cancel()
	var (
		caddy, authelia, crowdsec error
		reason                    string
		asked                     sync.WaitGroup
	)
	if taken.DockerErr == nil && s.Outbound != nil {
		asked.Go(func() { s.Outbound.Learn(limited, taken.At) })
	}
	if s.Configs != nil {
		asked.Go(func() { caddy = s.Configs.Healthy(limited, configmgr.Caddy) })
		asked.Go(func() { authelia = s.Configs.Healthy(limited, configmgr.Authelia) })
	}
	if crowdsecOn {
		asked.Go(func() {
			crowdsec = s.CrowdSec.Check(limited)
			// An older compose.yml is a Suggestion.
			if crowdsec != nil && s.oldCompose(ctx) {
				crowdsec = nil
			}
		})
	}
	asked.Wait()
	if crowdsec != nil {
		reason = crowdsecError(crowdsec).Code
	}

	down := func(component string, failure error) alerts.Finding {
		f := alerts.Finding{Subject: component, Type: alertComponentDown, After: s.Config.AlertGrace}
		if failure != nil {
			f.Level = store.AlertCritical
		}
		return f
	}
	docker := down(componentDocker, taken.DockerErr)
	valkey := down(componentValkey, nil)
	switch {
	case taken.DockerErr != nil:
		valkey.Unread = true // only Docker tells: it is on a network of its own
	case !valkeyWorks(taken):
		valkey.Level = store.AlertCritical
	}
	s.reportComponents(ctx, map[string]error{componentCaddy: caddy, componentAuthelia: authelia, componentCrowdSec: crowdsec})
	crowdsecDown := down(componentCrowdSec, crowdsec)
	crowdsecDown.Figures.Reason = reason
	return []alerts.Finding{docker, down(componentCaddy, caddy), down(componentAuthelia, authelia), valkey, crowdsecDown}
}

// valkeyWorks tells whether Valkey's container runs, and passes its health check.
func valkeyWorks(taken measurements.Taken) bool {
	for _, c := range taken.Containers {
		if c.System && c.Name == valkeyContainer {
			return c.State == "running" && c.Health != "unhealthy"
		}
	}
	return false
}

// reportComponents logs why a component does not answer, once until it does. The
// measurements do it for Docker.
func (s *Server) reportComponents(ctx context.Context, failures map[string]error) {
	if ctx.Err() != nil {
		return // Marineris is stopping
	}
	if s.components.failing == nil {
		s.components.failing = map[string]bool{}
	}
	for component, err := range failures {
		if err != nil && !s.components.failing[component] {
			s.Log.WarnContext(ctx, "a component does not answer", "component", component, "err", err)
		}
		s.components.failing[component] = err != nil
	}
}
