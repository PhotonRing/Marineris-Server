package api

import (
	"context"
	"slices"
	"time"

	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/validate"
)

// levelInfo is the level of every Suggestion. An Alert is critical or a warning.
const levelInfo = "info"

// The codes of the notices the page shows in a way of its own; codeOldCompose
// is another.
const (
	codeAutomaticUpdateFailed = "automatic_update_failed"
	codeNewVersion            = "new_version"
)

// notice is an Alert or a Suggestion of the Status dashboard.
type notice struct {
	// ID and OpenedAt are those of an Alert (alerts.go).
	ID       string     `json:"id,omitempty"`
	OpenedAt *time.Time `json:"opened_at,omitempty"`
	// MutedAt and MutedBy are absent unless the Alert is muted.
	MutedAt *time.Time `json:"muted_at,omitempty"`
	MutedBy string     `json:"muted_by,omitempty"`
	Level   string     `json:"level"`
	Message string     `json:"message"`
	// Link is the page where one can act.
	Link string `json:"link"`
	// Logs is the page with the log of the service an Alert is about, absent when it
	// has no container.
	Logs string `json:"logs,omitempty"`
	// Code: the page adds what to do.
	Code string `json:"code,omitempty"`
	// Stack is the one an Alert is about; Update is that of
	// codeAutomaticUpdateFailed.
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
}

// suggestions are what could be better in the setup of the server, worked out at
// each call.
func (s *Server) suggestions(ctx context.Context, rc *reqCtx, have inventory) ([]notice, error) {
	suggestions := []notice{}
	suggest := func(message, link string) {
		suggestions = append(suggestions, notice{Level: levelInfo, Message: message, Link: link})
	}

	version, err := s.newVersion(ctx, rc.settings)
	if err != nil {
		return nil, err
	}
	if version != nil {
		suggestions = append(suggestions, notice{Level: levelInfo, Message: "Marineris " + version.Version + " is available. This server runs " + version.Installed + ".",
			Link: version.UpgradeRunbook, Code: codeNewVersion, NewVersion: version})
	}
	if message, link := oldComposeSuggestion(s.oldCompose(ctx), have.stacks > 0 && s.updateProblem(ctx) != ""); message != "" {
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
		}
	}
	return suggestions, nil
}
