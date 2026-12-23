package api

import (
	"context"
	"net/http"

	"github.com/photonring/marineris-server/internal/release"
	"github.com/photonring/marineris-server/internal/store"
)

// Releases gives the latest version of Marineris.
type Releases interface {
	Latest(ctx context.Context) (release.Version, error)
}

// newVersionView announces a new version of Marineris to the Administrators.
type newVersionView struct {
	Installed      string `json:"installed"`
	Version        string `json:"version"`
	ReleaseNotes   string `json:"release_notes"`
	UpgradeRunbook string `json:"upgrade_runbook"`
}

// askLatestRelease follows the daily check. Without an answer, what was known
// is kept.
func (s *Server) askLatestRelease(ctx context.Context) {
	latest, err := s.Releases.Latest(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.Log.Info("the latest version of Marineris is not known", "err", err)
		}
		return
	}
	if err := s.Store.SaveLatestRelease(ctx, latest.String()); err != nil {
		s.Log.Error("the latest version of Marineris was not saved", "err", err)
	}
}

// newVersion is the version to announce; nil when there is none. It is compared
// when it is read: the notice goes once the version is installed.
func (s *Server) newVersion(ctx context.Context, st store.Settings) (*newVersionView, error) {
	installed, numbered := release.Parse(s.Version)
	if !numbered || !st.UpdateCheckEnabled {
		return nil, nil
	}
	known, err := s.Store.Releases(ctx)
	if err != nil {
		return nil, err
	}
	latest, found := release.Parse(known.Latest)
	if !found || !latest.NewerThan(installed) {
		return nil, nil
	}
	if hidden, ok := release.Parse(known.Hidden); ok && !latest.NewerThan(hidden) {
		return nil, nil
	}
	return &newVersionView{Installed: installed.String(), Version: latest.String(),
		ReleaseNotes: latest.NotesURL(), UpgradeRunbook: latest.RunbookURL()}, nil
}

// handleNewVersionHide hides the notice of a version from every Administrator,
// until the next one.
func (s *Server) handleNewVersionHide(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var req struct {
		// Version is the one the page showed: another may be out since.
		Version string `json:"version"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	shown, err := s.newVersion(r.Context(), rc.settings)
	if err != nil {
		return err
	}
	if shown != nil && shown.Version == req.Version {
		if err := s.Store.HideRelease(r.Context(), shown.Version); err != nil {
			return err
		}
		s.audit(r, rc, "new_version.hide", shown.Version, true, "")
	}
	// Otherwise it is no longer shown: hidden by someone else, or replaced by a
	// newer one, which stays.
	return ok(w, map[string]bool{"ok": true})
}
