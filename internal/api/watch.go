package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/photonring/marineris-server/internal/alerts"
	"github.com/photonring/marineris-server/internal/configmgr"
	"github.com/photonring/marineris-server/internal/measurements"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/sysinfo"
)

// The types of Alerts.
const (
	alertDiskFull        = "disk_full"
	alertComponentDown   = "component_down"
	alertConfiguration   = "configuration"
	alertDNSProfile      = "dns_profile"
	alertAutomaticUpdate = codeAutomaticUpdateFailed
)

// The kinds of subjects of the Alerts. The disk of the data is apart, without a
// name: another one may be called "Data" too.
const (
	kindDataDisk = "data_disk"
	kindDisk     = "disk"
	// By component, whose last change failed, or whose Override is suspended.
	kindConfigChange = "config_change"
	kindOverride     = "override"
	// Caddy's place on the apps network: one, without a name.
	kindAppsNetwork = "apps_network"
	kindDNSProfile  = "dns_profile"
	// A stack, whose last Automatic update failed.
	kindAutomaticUpdate = "automatic_update"
	kindComponent       = "component"
	// A service has one Alert at a time, whatever is wrong with it. Its subject is
	// a services.Name.
	kindService = "service"
)

// A disk alerts from diskWarning percent on, and is critical from diskCritical
// on. Each level ends diskMargin points lower.
const (
	diskWarning  = 90.0
	diskCritical = 95.0
	diskMargin   = 2.0
)

// watch finds what is wrong on the server from what a round of measurement has
// read. The next round waits for it, but not for the components.
func (s *Server) watch(ctx context.Context, taken measurements.Taken) {
	disks := []alerts.Finding{}
	for _, d := range taken.Server.Disks {
		disks = append(disks, diskFinding(d.Name, d.Space))
	}
	found := alerts.Found{
		kindDataDisk: {diskFinding("", taken.Server.Data)},
		kindDisk:     disks,
	}
	s.findConfiguration(ctx, taken.DockerErr == nil, found)
	s.findDNSProfiles(ctx, found)
	if certificates, judged := s.lateCertificates(taken.At); judged {
		found[kindCertificate] = certificates
	}
	s.tell(ctx, s.alerts.Round(ctx, taken.At, found))
	s.watchServices(ctx, taken)
	s.followAutomaticFailures(ctx, taken.At)
	s.watchComponents(ctx, taken)
}

// watchServices judges the services, unless Docker did not answer.
func (s *Server) watchServices(ctx context.Context, taken measurements.Taken) {
	if taken.DockerErr != nil {
		return
	}
	s.servicesMu.Lock()
	defer s.servicesMu.Unlock()
	updating, err := s.Store.RunningUpdates(ctx)
	if err != nil {
		s.Log.Error("the services are not watched this time: the Updates under way cannot be read", "err", err)
		return
	}
	found, err := s.services.Round(ctx, taken.At, taken.Containers, updating, nil)
	if err != nil {
		s.Log.Error("the services are not watched this time: what was last seen of them cannot be read", "err", err)
		return
	}
	s.tell(ctx, s.alerts.Round(ctx, taken.At, alerts.Found{kindService: found}))
}

// tell says what changed in the Alerts.
func (s *Server) tell(ctx context.Context, changes []alerts.Change) {
	for _, c := range changes {
		a := c.Alert
		level := slog.LevelWarn
		if c.Event == alerts.Closed {
			level = slog.LevelInfo
		}
		s.Log.Log(ctx, level, "Alert "+string(c.Event), "type", a.Type, "level", a.Level, "kind", a.Kind, "subject", a.Subject)
	}
}

// FollowDocker follows what happens to the containers, for the Alerts of the
// services, until ctx ends.
func (s *Server) FollowDocker(ctx context.Context) {
	s.services.Follow(ctx, s.eventsPause)
}

// renameStack renames a stack in the database, and in its Alerts.
func (s *Server) renameStack(ctx context.Context, st, next *store.Stack, follow func(container string) string) (rerouted bool, err error) {
	s.failuresMu.Lock()
	defer s.failuresMu.Unlock()
	s.servicesMu.Lock()
	defer s.servicesMu.Unlock()
	former := st.Name
	if rerouted, err = s.Store.RenameStack(ctx, st, next, follow); err == nil {
		s.services.Rename(former, next.Name)
		s.alerts.RenameStack(ctx, former, next.Name)
	}
	return rerouted, err
}

// diskFinding tells how full a disk is. One without its space did not answer, or
// is not mounted: nothing is known of it.
func diskFinding(name string, space sysinfo.Space) alerts.Finding {
	if space.Used == nil || space.Total == nil || *space.Total == 0 {
		return alerts.Finding{Subject: name, Unread: true}
	}
	percent := 100 * float64(*space.Used) / float64(*space.Total)
	f := alerts.Finding{Subject: name, Type: alertDiskFull, Figures: store.AlertFigures{Percent: int(percent)}}
	switch {
	case percent >= diskCritical:
		f.Level = store.AlertCritical
	case percent >= diskWarning:
		f.Level = store.AlertWarning
	}
	switch {
	case percent > diskCritical-diskMargin:
		f.Holds = store.AlertCritical
	case percent > diskWarning-diskMargin:
		f.Holds = store.AlertWarning
	}
	return f
}

