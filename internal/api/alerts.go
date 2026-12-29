package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/photonring/marineris-server/internal/services"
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

// sayAlert is what an Alert says without any error text (openAlerts adds those),
// and the page where one can act.
func sayAlert(a store.Alert) (message, link string) {
	switch a.Kind {
	case kindDataDisk:
		return fmt.Sprintf("The disk of Marineris's data is %d %% full.", a.Figures.Percent), "/storage"
	case kindDisk:
		// Its graph tells since when it fills up.
		return fmt.Sprintf("The disk %q is %d %% full.", a.Subject, a.Figures.Percent), "/dashboard"
	case kindMemory:
		return fmt.Sprintf("The server's memory is %d %% full.", a.Figures.Percent), "/dashboard"
	case kindComponent:
		return sayComponent(a)
	case kindConfigChange:
		return "The last " + a.Subject + " configuration change failed.", "/proxy"
	case kindOverride:
		name := componentNames[a.Subject]
		return "The " + name + " Override is suspended: " + name + " runs without it.", "/proxy"
	case kindAppsNetwork:
		return "Caddy is not on the apps network as it should be.", "/proxy"
	case kindDNSProfile:
		return "DNS profile \"" + a.Subject + "\" failed its last test.", "/dns"
	case kindAutomaticUpdate:
		return "The last Automatic update of the stack " + a.Subject + " failed.", stackPage(a.Subject)
	case kindCertificate:
		ends := a.Figures.Ends.Format("2 January 2006")
		if a.Figures.Expired {
			return fmt.Sprintf("The certificate of %s was not renewed: it expired on %s.", a.Subject, ends), "/domains"
		}
		return fmt.Sprintf("The certificate of %s should have been renewed: it ends on %s.", a.Subject, ends), "/domains"
	case kindService:
		return sayServiceAlert(a), "/containers"
	case kindDestination:
		if _, webhook := store.WebhookOf(a.Subject); webhook {
			return fmt.Sprintf("The webhook %q does not get the Alerts: %s. Once it is repaired, send it a test.", a.Figures.Name, whyBroken(a)), "/webhooks"
		}
		return "The Alerts do not go out by e-mail: " + whyBroken(a) + ". Once it is repaired, send a test e-mail.", "/proxy"
	}
	return a.Type + ": " + a.Subject, ""
}

func sayServiceAlert(a store.Alert) string {
	service, code := sayService(a.Subject), fmt.Sprintf("exit code %d", a.Figures.ExitCode)
	if a.Figures.OutOfMemory {
		code += ", out of memory"
	}
	switch {
	case a.Type == services.Looping:
		return service + " restarts in a loop. It last ended with " + code + "."
	case a.Type == services.Unhealthy:
		return service + " runs, but its health check fails."
	case a.Figures.Unseen:
		return service + " no longer runs. It ended with " + code + " while Marineris was not watching: nobody saw why."
	}
	return service + " stopped by itself, with " + code + "."
}

// sayService begins a sentence about the subject of kindService.
func sayService(subject string) string {
	n := services.ParseName(subject)
	if n.Stack == "" {
		return fmt.Sprintf("The container %q", n.Name)
	}
	return fmt.Sprintf("The service %q of %q", n.Name, n.Stack)
}

func sayComponent(a store.Alert) (message, link string) {
	switch a.Subject {
	case componentDocker:
		return "Docker is not reachable through the socket proxy.", "/containers"
	case componentCaddy:
		return "Caddy does not answer: your routes may not work.", "/containers"
	case componentAuthelia:
		return "Authelia does not answer: nobody can sign in through the portal.", "/containers"
	case componentValkey:
		return "Valkey does not work: nobody can sign in through the portal without it.", "/containers"
	}
	problem := "CrowdSec does not answer"
	switch a.Figures.Reason {
	case codeCrowdSecSlow:
		problem = "CrowdSec takes too long to answer"
	case codeCrowdSecRefused:
		problem = "CrowdSec refuses Marineris's account: restart CrowdSec's container, which registers it again"
	case codeCrowdSecFailed:
		problem = "CrowdSec answered with an error; see the log of Marineris"
	}
	return problem + ". Your routes still work, but Bans cannot be seen or lifted until this is repaired.", "/crowdsec"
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
