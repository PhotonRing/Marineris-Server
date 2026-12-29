package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/alerts"
	"github.com/photonring/marineris-server/internal/configmgr"
	"github.com/photonring/marineris-server/internal/services"
	"github.com/photonring/marineris-server/internal/store"
)

// What Administrators do with the Alerts, and those that are closed.

const alertsPerPage = 50

// pastAlert is a closed Alert. It says what it was about, not how bad it was at
// the end: "91 % full" is no longer true.
type pastAlert struct {
	ID       string    `json:"id"`
	Type     string    `json:"type"`
	Title    string    `json:"title"`
	Subject  string    `json:"subject"`
	Level    string    `json:"level"`
	OpenedAt time.Time `json:"opened_at"`
	ClosedAt time.Time `json:"closed_at"`
	// Why is one of the Closed codes of the store.
	Why      string `json:"why"`
	ClosedBy string `json:"closed_by,omitempty"`
	MutedBy  string `json:"muted_by,omitempty"`
	// Link is the page of what it was about, "" when that is gone.
	Link string `json:"link"`
}

// handleAlertHistory gives one page of the closed Alerts, the last closed first.
func (s *Server) handleAlertHistory(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	ctx := r.Context()
	page, err := askedPage(r)
	if err != nil {
		return err
	}
	total, err := s.Store.CountClosedAlerts(ctx)
	if err != nil {
		return err
	}
	page, pages := pageOf(page, total, alertsPerPage)
	list, err := s.Store.ClosedAlerts(ctx, (page-1)*alertsPerPage, alertsPerPage)
	if err != nil {
		return err
	}
	stacks, err := s.Store.ListStacks(ctx)
	if err != nil {
		return err
	}
	pageOfStack := map[string]string{}
	for _, st := range stacks {
		pageOfStack[st.Name] = stackPage(st.Name)
	}
	out := []pastAlert{}
	for _, a := range list {
		v := pastAlert{ID: a.ID, Type: a.Type, Title: alertTitle(a), Subject: alertSubject(a), Level: a.Level, OpenedAt: a.OpenedAt, ClosedAt: *a.ClosedAt,
			Why: a.ClosedWhy, ClosedBy: a.ClosedBy, MutedBy: a.MutedBy}
		// A deleted stack is no longer in the figures. A service keeps its name.
		ofService := a.Kind == kindService && services.ParseName(a.Subject).Stack != ""
		if _, v.Link = sayAlert(a); a.Figures.Stack != "" || ofService || strings.HasPrefix(v.Link, stackPage("")) {
			v.Link = pageOfStack[a.Figures.Stack]
		}
		out = append(out, v)
	}
	return ok(w, map[string]any{"alerts": out, "total": total, "page": page, "pages": pages})
}

func stackPage(name string) string { return "/stacks/" + name }

// alertTitle names what is wrong, in a few words.
func alertTitle(a store.Alert) string {
	switch a.Kind {
	case kindDataDisk, kindDisk:
		return "Disk nearly full"
	case kindMemory:
		return "Memory nearly full"
	case kindComponent:
		return "Component down"
	case kindConfigChange:
		return "Configuration change failed"
	case kindOverride:
		return "Override suspended"
	case kindAppsNetwork:
		return "Not on the apps network"
	case kindDNSProfile:
		return "DNS profile test failed"
	case kindAutomaticUpdate:
		return "Automatic update failed"
	case kindCertificate:
		return "Certificate renewal late"
	case kindService:
		switch a.Type {
		case services.Looping:
			return "Service restarting in a loop"
		case services.Unhealthy:
			return "Service unhealthy"
		}
		return "Service stopped"
	case kindDestination:
		return "Sending fails"
	}
	return a.Type
}

// alertSubject names what an Alert is about.
func alertSubject(a store.Alert) string {
	switch a.Kind {
	case kindDataDisk:
		return "Marineris's data"
	case kindMemory:
		return "The server"
	case kindAppsNetwork:
		return componentNames[componentCaddy]
	case kindComponent, kindConfigChange, kindOverride:
		return componentNames[a.Subject]
	case kindService:
		if n := services.ParseName(a.Subject); n.Stack != "" {
			return n.Name + " of " + n.Stack
		}
	case kindDestination:
		return a.Figures.Name
	}
	return a.Subject
}

var componentNames = map[string]string{
	componentDocker: "Docker", configmgr.Caddy: "Caddy", configmgr.Authelia: "Authelia", componentValkey: "Valkey", componentCrowdSec: "CrowdSec",
}

var errAlertNotOpen = &Error{Status: http.StatusNotFound, Code: "not_open", Message: alerts.ErrNotOpen.Error()}

func (s *Server) handleAlertMute(mute bool) func(http.ResponseWriter, *http.Request, *reqCtx) error {
	return func(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
		var (
			a       store.Alert
			changed bool
			err     error
		)
		action := "alert.mute"
		if mute {
			a, changed, err = s.alerts.Mute(r.Context(), time.Now(), r.PathValue("id"), rc.actor())
		} else {
			action = "alert.unmute"
			a, changed, err = s.alerts.Unmute(r.Context(), r.PathValue("id"))
		}
		if errors.Is(err, alerts.ErrNotOpen) {
			return errAlertNotOpen
		}
		if err != nil {
			return err
		}
		if changed {
			s.audit(r, rc, action, alertTitle(a)+": "+alertSubject(a), true, "")
		}
		return ok(w, map[string]bool{"ok": true})
	}
}

// handleAlertClose closes an Alert about something that already happened. Any
// other closes by itself, and would open again at the next round.
func (s *Server) handleAlertClose(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var req struct {
		// StartedAt is that of the Automatic update the page showed as failed.
		StartedAt time.Time `json:"started_at"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	open, err := s.alerts.Open(r.Context())
	if err != nil {
		return err
	}
	for _, a := range open {
		if a.ID != r.PathValue("id") {
			continue
		}
		if a.Kind != kindAutomaticUpdate {
			return &Error{Status: http.StatusConflict, Code: "closes_by_itself", Message: "this Alert closes by itself once the problem ends: mute it instead"}
		}
		if req.StartedAt.IsZero() {
			return fieldError("started_at", "is required")
		}
		if err := s.closeAutomaticFailure(r, rc, a.Subject, req.StartedAt); err != nil {
			return err
		}
		return ok(w, map[string]bool{"ok": true})
	}
	return errAlertNotOpen
}