// findConfiguration adds what is wrong with the configurations of Caddy and
// Authelia. What cannot be read is left out, and its Alerts stay as they are.
func (s *Server) findConfiguration(ctx context.Context, dockerOK bool, found alerts.Found) {
	wrong := func(kind, subject string) {
		found[kind] = append(found[kind], alerts.Finding{Subject: subject, Type: alertConfiguration, Level: store.AlertWarning})
	}
	for _, c := range []string{configmgr.Caddy, configmgr.Authelia} {
		failed, err := s.failedChange(ctx, c)
		switch {
		case err != nil:
			found[kindConfigChange] = append(found[kindConfigChange], alerts.Finding{Subject: c, Unread: true})
		case failed != nil:
			wrong(kindConfigChange, c)
		default:
			found[kindConfigChange] = append(found[kindConfigChange], alerts.Finding{Subject: c})
		}
	}
	if list, err := s.Store.ListOverrides(ctx); err == nil {
		found[kindOverride] = nil
		for _, o := range list {
			if o.Suspended {
				wrong(kindOverride, o.Component)
			}
		}
	}
	if s.Configs == nil {
		return
	}
	f := alerts.Finding{Type: alertConfiguration}
	switch check := s.Configs.PortalAliases(); {
	case !check.Done, check.Unknown && !dockerOK:
		f.Unread = true
	case check.Problem != "":
		f.Level = store.AlertWarning
		if check.Unknown {
			f.After = s.Config.AlertGrace // Docker may only have been away
		}
	}
	found[kindAppsNetwork] = []alerts.Finding{f}
}

// failedChange is the last configuration of Caddy or Authelia when it could not
// be applied; nil when it was. Its error may quote an Override (hideOverrides).
func (s *Server) failedChange(ctx context.Context, component string) (*store.ConfigVersion, error) {
	vs, err := s.Store.ListConfigVersions(ctx, component, 1)
	if err != nil || len(vs) == 0 || vs[0].Status == store.ConfigApplied {
		return nil, err
	}
	return vs[0], nil
}

func (s *Server) findDNSProfiles(ctx context.Context, found alerts.Found) {
	list, err := s.Store.ListDNSProfiles(ctx)
	if err != nil {
		return
	}
	found[kindDNSProfile] = nil
	for _, p := range list {
		if p.LastTestAt != nil && !p.LastTestOK {
			found[kindDNSProfile] = append(found[kindDNSProfile], alerts.Finding{Subject: p.Name, Type: alertDNSProfile, Level: store.AlertWarning})
		}
	}
}

// followAutomaticFailures brings the Alerts to the Automatic updates that failed.
func (s *Server) followAutomaticFailures(ctx context.Context, at time.Time) {
	s.failuresMu.Lock()
	defer s.failuresMu.Unlock()
	failures, err := s.Store.AutomaticFailures(ctx)
	if err != nil {
		return
	}
	var found []alerts.Finding
	for _, u := range failures {
		found = append(found, alerts.Finding{Subject: u.Stack, Type: alertAutomaticUpdate, Level: store.AlertWarning, Figures: store.AlertFigures{Stack: u.Stack}})
	}
	s.tell(ctx, s.alerts.Round(ctx, at, alerts.Found{kindAutomaticUpdate: found}))
}

// closeAutomaticFailure closes, for every Administrator, the notice of an
// Automatic update that failed and its Alert: that of the stack that began at
// this time. Another may have failed since, which stays.
func (s *Server) closeAutomaticFailure(r *http.Request, rc *reqCtx, stack string, startedAt time.Time) error {
	s.failuresMu.Lock()
	defer s.failuresMu.Unlock()
	ctx := r.Context()
	closed, err := s.Store.CloseAutomaticFailure(ctx, stack, startedAt)
	if err != nil || !closed {
		return err
	}
	s.tell(ctx, s.alerts.Close(ctx, time.Now(), store.ClosedByHand, rc.actor(), func(a store.Alert) bool {
		return a.Kind == kindAutomaticUpdate && a.Subject == stack
	}))
	s.audit(r, rc, "stack.automatic_failure.close", stack, true, "")
	return nil
}

// deleteStack deletes a stack from the database, and takes it off its Alerts.
func (s *Server) deleteStack(ctx context.Context, name string) error {
	s.failuresMu.Lock()
	defer s.failuresMu.Unlock()
	if err := s.Store.DeleteStack(ctx, name); err != nil {
		return err
	}
	s.alerts.ForgetStack(ctx, name)
	return nil
}
