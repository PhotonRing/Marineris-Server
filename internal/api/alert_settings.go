package api

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/services"
	"github.com/photonring/marineris-server/internal/store"
)

// The Alert settings: what opens an Alert, and where it is sent. Every Administrator changes them.

// alertType is a type of Alert that can be turned off.
type alertType struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Opens says when it opens.
	Opens string `json:"opens"`
}

// alertTypes are all of them, in the order of the page.
var alertTypes = []alertType{
	{alertServiceStopped, "Service stopped", "A service ended by itself with an error, and is still down two minutes later."},
	{services.Looping, "Service restarting in a loop", "A service ended by itself three times within ten minutes."},
	{services.Unhealthy, "Service unhealthy", "The health check of a service has failed for two minutes."},
	{alertDiskFull, "Disk nearly full", "A disk reaches the threshold."},
	{alertMemoryFull, "Memory nearly full", "The memory is above the threshold, on average over ten minutes."},
	{alertCertificateLate, "Certificate renewal late", "A certificate should have been renewed: less than a sixth of its lifetime is left."},
	{alertComponentDown, "Component down", "Docker, Caddy, Authelia, Valkey or CrowdSec has not answered for two minutes."},
	{alertConfiguration, "Configuration not applied", "A change of Caddy or Authelia failed, an Override is suspended, or Caddy is not on the apps network."},
	{alertDNSProfile, "DNS profile test failed", "The last test of a DNS profile failed."},
	{alertAutomaticUpdate, "Automatic update failed", "The last Automatic update of a stack failed."},
}

// The thresholds that can be chosen, in percent.
const (
	minThreshold = 50
	maxThreshold = 99
)

type alertSettingsView struct {
	Types []alertTypeView `json:"types"`
	// The thresholds, and what they may be.
	DiskPercent   int            `json:"disk_percent"`
	MemoryPercent int            `json:"memory_percent"`
	PercentLimits map[string]int `json:"percent_limits"`
	// LeftOut are the IDs of Services left out.
	LeftOut []string `json:"left_out"`
	// Services are those there are, and those left out. ServicesKnown is false when
	// Docker does not answer: they are then the latter only.
	Services      []watchedService `json:"services"`
	ServicesKnown bool             `json:"services_known"`
	// Destinations are those that can be chosen; CriticalTo and WarningTo, the IDs
	// of those chosen for each level.
	Destinations []destinationView `json:"destinations"`
	CriticalTo   []string          `json:"critical_to"`
	WarningTo    []string          `json:"warning_to"`
	Email        alertEmailView    `json:"email"`
}

type destinationView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// destinations are all those that can be chosen.
func destinations() []destinationView {
	return []destinationView{{store.DestinationEmail, "E-mail"}}
}

// alertEmailView says whether the Alerts can go out by e-mail.
type alertEmailView struct {
	// Problem is why they cannot, as one of the email codes (alert_sending.go).
	Problem string `json:"problem,omitempty"`
	// Recipients is how many addresses get them; ToCertificates, that it is the
	// one of the certificates, since no Administrator has any.
	Recipients     int        `json:"recipients"`
	ToCertificates bool       `json:"to_certificates"`
	LastSuccessAt  *time.Time `json:"last_success_at"`
}

type alertTypeView struct {
	alertType
	On bool `json:"on"`
}

// watchedService is a service, or a container that has none, with an empty Stack.
type watchedService struct {
	ID    string `json:"id"` // the subject of its Alert
	Stack string `json:"stack"`
	Name  string `json:"name"`
	// Gone: it has no container.
	Gone bool `json:"gone"`
}

