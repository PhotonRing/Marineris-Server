package api

import (
	"context"
	"log/slog"

	"github.com/photonring/marineris-server/internal/alerts"
	"github.com/photonring/marineris-server/internal/measurements"
	"github.com/photonring/marineris-server/internal/services"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/sysinfo"
)

// The types of Alerts.
const (
	alertDiskFull       = "disk_full"
	alertServiceStopped = services.Stopped
)

// The kinds of subjects of the Alerts. The disk of the data is apart, without a
// name: another one may be called "Data" too.
const (
	kindDataDisk = "data_disk"
	kindDisk     = "disk"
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
// read. The next round waits for it.
func (s *Server) watch(ctx context.Context, taken measurements.Taken) {
	disks := []alerts.Finding{}
	for _, d := range taken.Server.Disks {
		disks = append(disks, diskFinding(d.Name, d.Space))
	}
	found := alerts.Found{
		kindDataDisk: {diskFinding("", taken.Server.Data)},
		kindDisk:     disks,
	}
	if certificates, judged := s.lateCertificates(taken.At); judged {
		found[kindCertificate] = certificates
	}
	s.servicesMu.Lock()
	defer s.servicesMu.Unlock()
	if taken.Containers != nil {
		updating, err := s.Store.RunningUpdates(ctx)
		if err != nil {
			s.Log.Error("the services are not watched this time: the Updates under way cannot be read", "err", err)
		} else {
			found[kindService] = s.services.Round(taken.At, taken.Containers, updating)
		}
	}
	changes := s.alerts.Round(ctx, taken.At, found)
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
	s.services.Follow(ctx, s.Docker.Events, s.eventsPause)
}

// renameStack renames a stack in the database, and in its Alerts.
func (s *Server) renameStack(ctx context.Context, st, next *store.Stack, follow func(container string) string) (rerouted bool, err error) {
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
