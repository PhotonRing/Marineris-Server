package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/crowdsec"
	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

// Whether CrowdSec shares the attacks it detects. The database holds the
// choice, a file gives it to CrowdSec's container, and the container reads the
// file when it starts, before CrowdSec does (compose.yml).

// sharingRestart bounds the restart of CrowdSec's container: Docker gives it
// 10 seconds to stop.
const sharingRestart = time.Minute

var errOldCompose = errors.New("CrowdSec's container does not have the folder it shares with Marineris: compose.yml is older than this version") //nolint:staticcheck // CrowdSec is a name

// readsSharedFolder tells whether CrowdSec's container was created with the
// folder that holds the choice.
func readsSharedFolder(d *docker.Detail) bool {
	return slices.ContainsFunc(d.Mounts, func(m string) bool { return strings.Contains(m, ":"+crowdsec.Folder+" ") })
}

// sharingApplied tells whether CrowdSec runs with the choice: its container
// runs, reads the file, and has started since the file says so. CrowdSec's API
// does not tell what its setting is. When in doubt, the answer is no.
func (s *Server) sharingApplied(ctx context.Context, st store.Settings) bool {
	share, since, err := crowdsec.ReadSharing(s.Config.CrowdSecSharingPath())
	if errors.Is(err, os.ErrNotExist) {
		return st.CrowdSecSharing == nil // nobody chose, there is nothing to apply
	}
	if err != nil || share != st.SharesDetections() {
		return false
	}
	d, err := s.Docker.Inspect(ctx, crowdsec.Container)
	if err != nil {
		s.Log.Warn("CrowdSec's container cannot be inspected", "err", err)
		return false
	}
	started, err := time.Parse(time.RFC3339Nano, d.StartedAt)
	return err == nil && d.State == "running" && readsSharedFolder(d) && started.After(since)
}

// applySharing gives the saved choice to CrowdSec's container, and restarts it
// unless it already runs with it.
func (s *Server) applySharing(ctx context.Context, st store.Settings) error {
	if err := crowdsec.WriteSharing(s.Config.CrowdSecSharingPath(), st.SharesDetections()); err != nil {
		return err
	}
	if s.sharingApplied(ctx, st) {
		return nil
	}
	d, err := s.Docker.Inspect(ctx, crowdsec.Container)
	if err != nil {
		return err
	}
	if !readsSharedFolder(d) {
		return errOldCompose // a restart would change nothing
	}
	return s.Docker.Action(ctx, crowdsec.Container, "restart")
}

// handleSharingSet saves whether detected attacks are shared, then restarts
// CrowdSec's container, which takes the choice when it starts. When that fails,
// the choice stays saved and waits; choosing the same again tries again.
func (s *Server) handleSharingSet(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	const action = "crowdsec.sharing"
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if req.Enabled == nil {
		return s.auditRefusal(r, rc, action, "", "", fieldError("enabled", "must be true or false"))
	}
	// Two changes at once: the file and the restart follow the last one saved.
	s.sharingMu.Lock()
	defer s.sharingMu.Unlock()
	st, err := s.Store.UpdateSettings(r.Context(), func(st *store.Settings) error {
		st.CrowdSecSharing = req.Enabled
		return nil
	})
	if err != nil {
		return err
	}
	// Saved: a browser that leaves does not stop the rest.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), sharingRestart)
	defer cancel()
	target, details := "off", ""
	if *req.Enabled {
		target = "on"
	}
	if err := s.applySharing(ctx, st); err != nil {
		s.Log.Warn("the choice about sharing detected attacks waits for CrowdSec's container to restart", "err", err)
		details = "waits: " + err.Error()
	}
	s.audit(r, rc, action, target, true, details)
	return ok(w, map[string]any{"sharing": *req.Enabled, "sharing_applied": s.sharingApplied(ctx, st)})
}