func (s *Server) alertSettingsView(ctx context.Context, all store.Settings) (alertSettingsView, error) {
	st := all.Alerts
	v := alertSettingsView{
		Destinations: destinations(), CriticalTo: append([]string{}, st.CriticalTo...), WarningTo: append([]string{}, st.WarningTo...),
		DiskPercent: st.DiskPercent, MemoryPercent: st.MemoryPercent, PercentLimits: map[string]int{"min": minThreshold, "max": maxThreshold},
		LeftOut: append([]string{}, st.LeftOut...), Services: []watchedService{},
	}
	for _, t := range alertTypes {
		v.Types = append(v.Types, alertTypeView{t, st.Watches(t.ID)})
	}
	there, err := s.servicesThere(ctx)
	v.ServicesKnown = err == nil
	for _, n := range there {
		v.Services = append(v.Services, watchedService{ID: n.String(), Stack: n.Stack, Name: n.Name})
	}
	for _, subject := range st.LeftOut {
		if n := services.ParseName(subject); !slices.Contains(there, n) {
			v.Services = append(v.Services, watchedService{ID: subject, Stack: n.Stack, Name: n.Name, Gone: v.ServicesKnown})
		}
	}
	slices.SortFunc(v.Services, func(a, b watchedService) int { return strings.Compare(a.ID, b.ID) })
	to, err := s.alertRecipients(ctx, all)
	if err != nil {
		return v, err
	}
	v.Email = alertEmailView{Problem: to.problem, Recipients: len(to.addresses), ToCertificates: to.certificates}
	if all.Email != nil {
		v.Email.LastSuccessAt, err = s.Store.EmailSuccess(ctx, *all.Email)
	}
	return v, err
}

// servicesThere are the services that have a container, but Marineris's own.
func (s *Server) servicesThere(ctx context.Context) ([]services.Name, error) {
	if err := s.requireDocker(); err != nil {
		return nil, err
	}
	containers, err := s.Docker.List(ctx)
	return services.Names(containers), err
}

func (s *Server) handleAlertSettingsGet(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	return s.answerAlertSettings(w, r, rc.settings)
}

func (s *Server) answerAlertSettings(w http.ResponseWriter, r *http.Request, st store.Settings) error {
	v, err := s.alertSettingsView(r.Context(), st)
	if err != nil {
		return err
	}
	return ok(w, v)
}

// alertSettingsRequest is what the form sends. What is absent stays as it is.
type alertSettingsRequest struct {
	// Types are on or off, by ID.
	Types         map[string]bool `json:"types"`
	DiskPercent   *int            `json:"disk_percent"`
	MemoryPercent *int            `json:"memory_percent"`
	LeftOut       *[]string       `json:"left_out"`
	// The IDs of Destinations. None at all: the web interface only.
	CriticalTo *[]string `json:"critical_to"`
	WarningTo  *[]string `json:"warning_to"`
}

// addsService tells whether a service would be left out that is not yet.
func (req alertSettingsRequest) addsService(st store.AlertSettings) bool {
	return req.LeftOut != nil && slices.ContainsFunc(*req.LeftOut, func(subject string) bool { return !slices.Contains(st.LeftOut, subject) })
}

// apply gives the settings after the request. there are the services that may be
// left out, beside those that already are.
func (req alertSettingsRequest) apply(st store.AlertSettings, there []services.Name) (store.AlertSettings, error) {
	next := st
	next.Off = slices.Clone(st.Off)
	for id, on := range req.Types {
		if !slices.ContainsFunc(alertTypes, func(t alertType) bool { return t.ID == id }) {
			return st, fieldError("types", "must be among those offered")
		}
		next.Off = slices.DeleteFunc(next.Off, func(off string) bool { return off == id })
		if !on {
			next.Off = append(next.Off, id)
		}
	}
	slices.Sort(next.Off)
	for _, threshold := range []struct {
		field string
		asked *int
		into  *int
	}{{"disk_percent", req.DiskPercent, &next.DiskPercent}, {"memory_percent", req.MemoryPercent, &next.MemoryPercent}} {
		if threshold.asked == nil {
			continue
		}
		if *threshold.asked < minThreshold || *threshold.asked > maxThreshold {
			return st, fieldError(threshold.field, fmt.Sprintf("must be between %d and %d %%", minThreshold, maxThreshold))
		}
		*threshold.into = *threshold.asked
	}
	for _, level := range []struct {
		field string
		asked *[]string
		into  *[]string
	}{{"critical_to", req.CriticalTo, &next.CriticalTo}, {"warning_to", req.WarningTo, &next.WarningTo}} {
		if level.asked == nil {
			continue
		}
		*level.into = slices.Compact(slices.Sorted(slices.Values(*level.asked)))
		for _, id := range *level.into {
			if destinationName(id) == "" {
				return st, fieldError(level.field, "must be among those offered: open this page again")
			}
		}
	}
	if req.LeftOut != nil {
		next.LeftOut = slices.Compact(slices.Sorted(slices.Values(*req.LeftOut)))
		for _, subject := range next.LeftOut {
			// Its stack may have been renamed since the page was opened.
			if !slices.Contains(st.LeftOut, subject) && !slices.ContainsFunc(there, func(n services.Name) bool { return n.String() == subject }) {
				return st, fieldError("left_out", fmt.Sprintf("there is no service %q any more: open this page again", subject))
			}
		}
	}
	return next, nil
}

