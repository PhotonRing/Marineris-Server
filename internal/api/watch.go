package api

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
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
	alertSendingFails    = "sending_fails"
)

// The kinds of subjects of the Alerts. The disk of the data is apart, without a
// name: another one may be called "Data" too.
const (
	kindDataDisk = "data_disk"
	kindDisk     = "disk"
	// The memory of the server: one, without a name.
	kindMemory = "memory"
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
	// A Destination, by its ID in the settings.
	kindDestination = "destination"
)

// A disk alerts from the threshold of the settings on, and is critical from
// diskCritical percent on, or from the threshold when that is higher. Each level
// ends diskMargin points lower.
const (
	diskCritical = 95.0
	diskMargin   = 2.0
)

// watch finds what is wrong on the server from what a round of measurement has
// read. The next round waits for it, but not for the components.
func (s *Server) watch(ctx context.Context, taken measurements.Taken) {
	s.memory.add(taken.At, taken.Server)
	st, err := s.Store.GetSettings(ctx)
	if err != nil {
		s.Log.Error("nothing is watched this time: the settings cannot be read", "err", err)
		return
	}
	disks := []alerts.Finding{}
	for _, d := range taken.Server.Disks {
		disks = append(disks, diskFinding(d.Name, d.Space, float64(st.Alerts.DiskPercent)))
	}
	found := alerts.Found{
		kindDataDisk: {diskFinding("", taken.Server.Data, float64(st.Alerts.DiskPercent))},
		kindDisk:     disks,
		kindMemory:   {s.memory.finding(taken.At, float64(st.Alerts.MemoryPercent))},
	}
	s.findConfiguration(ctx, taken.DockerErr == nil, found)
	s.findDNSProfiles(ctx, found)
	if certificates, judged := s.lateCertificates(taken.At, st.Alerts.Watches(alertCertificateLate)); judged {
		found[kindCertificate] = certificates
	}
	if broken, err := s.brokenDestinations(ctx, st.Alerts); err == nil {
		found[kindDestination] = broken
	}
	s.judge(ctx, taken.At, found)
	s.watchServices(ctx, taken, st.Alerts)
	s.followAutomaticFailures(ctx, taken.At)
	s.watchComponents(ctx, taken)
	s.sendAlerts(ctx, taken.At)
	ended := time.Now()
	s.watchEnded.Store(&ended)
}

// judge brings the Alerts to what was found, but for what the settings leave out,
// and says what changed.
func (s *Server) judge(ctx context.Context, at time.Time, found alerts.Found) {
	s.alertsMu.Lock()
	defer s.alertsMu.Unlock()
	st, err := s.Store.GetSettings(ctx)
	if err != nil {
		return // what cannot be read changes nothing
	}
	changes := s.closeUnwanted(ctx, at, st.Alerts)
	for kind, list := range found {
		found[kind] = slices.DeleteFunc(list, func(f alerts.Finding) bool { return unwanted(st.Alerts, kind, f.Type, f.Subject) != "" })
	}
	s.tell(ctx, at, st.Alerts, append(changes, s.alerts.Round(ctx, at, found)...))
}

// unwanted tells why the settings want no such Alert, as one of the Closed codes
// of the store; "" when they do.
func unwanted(st store.AlertSettings, kind, alertType, subject string) string {
	switch {
	case !st.Watches(alertType):
		return store.ClosedTypeOff
	case kind == kindService && slices.Contains(st.LeftOut, subject):
		return store.ClosedLeftOut
	}
	return ""
}

// closeUnwanted closes the Alerts that the settings do not want.
func (s *Server) closeUnwanted(ctx context.Context, at time.Time, st store.AlertSettings) []alerts.Change {
	var changes []alerts.Change
	for _, why := range []string{store.ClosedTypeOff, store.ClosedLeftOut} {
		changes = append(changes, s.alerts.Close(ctx, at, why, "", func(a store.Alert) bool { return unwanted(st, a.Kind, a.Type, a.Subject) == why })...)
	}
	return changes
}

// watchServices judges the services, unless Docker did not answer.
func (s *Server) watchServices(ctx context.Context, taken measurements.Taken, st store.AlertSettings) {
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
	found, err := s.services.Round(ctx, taken.At, taken.Containers, updating, st.Watches)
	if err != nil {
		s.Log.Error("the services are not watched this time: what was last seen of them cannot be read", "err", err)
		return
	}
	s.judge(ctx, taken.At, alerts.Found{kindService: found})
}

// tell logs what changed in the Alerts, and leaves it to be sent (sendAlerts).
func (s *Server) tell(ctx context.Context, at time.Time, st store.AlertSettings, changes []alerts.Change) {
	for _, c := range changes {
		a := c.Alert
		level := slog.LevelWarn
		if c.Event == alerts.Closed {
			level = slog.LevelInfo
		}
		s.Log.Log(ctx, level, "Alert "+string(c.Event), "type", a.Type, "level", a.Level, "kind", a.Kind, "subject", a.Subject)
	}
	if len(changes) > 0 {
		s.outbox.Add(ctx, at, changes, sentTo(st))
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
func diskFinding(name string, space sysinfo.Space, warning float64) alerts.Finding {
	if space.Used == nil || space.Total == nil || *space.Total == 0 {
		return alerts.Finding{Subject: name, Unread: true}
	}
	percent := 100 * float64(*space.Used) / float64(*space.Total)
	critical := max(diskCritical, warning)
	f := alerts.Finding{Subject: name, Type: alertDiskFull, Figures: store.AlertFigures{Percent: int(percent)}}
	switch {
	case percent >= critical:
		f.Level = store.AlertCritical
	case percent >= warning:
		f.Level = store.AlertWarning
	}
	switch {
	case percent > critical-diskMargin:
		f.Holds = store.AlertCritical
	case percent > warning-diskMargin:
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
	s.judge(ctx, at, alerts.Found{kindAutomaticUpdate: found})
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
	now := time.Now()
	s.tell(ctx, now, rc.settings.Alerts, s.alerts.Close(ctx, now, store.ClosedByHand, rc.actor(), func(a store.Alert) bool {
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
