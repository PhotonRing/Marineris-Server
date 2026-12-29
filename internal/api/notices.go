package api

import (
	"context"
	"slices"
	"time"

	"github.com/photonring/marineris-server/internal/configmgr"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/validate"
)

// The levels of the notices: an Alert is critical or a warning, a Suggestion
// is always for information.
const (
	levelCritical = store.AlertCritical
	levelWarning  = store.AlertWarning
	levelInfo     = "info"
)

// The codes of the notices the page shows in a way of its own; codeOldCompose
// is another.
const (
	codeAutomaticUpdateFailed = "automatic_update_failed"
	codeNewVersion            = "new_version"
)

// notice is an Alert or a Suggestion of the Status dashboard.
type notice struct {
	// ID and OpenedAt are those of an Alert that is kept (alerts.go).
	ID       string     `json:"id,omitempty"`
	OpenedAt *time.Time `json:"opened_at,omitempty"`
	Level    string     `json:"level"`
	Message  string     `json:"message"`
	// Link is the page where one can act.
	Link string `json:"link"`
	// Code: the page adds what to do.
	Code string `json:"code,omitempty"`
	// Stack and Update are those of codeAutomaticUpdateFailed.
	Stack  string      `json:"stack,omitempty"`
	Update *updateView `json:"update,omitempty"`
	// NewVersion is that of codeNewVersion.
	NewVersion *newVersionView `json:"new_version,omitempty"`
}

// inventory is what the overview has already read.
type inventory struct {
	domains  []*store.Domain
	profiles []*store.DNSProfile
	stacks   int
	dockerOK bool
}

// notices are what is wrong on the server, the critical first, and what could
// be better in its setup. Next to the Alerts that are kept, they are worked out
// at each call.
func (s *Server) notices(ctx context.Context, rc *reqCtx, have inventory) (alerts, suggestions []notice, err error) {
	alerts, suggestions = []notice{}, []notice{}
	critical := func(message, link string) {
		alerts = append(alerts, notice{Level: levelCritical, Message: message, Link: link})
	}
	warn := func(message, link string) {
		alerts = append(alerts, notice{Level: levelWarning, Message: message, Link: link})
	}
	suggest := func(message, link string) {
		suggestions = append(suggestions, notice{Level: levelInfo, Message: message, Link: link})
	}

	if !have.dockerOK {
		critical("Docker is not reachable through the socket proxy.", "/containers")
	}
	crowdsecProblem, crowdsecOld := s.crowdsecAlert(ctx)
	if crowdsecProblem != "" {
		critical(crowdsecProblem, "/crowdsec")
	}

	failures, err := s.Store.AutomaticFailures(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, u := range failures {
		alerts = append(alerts, notice{Level: levelWarning, Message: "The last Automatic update of the stack " + u.Stack + " failed.",
			Link: "/stacks/" + u.Stack, Code: codeAutomaticUpdateFailed, Stack: u.Stack, Update: viewUpdate(u)})
	}
	for _, comp := range []string{configmgr.Caddy, configmgr.Authelia} {
		if vs, err := s.Store.ListConfigVersions(ctx, comp, 1); err == nil && len(vs) == 1 && vs[0].Status != store.ConfigApplied {
			if _, err := s.hideOverrides(ctx, rc, vs...); err != nil {
				return nil, nil, err
			}
			warn("The last "+comp+" configuration change failed: "+vs[0].Error, "/proxy")
		}
	}
	if s.Configs != nil {
		if problem := s.Configs.PortalAliasesProblem(); problem != "" {
			warn(problem+". Marineris tries again every minute.", "/proxy")
		}
	}

	version, err := s.newVersion(ctx, rc.settings)
	if err != nil {
		return nil, nil, err
	}
	if version != nil {
		suggestions = append(suggestions, notice{Level: levelInfo, Message: "Marineris " + version.Version + " is available. This server runs " + version.Installed + ".",
			Link: version.UpgradeRunbook, Code: codeNewVersion, NewVersion: version})
	}
	if message, link := oldComposeSuggestion(crowdsecOld, have.stacks > 0 && s.updateProblem(ctx) != ""); message != "" {
		suggestions = append(suggestions, notice{Level: levelInfo, Message: message, Link: link, Code: codeOldCompose})
	}
	st := rc.settings
	if st.ACMEStaging && st.ACMEDirectory == "" {
		suggest("Certificates come from the Let's Encrypt staging CA (not trusted by browsers). Switch to production in Settings once everything works.", "/settings")
	}
	if len(have.domains) == 0 {
		suggest("Add your first domain to start serving routes.", "/domains")
	}
	if st.UIHost == "" {
		suggest("The Marineris web interface is only reachable through the SSH tunnel. Set a public UI host in Settings.", "/settings")
	} else if !slices.ContainsFunc(have.domains, func(d *store.Domain) bool { return validate.HostInZone(st.UIHost, d.Name) }) {
		suggest("The public UI host "+st.UIHost+" is not served yet: add its domain.", "/domains")
	}
	if !st.UIProtectWithAuthelia {
		suggest("The public Marineris web interface is not protected by Authelia.", "/settings")
	}
	for _, p := range have.profiles {
		if p.LastTestAt == nil {
			suggest("DNS profile \""+p.Name+"\" has never been tested.", "/dns")
		} else if !p.LastTestOK {
			warn("DNS profile \""+p.Name+"\" failed its last test.", "/dns")
		}
	}

	kept, err := s.openAlerts(ctx)
	if err != nil {
		return nil, nil, err
	}
	alerts = append(alerts, kept...)
	slices.SortStableFunc(alerts, func(a, b notice) int { return rank(a.Level) - rank(b.Level) })
	return alerts, suggestions, nil
}

func rank(level string) int {
	if level == levelCritical {
		return 0
	}
	return 1
}