// alertSettingTexts are the settings in words, always in the same order.
func alertSettingTexts(st store.AlertSettings) [][2]string {
	var out [][2]string
	for _, t := range alertTypes {
		state := "on"
		if !st.Watches(t.ID) {
			state = "off"
		}
		out = append(out, [2]string{t.Name, state})
	}
	return append(out,
		[2]string{"disk threshold", fmt.Sprintf("%d %%", st.DiskPercent)},
		[2]string{"memory threshold", fmt.Sprintf("%d %%", st.MemoryPercent)},
		[2]string{"services left out", cmp.Or(strings.Join(st.LeftOut, ", "), "none")},
		[2]string{"critical Alerts sent to", destinationNames(st.CriticalTo)},
		[2]string{"warnings sent to", destinationNames(st.WarningTo)},
	)
}

func destinationNames(ids []string) string {
	var names []string
	for _, id := range ids {
		names = append(names, cmp.Or(destinationName(id), id))
	}
	return cmp.Or(strings.Join(names, ", "), "web interface only")
}

// destinationName is "" for a Destination that cannot be chosen.
func destinationName(id string) string {
	for _, d := range destinations() {
		if d.ID == id {
			return d.Name
		}
	}
	return ""
}

// alertSettingsDiff lists the settings that changed, for the audit log.
func alertSettingsDiff(a, b store.AlertSettings) string {
	var out []string
	after := alertSettingTexts(b)
	for i, was := range alertSettingTexts(a) {
		if was != after[i] {
			out = append(out, was[0]+": "+was[1]+" → "+after[i][1])
		}
	}
	return strings.Join(out, "; ")
}

// handleAlertSettingsPut changes the settings, and closes at once the Alerts they
// no longer want.
func (s *Server) handleAlertSettingsPut(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var req alertSettingsRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	var there []services.Name
	if req.addsService(rc.settings.Alerts) {
		var err error
		if there, err = s.servicesThere(r.Context()); err != nil {
			return err
		}
	}
	diff, st, err := s.saveAlertSettings(context.WithoutCancel(r.Context()), func(st store.AlertSettings) (store.AlertSettings, error) { return req.apply(st, there) })
	if err != nil {
		return err
	}
	if diff != "" {
		s.audit(r, rc, "alert.settings", "", true, diff)
	}
	return s.answerAlertSettings(w, r, st)
}

func (s *Server) saveAlertSettings(ctx context.Context, change func(store.AlertSettings) (store.AlertSettings, error)) (diff string, after store.Settings, err error) {
	s.alertsMu.Lock()
	defer s.alertsMu.Unlock()
	st, err := s.Store.UpdateSettings(ctx, func(st *store.Settings) error {
		next, err := change(st.Alerts)
		if err != nil {
			return err
		}
		diff, st.Alerts = alertSettingsDiff(st.Alerts, next), next
		return nil
	})
	if err != nil {
		return "", after, err
	}
	now := time.Now()
	s.tell(ctx, now, st.Alerts, s.closeUnwanted(ctx, now, st.Alerts))
	return diff, st, nil
}
